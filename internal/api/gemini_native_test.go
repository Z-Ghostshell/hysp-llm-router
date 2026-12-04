package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func newGeminiAuthTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	const legacy = "legacy-shared-secret"
	t.Setenv("HYSP_LEGACY_KEY", legacy)

	cfg := &config.Config{
		Router: config.RouterAuth{APIKeyEnv: "HYSP_LEGACY_KEY"},
		Defaults: config.Defaults{
			UpstreamTimeout: 5 * time.Second,
		},
		AccountKeys: config.AccountKeysConfig{Enabled: false},
	}
	idx := &config.Index{Models: map[string]config.Model{}}
	eng := router.NewEngine(cfg, idx, NewDefaultClient())
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts
}

func TestHandleGeminiNative_unauthorized(t *testing.T) {
	ts := newGeminiAuthTestServer(t)

	res, err := http.Post(
		ts.URL+"/v1beta/models/foo:generateContent",
		"application/json",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestHandleGeminiNative_authorizedNotUnauthorized(t *testing.T) {
	ts := newGeminiAuthTestServer(t)

	req, err := http.NewRequest(
		http.MethodPost,
		ts.URL+"/v1beta/models/foo:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer legacy-shared-secret")
	req.Header.Set("Content-Type", "application/json")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusUnauthorized {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("expected non-401 with valid key, got %d body = %q", res.StatusCode, b)
	}
}
