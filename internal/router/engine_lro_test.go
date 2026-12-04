package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestRouteVertexLRO_PredictLongRunningSetsAffinityHeader(t *testing.T) {
	t.Setenv("VTX_KEY", "test-key")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"projects/x/operations/1"}`))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vtx
    kind: vertexai-native
    base_url: "` + srv.URL + `/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: VTX_KEY
models:
  "veo-m":
    capabilities: [chat, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: vtx
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	ctx := context.Background()
	resp, err := eng.RouteVertexLRO(ctx, "veo-m", "predictLongRunning", []byte(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if got := resp.Header.Get(HeaderRouteAffinity); got != "vtx" {
		t.Fatalf("X-Route-Affinity: got %q want vtx", got)
	}
}

func TestRouteVertexLRO_FetchUsesAffinityKey(t *testing.T) {
	t.Setenv("VTX_KEY", "test-key")

	var countA, countB int
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		countA++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"done":true,"response":{}}`))
	}))
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		countB++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"done":true,"response":{}}`))
	}))
	t.Cleanup(srvA.Close)
	t.Cleanup(srvB.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vtx-a
    kind: vertexai-native
    base_url: "` + srvA.URL + `/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: VTX_KEY
  - id: vtx-b
    kind: vertexai-native
    base_url: "` + srvB.URL + `/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: VTX_KEY
models:
  "veo-m":
    capabilities: [chat, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: vtx-a
        - provider: vtx-b
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	ctx := context.Background()
	_, err = eng.RouteVertexLRO(ctx, "veo-m", "fetchPredictOperation", []byte(`{"operationName":"x"}`), "vtx-a")
	if err != nil {
		t.Fatal(err)
	}
	if countA != 1 || countB != 0 {
		t.Fatalf("expected fetch to hit vtx-a only: countA=%d countB=%d", countA, countB)
	}
}
