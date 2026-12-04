package peersync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// This file is the acceptance test for the whole point of the exchange: two
// routers drawing on one vendor account must not, between them, send that
// account more than it allows — and when one of them dies, the other has to get
// the dead one's share back rather than throttling itself forever.
//
// It runs two real Managers over real HTTP against a shared fake clock, so the
// only thing simulated is the passage of time.

const (
	sharedQuota = "azure/deepseek"
	// fleetSecret stands in for the per-instance inbound peer keys. One value is
	// enough here; the credential handling has its own tests.
	fleetSecret = "fleet-inbound-secret"
	// accountLimit is the vendor's allowance for the account both instances use.
	accountLimit = 100
	// admitGrace is how long a request is willing to wait to be admitted. Local
	// admission takes microseconds, so anything that hits this was held back by
	// the gate — which is what the test is measuring.
	admitGrace = 10 * time.Millisecond
)

// upstream stands in for the vendor account. Only one number matters: how many
// requests reached it inside one window.
type upstream struct{ requests atomic.Int64 }

func (u *upstream) call() { u.requests.Add(1) }

// instance is one router process: a gate over the shared quota, the manager that
// exchanges its usage, and the endpoint its peer dials.
type instance struct {
	id   string
	gate *router.Gate
	mgr  *Manager
	srv  *httptest.Server
}

// offer sends one request through the gate, reporting whether the upstream saw
// it. A request the gate holds back is the mechanism working.
func (i *instance) offer(u *upstream) bool {
	ctx, cancel := context.WithTimeout(context.Background(), admitGrace)
	defer cancel()
	if err := i.gate.Acquire(ctx); err != nil {
		return false
	}
	u.call()
	return true
}

// sync runs one exchange. It is bidirectional: the peer's reply carries what it
// owes us, so this single call keeps both instances current.
func (i *instance) sync(t *testing.T) {
	t.Helper()
	if err := i.mgr.exchange(context.Background(), i.mgr.peers[0]); err != nil {
		t.Fatalf("%s exchange: %v", i.id, err)
	}
}

// die takes an instance off the network the way a rolling update does: the
// endpoint stops answering and no further usage is ever reported.
func (i *instance) die() {
	i.srv.Close()
	i.gate.Close()
}

// newFleet wires two instances that share one quota and can each dial the other.
func newFleet(t *testing.T, clock *fakeClock, b config.Broadcast) (*instance, *instance) {
	t.Helper()
	a := &instance{id: "dev"}
	z := &instance{id: "bc-prod"}
	a.gate = fleetGate(t, clock, z.id)
	z.gate = fleetGate(t, clock, a.id)

	// The handlers close over the instances because each manager needs the
	// other's URL, which only exists once its server is up.
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mgr.Handler().ServeHTTP(w, r)
	}))
	z.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z.mgr.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(a.srv.Close)
	t.Cleanup(z.srv.Close)

	a.mgr = fleetManager(a, z, clock, b)
	z.mgr = fleetManager(z, a, clock, b)
	return a, z
}

func fleetGate(t *testing.T, clock *fakeClock, peerID string) *router.Gate {
	t.Helper()
	g := router.NewGate(router.GateConfig{
		QuotaKey:  sharedQuota,
		MaxRPM:    accountLimit,
		RPMWindow: time.Minute,
		Peers:     []string{peerID},
		Now:       clock.now,
	})
	t.Cleanup(g.Close)
	return g
}

func fleetManager(self, peer *instance, clock *fakeClock, b config.Broadcast) *Manager {
	m := New(fixedSource{sharedQuota: self.gate}, Options{
		InstanceID: self.id,
		Peers:      []config.Peer{{ID: peer.id, BaseURL: peer.srv.URL, Enabled: true}},
		Broadcast:  b,
		PeerKey:    fleetSecret,
		PeerKeys:   map[string]string{peer.id: fleetSecret},
		Now:        clock.now,
	})
	// Run would do this on start; the test drives the exchange itself so the
	// timing stays deterministic.
	m.applyScale(m.currentScale())
	return m
}

func TestTwoInstancesTogetherStayInsideOneAccountsLimit(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1700000000, 0)}
	// stale_clamp_ratio 1 keeps the ceiling at the standing headroom, so this
	// measures the exchange rather than the clamp.
	a, z := newFleet(t, clock, config.Broadcast{StaleClampRatio: 1})
	var up upstream

	// Both instances are offered the full allowance, so the fleet is asked for
	// twice what the account permits.
	for i := 0; i < accountLimit; i++ {
		a.offer(&up)
		z.offer(&up)
		a.sync(t)
	}

	got := up.requests.Load()
	ceiling := int64(accountLimit * 1.05)
	if got > ceiling {
		t.Fatalf("upstream received %d of %d offered: two instances must not exceed %d, "+
			"the whole account allowance plus the exchange's slack",
			got, 2*accountLimit, ceiling)
	}
	// The other failure mode is just as bad: throttling down to one instance's
	// worth of a quota the fleet is entitled to spend in full.
	if floor := int64(accountLimit * 0.9); got < floor {
		t.Fatalf("upstream received only %d: the fleet gave up capacity it had (want >= %d)", got, floor)
	}

	// Both sides should agree on where that usage came from, which is what makes
	// the number readable in the dashboard.
	as, zs := a.gate.Stats(), z.gate.Stats()
	if as.PeerRPMInWindow == 0 || zs.PeerRPMInWindow == 0 {
		t.Fatalf("windows a=%+v z=%+v: each instance must see the other's share", as, zs)
	}
	if total := int64(as.RPMInWindow); total != got {
		t.Fatalf("a sees %d in window but the upstream got %d: the views have drifted", total, got)
	}
}

func TestTheSurvivorReclaimsTheDeadInstancesShare(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1700000000, 0)}
	a, z := newFleet(t, clock, config.Broadcast{StaleClampRatio: 1})
	var up upstream

	// A minute of steady traffic from both instances, so the window is full and
	// its entries are spread across it the way real usage is.
	for sec := 0; sec < 60; sec++ {
		clock.advance(time.Second)
		a.offer(&up)
		z.offer(&up)
		a.sync(t)
	}
	before := a.gate.Stats()
	if before.PeerRPMInWindow == 0 {
		t.Fatal("the fixture is wrong: a must be counting z's traffic before z dies")
	}

	z.die()

	// The dead instance's entries age out on the local clock, so its share comes
	// back without anything having to notice it died. Offer more than the limit
	// so the survivor can take everything it is allowed.
	admitted := 0
	for sec := 0; sec < 60; sec++ {
		clock.advance(time.Second)
		for k := 0; k < 3; k++ {
			if a.offer(&up) {
				admitted++
			}
		}
	}

	st := a.gate.Stats()
	if st.PeerRPMInWindow != 0 {
		t.Fatalf("peer_rpm_in_window=%d a full window after the death: a dead instance "+
			"must stop holding down the quota", st.PeerRPMInWindow)
	}
	if want := int64(float64(st.EffectiveMaxRPM) * 0.9); int64(st.RPMInWindow) < want {
		t.Fatalf("rpm_in_window=%d of an effective %d: within 60s the survivor should be "+
			"spending nearly the whole quota alone (want >= %d)",
			st.RPMInWindow, st.EffectiveMaxRPM, want)
	}
	// It reclaimed the share rather than merely being allowed to: it more than
	// doubled what it was taking while the other instance was alive.
	if int64(admitted) <= int64(before.LocalRPMInWindow) {
		t.Fatalf("admitted %d in the minute after the death but %d in the minute before: "+
			"the freed share was never used", admitted, before.LocalRPMInWindow)
	}
}

func TestASilentPeerTightensTheCeilingByDefault(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1700000000, 0)}
	// Default broadcast settings: an unheard peer is assumed to be spending its
	// share unseen, so the survivor deliberately holds below its headroom rather
	// than taking the quota it appears to have.
	a, z := newFleet(t, clock, config.Broadcast{})
	var up upstream

	a.sync(t)
	z.die()
	clock.advance(config.DefaultPeerStaleAfter + time.Second)
	a.mgr.refreshScale()

	if st := a.mgr.Status(); !st.Peers[0].Stale {
		t.Fatalf("peer status=%+v want stale", st.Peers[0])
	}
	// 95% headroom then the 0.6 clamp: 57 of 100, less the floor.
	ceiling := a.gate.Stats().EffectiveMaxRPM
	if ceiling < 56 || ceiling > 57 {
		t.Fatalf("effective_max_rpm=%d want ~57 (headroom then stale clamp)", ceiling)
	}
	// And the clamp is enforced, not merely reported.
	for i := 0; i < accountLimit; i++ {
		a.offer(&up)
	}
	if got := up.requests.Load(); got > ceiling {
		t.Fatalf("upstream received %d with a silent peer: the clamp must hold at %d", got, ceiling)
	}
}
