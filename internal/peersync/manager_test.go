package peersync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

type fixedSource map[string]*router.Gate

func (s fixedSource) Gates() map[string]*router.Gate { return s }

func newSource(t *testing.T, keys ...string) fixedSource {
	t.Helper()
	src := fixedSource{}
	for _, k := range keys {
		g := router.NewGate(router.GateConfig{
			QuotaKey:  k,
			MaxRPM:    100,
			MaxTPM:    10_000,
			RPMWindow: time.Minute,
			TPMWindow: time.Minute,
			Peers:     []string{"bc-prod"},
		})
		t.Cleanup(g.Close)
		src[k] = g
	}
	return src
}

func spend(t *testing.T, g *router.Gate, n int, tokens int64) {
	t.Helper()
	ctx := router.WithRouteLog(context.Background(), &router.RouteLog{EstimatedTokens: tokens})
	for i := 0; i < n; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
	}
}

func testManager(t *testing.T, src Source, peers []config.Peer, b config.Broadcast) *Manager {
	t.Helper()
	keys := map[string]string{}
	for _, p := range peers {
		keys[p.ID] = "peer-secret-" + p.ID
	}
	return New(src, Options{
		InstanceID: "dev",
		Peers:      peers,
		Broadcast:  b,
		PeerKey:    "inbound-secret",
		PeerKeys:   keys,
	})
}

func enabledPeer(baseURL string) []config.Peer {
	return []config.Peer{{ID: "bc-prod", BaseURL: baseURL, APIKeyEnv: "PEER_KEY_BC", Enabled: true}}
}

func TestManagerIsInertWithoutPeers(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	m := testManager(t, src, nil, config.Broadcast{})
	if m.Enabled() {
		t.Fatal("no peer is enabled; the exchange must stay off")
	}
	// Run returns immediately rather than ticking against nobody.
	m.Run(context.Background())
	if got := src["azure/deepseek"].Stats().MaxRPM; got != 100 {
		t.Fatalf("max_rpm=%d: an inert manager must not touch the limits", got)
	}
	st := m.Status()
	if st.Enabled || len(st.Peers) != 0 {
		t.Fatalf("status=%+v want disabled and empty", st)
	}
}

func TestManagerExchangeSendsLocalUsageAndAppliesTheReply(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	g := src["azure/deepseek"]
	spend(t, g, 3, 50)

	var got Exchange
	var gotKey string
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get(HeaderPeerKey)
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(Exchange{
			InstanceID: "bc-prod",
			At:         time.Now().UTC(),
			Quotas:     []QuotaDelta{{QuotaKey: "azure/deepseek", RPM: 7, TPM: 900}},
		})
	}))
	defer peer.Close()

	m := testManager(t, src, enabledPeer(peer.URL), config.Broadcast{})
	if err := m.exchange(context.Background(), m.peers[0]); err != nil {
		t.Fatal(err)
	}
	if gotKey != "peer-secret-bc-prod" {
		t.Fatalf("presented key %q: we must present the peer's own credential", gotKey)
	}
	if got.InstanceID != "dev" {
		t.Fatalf("instance_id=%q want dev", got.InstanceID)
	}
	if len(got.Quotas) != 1 || got.Quotas[0].RPM != 3 || got.Quotas[0].TPM != 150 {
		t.Fatalf("sent %+v want one quota with rpm 3 tpm 150", got.Quotas)
	}
	local, localTPM, peers := g.UsageBySource()
	if local != 3 || localTPM != 150 {
		t.Fatalf("local usage rpm=%d tpm=%d want 3/150", local, localTPM)
	}
	if peers["bc-prod"].RPM != 7 || peers["bc-prod"].TPM != 900 {
		t.Fatalf("peer usage=%+v want the reply folded in", peers["bc-prod"])
	}
	if st := m.Status().Peers[0]; !st.Reachable || st.Stale {
		t.Fatalf("peer status=%+v want reachable and fresh", st)
	}
}

func TestManagerFailedExchangeKeepsUsageForTheNextAttempt(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	g := src["azure/deepseek"]
	spend(t, g, 2, 10)

	var calls atomic.Int32
	var second Exchange
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&second)
		_ = json.NewEncoder(w).Encode(Exchange{InstanceID: "bc-prod"})
	}))
	defer peer.Close()

	m := testManager(t, src, enabledPeer(peer.URL), config.Broadcast{})
	p := m.peers[0]
	if err := m.exchange(context.Background(), p); err == nil {
		t.Fatal("expected the 500 to surface as an error")
	}
	if st := m.Status().Peers[0]; st.ConsecutiveFail != 1 || !strings.Contains(st.LastError, "500") {
		t.Fatalf("status=%+v want one failure carrying the peer's reason", st)
	}
	spend(t, g, 1, 10)
	if err := m.exchange(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if len(second.Quotas) != 1 || second.Quotas[0].RPM != 3 {
		t.Fatalf("retry sent %+v want rpm 3: the failed delta is not lost", second.Quotas)
	}
	if st := m.Status().Peers[0]; st.ConsecutiveFail != 0 || st.LastError != "" {
		t.Fatalf("status=%+v want the failure cleared after a success", st)
	}
}

func TestManagerIgnoresQuotasItDoesNotRoute(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Exchange{
			InstanceID: "bc-prod",
			Quotas: []QuotaDelta{
				{QuotaKey: "azure/deepseek", RPM: 1},
				// bc-prod routes a model this instance does not; configurations
				// are allowed to differ per cluster.
				{QuotaKey: "openai/gpt-image", RPM: 40},
			},
		})
	}))
	defer peer.Close()

	m := testManager(t, src, enabledPeer(peer.URL), config.Broadcast{})
	if err := m.exchange(context.Background(), m.peers[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, peers := src["azure/deepseek"].UsageBySource(); peers["bc-prod"].RPM != 1 {
		t.Fatalf("peer usage=%+v want only the known quota applied", peers["bc-prod"])
	}
	st := m.Status().Peers[0]
	if st.QuotasApplied != 1 {
		t.Fatalf("quotas_applied=%d want 1", st.QuotasApplied)
	}
	// Tolerated but counted: a key only one side knows means usage both sides
	// believe is shared is being dropped, which the alert catalog watches for.
	if st.UnknownQuotas != 1 {
		t.Fatalf("unknown_quotas=%d want 1", st.UnknownQuotas)
	}
}

func TestManagerReportsHowLongAPeerHasBeenSilent(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	now := time.Unix(1700000000, 0)
	m := New(src, Options{
		InstanceID: "dev",
		Peers:      enabledPeer("https://bc.invalid"),
		PeerKey:    "inbound-secret",
		Now:        func() time.Time { return now },
	})

	// The clock starts at process start, so a peer that has never answered still
	// reports a readable duration rather than an epoch.
	if s := m.Status().Peers[0].SilentSeconds; s != 0 {
		t.Fatalf("silent_seconds=%v want 0 at start", s)
	}
	now = now.Add(90 * time.Second)
	st := m.Status().Peers[0]
	if st.SilentSeconds != 90 {
		t.Fatalf("silent_seconds=%v want 90", st.SilentSeconds)
	}
	if st.Reachable {
		t.Fatal("a peer that never answered is not reachable")
	}
}

func TestManagerServeAppliesInboundAndRepliesWithLocalUsage(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	g := src["azure/deepseek"]
	spend(t, g, 2, 25)
	m := testManager(t, src, enabledPeer("https://bc.invalid"), config.Broadcast{})

	body, _ := json.Marshal(Exchange{
		InstanceID: "bc-prod",
		Quotas:     []QuotaDelta{{QuotaKey: "azure/deepseek", RPM: 5, TPM: 600}},
	})
	req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(string(body)))
	req.Header.Set(HeaderPeerKey, "inbound-secret")
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var reply Exchange
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.InstanceID != "dev" {
		t.Fatalf("reply instance_id=%q want dev", reply.InstanceID)
	}
	// The reply is what lets a peer that cannot dial out stay in sync.
	if len(reply.Quotas) != 1 || reply.Quotas[0].RPM != 2 || reply.Quotas[0].TPM != 50 {
		t.Fatalf("reply=%+v want our own rpm 2 tpm 50 piggybacked", reply.Quotas)
	}
	if _, _, peers := g.UsageBySource(); peers["bc-prod"].RPM != 5 {
		t.Fatalf("peer usage=%+v want the inbound delta applied", peers["bc-prod"])
	}
	// Being dialled counts as contact: an instance that never dials out is not
	// stale just because of that.
	if st := m.Status().Peers[0]; !st.Reachable || st.ReceivedTotal != 1 {
		t.Fatalf("status=%+v want one received exchange", st)
	}
}

func TestManagerServeRejectsBadKeyAndUnknownInstance(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	m := testManager(t, src, enabledPeer("https://bc.invalid"), config.Broadcast{})

	cases := []struct {
		name string
		key  string
		id   string
		want int
	}{
		{"wrong key", "nope", "bc-prod", http.StatusUnauthorized},
		{"no key", "", "bc-prod", http.StatusUnauthorized},
		{"unknown instance", "inbound-secret", "who-dis", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(Exchange{InstanceID: tc.id})
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(string(raw)))
			if tc.key != "" {
				req.Header.Set(HeaderPeerKey, tc.key)
			}
			rec := httptest.NewRecorder()
			m.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestManagerHeadroomLeavesRoomForExchangeLag(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	m := testManager(t, src, enabledPeer("https://bc.invalid"), config.Broadcast{HeadroomRatio: 0.9})
	m.applyScale(m.currentScale())
	// 100 rpm, 90% headroom: admission stops at 90 even though the reported
	// limit stays the configured one.
	spend(t, src["azure/deepseek"], 90, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := src["azure/deepseek"].Acquire(ctx); err == nil {
		t.Fatal("the 91st request is inside the headroom and must wait")
	}
	if got := m.Status().LimitScale; got != 0.9 {
		t.Fatalf("limit_scale=%v want 0.9", got)
	}
}

func TestManagerClampsFurtherWhileAPeerIsSilent(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1000, 0)}
	src := newSource(t, "azure/deepseek")
	m := New(src, Options{
		InstanceID: "dev",
		Peers:      enabledPeer("https://bc.invalid"),
		Broadcast:  config.Broadcast{HeadroomRatio: 1, StaleAfter: 15 * time.Second, StaleClampRatio: 0.5},
		PeerKey:    "inbound-secret",
		PeerKeys:   map[string]string{"bc-prod": "peer-secret-bc-prod"},
		Now:        clock.now,
	})
	if got := m.currentScale(); got != 1 {
		t.Fatalf("scale=%v want 1: a freshly started instance is not stale yet", got)
	}
	clock.advance(20 * time.Second)
	if got := m.currentScale(); got != 0.5 {
		t.Fatalf("scale=%v want 0.5: an unheard peer is probably still spending", got)
	}
	m.refreshScale()
	if got := m.Status().Peers[0]; !got.Stale {
		t.Fatalf("status=%+v want stale", got)
	}
	// One successful exchange restores full headroom.
	m.peers[0].succeed(clock.now(), 1)
	if got := m.currentScale(); got != 1 {
		t.Fatalf("scale=%v want 1 after contact resumes", got)
	}
}

func TestManagerEarlyExchangeOnABurst(t *testing.T) {
	src := newSource(t, "azure/deepseek")
	m := testManager(t, src, enabledPeer("https://bc.invalid"), config.Broadcast{ThresholdRatio: 0.05})
	m.armNotify()
	spend(t, src["azure/deepseek"], 5, 0)
	select {
	case <-m.wake:
	default:
		t.Fatal("5 of 100 requests crosses the 5% threshold and should not wait for the tick")
	}
}

// fakeClock moves a manager's clock without sleeping.
type fakeClock struct {
	base   time.Time
	offset atomic.Int64
}

func (c *fakeClock) now() time.Time {
	return c.base.Add(time.Duration(c.offset.Load()))
}

func (c *fakeClock) advance(d time.Duration) {
	c.offset.Add(int64(d))
}
