package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func writePinImageConfig(t *testing.T, strategy, urlA, urlB string) *Engine {
	t.Helper()
	t.Setenv("KEY_A", "a")
	t.Setenv("KEY_B", "b")
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa-a
    kind: openai
    base_url: "` + urlA + `/v1"
    api_key_env: KEY_A
  - id: oa-b
    kind: openai
    base_url: "` + urlB + `/v1"
    api_key_env: KEY_B
models:
  gpt-image-2:
    upstream_model: gpt-image-2
    capabilities: [image]
    client_apis: [openai_images]
    routing:
      strategy: ` + strategy + `
      accounts:
        - provider: oa-a
        - provider: oa-b
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	t.Cleanup(eng.Close)
	return eng
}

func countingImageServer(t *testing.T, hits *atomic.Int32, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSetPinAndClearPin(t *testing.T) {
	eng := writePinImageConfig(t, "pin", "http://127.0.0.1:9", "http://127.0.0.1:9")
	if err := eng.SetPin("gpt-image-2", "oa-b", ""); err != nil {
		t.Fatal(err)
	}
	pin, ok := eng.Pin("gpt-image-2")
	if !ok || pin.Provider != "oa-b" {
		t.Fatalf("pin = %+v ok=%v", pin, ok)
	}
	if err := eng.ClearPin("gpt-image-2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.Pin("gpt-image-2"); ok {
		t.Fatal("expected pin cleared")
	}
	if err := eng.SetPin("gpt-image-2", "missing", ""); err == nil || !errors.Is(err, ErrPinNotCandidate) {
		t.Fatalf("want ErrPinNotCandidate, got %v", err)
	}
	if err := eng.SetPin("nope", "oa-a", ""); err == nil || !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("want ErrUnknownModel, got %v", err)
	}
}

func TestPinForcesSecondAccountAndDoesNotWalkOn5xx(t *testing.T) {
	var hitsA, hitsB atomic.Int32
	srvA := countingImageServer(t, &hitsA, http.StatusServiceUnavailable)
	srvB := countingImageServer(t, &hitsB, http.StatusOK)
	eng := writePinImageConfig(t, "pin", srvA.URL, srvB.URL)
	if err := eng.SetPin("gpt-image-2", "oa-b", ""); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"model": "gpt-image-2", "prompt": "x"})
	resp, err := eng.RouteImages(context.Background(), body, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	if hitsA.Load() != 0 || hitsB.Load() != 1 {
		t.Fatalf("hits A=%d B=%d want A=0 B=1", hitsA.Load(), hitsB.Load())
	}

	// Pin the failing account: 503 must not walk to B.
	hitsA.Store(0)
	hitsB.Store(0)
	if err := eng.SetPin("gpt-image-2", "oa-a", ""); err != nil {
		t.Fatal(err)
	}
	resp2, err := eng.RouteImages(context.Background(), body, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d want 503", resp2.StatusCode)
	}
	if hitsA.Load() != 1 || hitsB.Load() != 0 {
		t.Fatalf("pinned 503 walked the pool: A=%d B=%d", hitsA.Load(), hitsB.Load())
	}
}

func TestStrategyPinDoesNotWalkWithoutOverride(t *testing.T) {
	var hitsA, hitsB atomic.Int32
	srvA := countingImageServer(t, &hitsA, http.StatusServiceUnavailable)
	srvB := countingImageServer(t, &hitsB, http.StatusOK)
	eng := writePinImageConfig(t, "pin", srvA.URL, srvB.URL)
	body, _ := json.Marshal(map[string]any{"model": "gpt-image-2", "prompt": "x"})
	resp, err := eng.RouteImages(context.Background(), body, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d want 503 (yaml default, no walk)", resp.StatusCode)
	}
	if hitsA.Load() != 1 || hitsB.Load() != 0 {
		t.Fatalf("strategy pin walked: A=%d B=%d", hitsA.Load(), hitsB.Load())
	}
}

func TestStalePinIgnored(t *testing.T) {
	eng := writePinImageConfig(t, "pin", "http://127.0.0.1:9", "http://127.0.0.1:9")
	e := &Engine{idx: eng.idx, pools: eng.pools, embeddingPools: eng.embeddingPools}
	e.pins.Store("gpt-image-2", RoutePin{Provider: "gone"})
	accs := eng.idx.Models["gpt-image-2"].Routing.Accounts
	idx, pinned := e.pickAccountIndex("gpt-image-2", eng.pools["gpt-image-2"], accs, routeOpts{})
	if pinned || idx != 0 {
		t.Fatalf("stale pin: idx=%d pinned=%v want 0/false", idx, pinned)
	}
}

func TestProviderAffinityBeatsPin(t *testing.T) {
	eng := writePinImageConfig(t, "pin", "http://127.0.0.1:9", "http://127.0.0.1:9")
	if err := eng.SetPin("gpt-image-2", "oa-b", ""); err != nil {
		t.Fatal(err)
	}
	accs := eng.idx.Models["gpt-image-2"].Routing.Accounts
	pool := eng.pools["gpt-image-2"]
	idx, pinned := eng.pickAccountIndex("gpt-image-2", pool, accs, routeOpts{
		affinityKey:          "oa-a",
		affinityByProviderID: true,
	})
	if pinned || idx != 0 {
		t.Fatalf("LRO affinity should win: idx=%d pinned=%v want 0/false", idx, pinned)
	}
}

func TestSetPinRejectsRoundRobin(t *testing.T) {
	eng := writePinImageConfig(t, "round_robin", "http://127.0.0.1:9", "http://127.0.0.1:9")
	if err := eng.SetPin("gpt-image-2", "oa-b", ""); err == nil || !errors.Is(err, ErrNotPinStrategy) {
		t.Fatalf("want ErrNotPinStrategy, got %v", err)
	}
	if rows := eng.RoutingSnapshot(); len(rows) != 0 {
		t.Fatalf("round_robin should not appear in snapshot: %+v", rows)
	}
}

func TestRoutingSnapshotListsPinStrategy(t *testing.T) {
	eng := writePinImageConfig(t, "pin", "http://127.0.0.1:9", "http://127.0.0.1:9")
	rows := eng.RoutingSnapshot()
	if len(rows) != 1 || rows[0].Model != "gpt-image-2" {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].YAMLDefault.Provider != "oa-a" || rows[0].Pinned {
		t.Fatalf("default %+v", rows[0])
	}
	if err := eng.SetPin("gpt-image-2", "oa-b", ""); err != nil {
		t.Fatal(err)
	}
	rows = eng.RoutingSnapshot()
	if !rows[0].Pinned || rows[0].Active.Provider != "oa-b" {
		t.Fatalf("pinned snapshot %+v", rows[0])
	}
}
