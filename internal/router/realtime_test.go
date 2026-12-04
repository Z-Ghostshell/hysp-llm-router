package router

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestRouteRealtime_SelectsOpenAIProvider(t *testing.T) {
	t.Setenv("OA_KEY", "sk-test")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    api_key_env: OA_KEY
models:
  "gpt-realtime-1.5":
    upstream_model: gpt-realtime-1.5
    capabilities: [realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	route, err := eng.RouteRealtime(context.Background(), "gpt-realtime-1.5", "")
	if err != nil {
		t.Fatal(err)
	}
	defer route.Gate.Release()
	if route.Provider.ID != "oa" {
		t.Fatalf("provider: got %q want oa", route.Provider.ID)
	}
	if route.UpstreamName != "gpt-realtime-1.5" {
		t.Fatalf("upstream: got %q want gpt-realtime-1.5", route.UpstreamName)
	}
}

func TestRouteRealtime_SkipsNonRealtimeProviders(t *testing.T) {
	t.Setenv("GEM_KEY", "gem-test")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: gm
    kind: google
    api_key_env: GEM_KEY
models:
  "some-model":
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: gm
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	_, err = eng.RouteRealtime(context.Background(), "some-model", "")
	if err == nil {
		t.Fatal("expected error for non-realtime provider")
	}
	if err != ErrCapacityExhausted {
		t.Fatalf("expected ErrCapacityExhausted, got %v", err)
	}
}

func TestRouteRealtime_UnknownModel(t *testing.T) {
	t.Setenv("OA_KEY", "sk-test")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    api_key_env: OA_KEY
models:
  "gpt-realtime-1.5":
    capabilities: [realtime]
    upstream_model: gpt-realtime-1.5
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, idx, http.DefaultClient)
	_, err = eng.RouteRealtime(context.Background(), "nonexistent", "")
	if err == nil {
		t.Fatal("expected error for unknown model")
	}
}

func TestRouteRealtime_AffinityHash(t *testing.T) {
	t.Setenv("OA_KEY", "sk-test")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa-a
    kind: openai
    api_key_env: OA_KEY
  - id: oa-b
    kind: openai
    api_key_env: OA_KEY
models:
  "gpt-realtime-1.5":
    capabilities: [realtime]
    upstream_model: gpt-realtime-1.5
    routing:
      strategy: round_robin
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

	// Same affinity key should always route to the same provider.
	var first string
	for i := 0; i < 10; i++ {
		route, err := eng.RouteRealtime(context.Background(), "gpt-realtime-1.5", "session-xyz")
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = route.Provider.ID
		}
		if route.Provider.ID != first {
			t.Fatalf("affinity broken: got %q, expected %q", route.Provider.ID, first)
		}
		route.Gate.Release()
	}
}
