package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// echoWSServer returns an httptest.Server that upgrades to WebSocket and echoes frames.
func echoWSServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			Subprotocols: []string{"realtime"},
		})
		if err != nil {
			t.Logf("echo accept: %v", err)
			return
		}
		defer func() { _ = conn.CloseNow() }()
		for {
			typ, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if err := conn.Write(r.Context(), typ, data); err != nil {
				return
			}
		}
	}))
}

func buildTestConfigWithRouterKey(t *testing.T, upstreamURL string, apiKey string) (*config.Config, *config.Index) {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("TEST_ROUTER_INBOUND", apiKey)

	wsURL := "ws" + strings.TrimPrefix(upstreamURL, "http")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
router:
  api_key_env: "TEST_ROUTER_INBOUND"
defaults:
  upstream_timeout: 30s
  realtime_dial_timeout: 5s
  realtime_max_duration: 10s
  realtime_idle_timeout: 3s
  realtime_max_msg_size: 1048576
providers:
  - id: oa
    kind: openai
    api_key_env: TEST_OA_KEY
    realtime_base_url: "` + wsURL + `/v1/realtime"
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
	return cfg, idx
}

func buildTestConfig(t *testing.T, upstreamURL string) (*config.Config, *config.Index) {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")

	wsURL := "ws" + strings.TrimPrefix(upstreamURL, "http")

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
  realtime_dial_timeout: 5s
  realtime_max_duration: 10s
  realtime_idle_timeout: 3s
  realtime_max_msg_size: 1048576
providers:
  - id: oa
    kind: openai
    api_key_env: TEST_OA_KEY
    realtime_base_url: "` + wsURL + `/v1/realtime"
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
	return cfg, idx
}

func TestRealtimeProxy_EchoRoundTrip(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(routerSrv.URL, "http") + "/v1/realtime?model=gpt-realtime-1.5"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime"},
	})
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	// Send a text frame and expect echo.
	msg := `{"type":"session.update","session":{"type":"realtime"}}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}

	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("type: got %v, want Text", typ)
	}
	if string(data) != msg {
		t.Fatalf("echo mismatch: got %q", string(data))
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
}

func TestRealtimeProxy_MissingModel(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	// No ?model= param → should get 400.
	resp, err := http.Get(routerSrv.URL + "/v1/realtime")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400", resp.StatusCode)
	}
}

func TestRealtimeProxy_UnknownModel(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	resp, err := http.Get(routerSrv.URL + "/v1/realtime?model=nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400", resp.StatusCode)
	}
}

func TestRealtimeProxy_MultipleFrames(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(routerSrv.URL, "http") + "/v1/realtime?model=gpt-realtime-1.5"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime"},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	for i := 0; i < 5; i++ {
		msg := `{"seq":` + string(rune('0'+i)) + `}`
		if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if string(data) != msg {
			t.Fatalf("frame %d: got %q want %q", i, string(data), msg)
		}
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
}

func TestRealtimeProxy_BinaryFrames(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(routerSrv.URL, "http") + "/v1/realtime?model=gpt-realtime-1.5"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime"},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	binData := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE}
	if err := conn.Write(ctx, websocket.MessageBinary, binData); err != nil {
		t.Fatalf("write: %v", err)
	}

	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("type: got %v, want Binary", typ)
	}
	if len(data) != len(binData) {
		t.Fatalf("len: got %d, want %d", len(data), len(binData))
	}
	for i := range binData {
		if data[i] != binData[i] {
			t.Fatalf("byte %d: got %x, want %x", i, data[i], binData[i])
		}
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
}

func TestRealtimeProxy_DrainOnShutdown(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	cfg, idx := buildTestConfig(t, echo.URL)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(routerSrv.URL, "http") + "/v1/realtime?model=gpt-realtime-1.5"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime"},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	// Give the proxy goroutine time to start.
	time.Sleep(50 * time.Millisecond)

	// Drain should cancel all sessions.
	srv.DrainRealtime()

	// Next read should fail (connection closed by proxy).
	_, _, err = conn.Read(ctx)
	if err == nil {
		t.Fatal("expected error after drain")
	}
}

func TestRealtimeProxy_AcceptsAPIKeyInQuery(t *testing.T) {
	echo := echoWSServer(t)
	t.Cleanup(echo.Close)

	secret := "inbound-ws-test-key-abc"
	cfg, idx := buildTestConfigWithRouterKey(t, echo.URL, secret)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)

	routerSrv := httptest.NewServer(srv.Router())
	t.Cleanup(routerSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(routerSrv.URL, "http") +
		"/v1/realtime?model=gpt-realtime-1.5&api_key=" + secret
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime"},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	msg := `{"type":"ping"}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("type: got %v, want Text", typ)
	}
	if string(data) != msg {
		t.Fatalf("echo: got %q, want %q", string(data), msg)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")
}
