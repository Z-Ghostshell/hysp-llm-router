package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// peerTestServer builds a router with one quota and, when peer is non-empty, one
// enabled peer of that id.
func peerTestServer(t *testing.T, peer string) *httptest.Server {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("PEER_KEY_SELF", "inbound-secret")
	t.Setenv("PEER_KEY_OTHER", "outbound-secret")
	peerBlock := ""
	if peer != "" {
		peerBlock = `
  peer_key_env: PEER_KEY_SELF
  peers:
    - id: ` + peer + `
      base_url: https://llm-router.invalid
      api_key_env: PEER_KEY_OTHER
      enabled: true
`
	}
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	content := `
server:
  listen: ":0"
cluster:
  instance_id: dev` + peerBlock + `
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models:
  m1:
    upstream_model: m1
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_rpm: 60
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	t.Cleanup(eng.Close)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	srv.AttachPeerSync(peersync.New(eng, peersync.Options{
		InstanceID: cfg.InstanceID("fallback"),
		Peers:      cfg.Cluster.Peers,
		Broadcast:  cfg.Cluster.Broadcast,
		PeerKey:    cfg.PeerKey(),
		PeerKeys:   cfg.PeerKeys(),
	}))
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts
}

func getJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAdminPeers_answersWhenTheExchangeIsOff(t *testing.T) {
	// "No peers" is the answer an operator most often needs, so this must not be
	// a 503 the way a disabled sampler is.
	out := getJSON(t, peerTestServer(t, "").URL+"/v1/admin/peers")
	if out["enabled"] != false {
		t.Fatalf("enabled=%#v want false", out["enabled"])
	}
	if out["instance_id"] != "dev" {
		t.Fatalf("instance_id=%#v", out["instance_id"])
	}
	if out["limit_scale"] != 1.0 {
		t.Fatalf("limit_scale=%#v want 1: nothing is clamped with no peers", out["limit_scale"])
	}
	if peers, _ := out["peers"].([]any); len(peers) != 0 {
		t.Fatalf("peers=%#v want empty", peers)
	}
}

func TestAdminPeers_reportsAPeerAsUnreachableUntilItAnswers(t *testing.T) {
	out := getJSON(t, peerTestServer(t, "bc-prod").URL+"/v1/admin/peers")
	if out["enabled"] != true {
		t.Fatalf("enabled=%#v want true", out["enabled"])
	}
	// The standing headroom is in force as soon as a peer exists: the local
	// windows can no longer be the whole story.
	if got := out["limit_scale"]; got != config.DefaultBroadcastHeadroom {
		t.Fatalf("limit_scale=%#v want the headroom ratio", got)
	}
	peers, _ := out["peers"].([]any)
	if len(peers) != 1 {
		t.Fatalf("peers=%#v want one", peers)
	}
	p, _ := peers[0].(map[string]any)
	if p["id"] != "bc-prod" || p["enabled"] != true {
		t.Fatalf("peer=%#v", p)
	}
	if p["reachable"] != false {
		t.Fatalf("reachable=%#v want false before the first exchange", p["reachable"])
	}
	if _, ok := p["last_success_at"]; ok {
		t.Fatal("last_success_at must be absent until an exchange succeeds")
	}
}

func TestPeerUsageEndpointIsMountedAndRequiresThePeerKey(t *testing.T) {
	ts := peerTestServer(t, "bc-prod")
	body := `{"instance_id":"bc-prod","quotas":[]}`

	res, err := http.Post(ts.URL+peersync.Path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401 without a peer key", res.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+peersync.Path, strings.NewReader(body))
	req.Header.Set(peersync.HeaderPeerKey, "inbound-secret")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status=%d body=%q", res.StatusCode, b)
	}
}

func TestPeerUsageEndpointIsAbsentWithoutPeers(t *testing.T) {
	ts := peerTestServer(t, "")
	req, _ := http.NewRequest(http.MethodPost, ts.URL+peersync.Path, strings.NewReader(`{}`))
	req.Header.Set(peersync.HeaderPeerKey, "inbound-secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status=%d want 404: an unfederated router exposes no exchange", res.StatusCode)
	}
}
