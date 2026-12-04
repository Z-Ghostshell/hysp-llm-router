package router

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestRouteMessages_RetriesRetryableTransportError(t *testing.T) {
	t.Setenv("ANTHROPIC_KEY", "test-key")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("hijack unsupported")
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Fatalf("hijack: %v", err)
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"type":"message","role":"assistant","content":[{"type":"text","text":"ok"}]}`))
	}))
	t.Cleanup(srv.Close)

	eng := newMessagesTestEngine(t, srv.URL)
	body := []byte(`{"model":"claude-m","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	resp, err := eng.RouteMessages(context.Background(), body, "")
	if err != nil {
		t.Fatalf("RouteMessages: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("upstream hits = %d, want 2 (1 fail + 1 retry)", got)
	}
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"ok"`) {
		t.Fatalf("body %s", raw)
	}
}

func TestRouteMessages_SurfacesForwardErrorWithProvider(t *testing.T) {
	t.Setenv("ANTHROPIC_KEY", "test-key")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("hijack unsupported")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack: %v", err)
		}
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)

	eng := newMessagesTestEngine(t, srv.URL)
	body := []byte(`{"model":"claude-m","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	resp, err := eng.RouteMessages(context.Background(), body, "")
	if resp != nil {
		_ = resp.Body.Close()
		t.Fatalf("expected nil response, got status %d", resp.StatusCode)
	}
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, `cannot route /v1/messages for model "claude-m"`) {
		t.Fatalf("error missing route prefix: %v", err)
	}
	if !strings.Contains(msg, `provider anth-a`) {
		t.Fatalf("error missing provider: %v", err)
	}
	// After two transport failures the wrapped cause should still be present.
	if !errors.Is(err, io.EOF) && !strings.Contains(strings.ToLower(msg), "eof") &&
		!strings.Contains(strings.ToLower(msg), "connection reset") &&
		!strings.Contains(strings.ToLower(msg), "connection refused") &&
		!strings.Contains(strings.ToLower(msg), "closed") {
		t.Fatalf("error missing transport cause: %v", err)
	}
}

func newMessagesTestEngine(t *testing.T, baseURL string) *Engine {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
  breaker_cooldown: 1s
providers:
  - id: anth-a
    kind: anthropic
    base_url: "` + baseURL + `"
    api_key_env: ANTHROPIC_KEY
models:
  "claude-m":
    capabilities: [chat]
    client_apis: [anthropic_messages]
    routing:
      strategy: round_robin
      accounts:
        - provider: anth-a
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return NewEngine(cfg, idx, http.DefaultClient)
}
