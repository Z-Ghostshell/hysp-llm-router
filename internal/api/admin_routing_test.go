package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func routingTestServer(t *testing.T) (*httptest.Server, *router.Engine) {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("ADMIN_K", "adm-secret")
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	content := `
server:
  listen: ":0"
router:
  admin_api_key_env: ADMIN_K
defaults:
  upstream_timeout: 30s
providers:
  - id: oa-a
    kind: openai
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: TEST_OA_KEY
  - id: oa-b
    kind: openai
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: TEST_OA_KEY
models:
  gpt-image-2:
    upstream_model: gpt-image-2
    capabilities: [image]
    routing:
      strategy: pin
      accounts:
        - provider: oa-a
        - provider: oa-b
  solo:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa-a
  grok:
    capabilities: [chat]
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
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	t.Cleanup(eng.Close)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts, eng
}

func routingDo(t *testing.T, ts *httptest.Server, method, path string, body []byte, auth bool) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.Header.Set("Authorization", "Bearer adm-secret")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestAdminRouting_unauthorized(t *testing.T) {
	ts, _ := routingTestServer(t)
	res := routingDo(t, ts, http.MethodGet, "/v1/admin/routing", nil, false)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestAdminRouting_putGetDelete(t *testing.T) {
	ts, eng := routingTestServer(t)

	res := routingDo(t, ts, http.MethodGet, "/v1/admin/routing", nil, true)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("GET status %d: %s", res.StatusCode, b)
	}
	var listed struct {
		Models []router.RoutingRow `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Models) != 1 || listed.Models[0].Model != "gpt-image-2" {
		t.Fatalf("list %+v", listed.Models)
	}

	putBody, _ := json.Marshal(map[string]string{"provider": "oa-b"})
	rrPut := routingDo(t, ts, http.MethodPut, "/v1/admin/routing/grok", putBody, true)
	defer func() { _ = rrPut.Body.Close() }()
	if rrPut.StatusCode != http.StatusBadRequest {
		t.Fatalf("round_robin pin status %d", rrPut.StatusCode)
	}

	resPut := routingDo(t, ts, http.MethodPut, "/v1/admin/routing/gpt-image-2", putBody, true)
	defer func() { _ = resPut.Body.Close() }()
	if resPut.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resPut.Body)
		t.Fatalf("PUT status %d: %s", resPut.StatusCode, b)
	}
	var row router.RoutingRow
	if err := json.NewDecoder(resPut.Body).Decode(&row); err != nil {
		t.Fatal(err)
	}
	if !row.Pinned || row.Active.Provider != "oa-b" {
		t.Fatalf("PUT body %+v", row)
	}
	pin, ok := eng.Pin("gpt-image-2")
	if !ok || pin.Provider != "oa-b" {
		t.Fatalf("engine pin %+v ok=%v", pin, ok)
	}

	bad := routingDo(t, ts, http.MethodPut, "/v1/admin/routing/gpt-image-2", []byte(`{"provider":"nope"}`), true)
	defer func() { _ = bad.Body.Close() }()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad provider status %d", bad.StatusCode)
	}

	missing := routingDo(t, ts, http.MethodPut, "/v1/admin/routing/nope", putBody, true)
	defer func() { _ = missing.Body.Close() }()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing model status %d", missing.StatusCode)
	}

	resDel := routingDo(t, ts, http.MethodDelete, "/v1/admin/routing/gpt-image-2", nil, true)
	defer func() { _ = resDel.Body.Close() }()
	if resDel.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resDel.Body)
		t.Fatalf("DELETE status %d: %s", resDel.StatusCode, b)
	}
	if _, ok := eng.Pin("gpt-image-2"); ok {
		t.Fatal("expected pin cleared")
	}
}
