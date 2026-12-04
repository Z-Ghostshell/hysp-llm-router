package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func accountAPITestConfig(t *testing.T) (*config.Config, *config.Index) {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("TEST_DB_DSN", "postgres://localhost/test")
	t.Setenv("TEST_ADMIN_KEY", "admin-secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
router:
  api_key_env: ""
  admin_api_key_env: TEST_ADMIN_KEY
database:
  dsn_env: TEST_DB_DSN
defaults:
  upstream_timeout: 30s
account_keys:
  enabled: true
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models:
  m1:
    upstream_model: m1
    capabilities: [chat]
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

func accountAPITestServer(t *testing.T) *httptest.Server {
	t.Helper()
	cfg, idx := accountAPITestConfig(t)
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	return httptest.NewServer(srv.Router())
}

func TestAccountAPI_unavailableWhenStoreMissing(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	for _, path := range []string{
		"/v1/account/me",
		"/v1/account/keys",
		"/v1/account/usage",
		"/v1/account/usage/timeseries",
	} {
		t.Run(path, func(t *testing.T) {
			res, err := http.Get(ts.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusServiceUnavailable {
				b, _ := io.ReadAll(res.Body)
				t.Fatalf("status = %d body = %q", res.StatusCode, b)
			}
		})
	}
}

func TestAccountAPI_patchKeyUnavailableWhenStoreMissing(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindAdmin)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPatch, ts.URL+"/v1/account/keys/1", strings.NewReader(`{"label":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+plain)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusServiceUnavailable {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestAccountAPI_rejectsServiceKeyWhenStoreMissing(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindService)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/account/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+plain)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusServiceUnavailable {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestAccountAPI_disabledWhenAccountKeysOff(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
router:
  api_key_env: ""
defaults:
  upstream_timeout: 30s
account_keys:
  enabled: false
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models:
  m1:
    upstream_model: m1
    capabilities: [chat]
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
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/v1/account/me")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusServiceUnavailable {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestAccountAPI_portalBootstrapUnavailableWhenStoreMissing(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindPortalBootstrap)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(
		ts.URL+"/v1/account/portal-bootstrap/consume",
		"application/json",
		strings.NewReader(`{"token":"`+plain+`"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusServiceUnavailable {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("consume status = %d body = %q", res.StatusCode, b)
	}

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/admin/accounts/test/portal-bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer admin-secret")
	res2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res2.Body.Close() }()
	if res2.StatusCode != http.StatusServiceUnavailable {
		b, _ := io.ReadAll(res2.Body)
		t.Fatalf("mint status = %d body = %q", res2.StatusCode, b)
	}
}

func TestAccountAPI_consumePortalBootstrapInvalidFormat(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	res, err := http.Post(ts.URL+"/v1/account/portal-bootstrap/consume", "application/json", strings.NewReader(`{"token":"pb-hysp-notvalid"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestAccountAPI_mintPortalBootstrapUnauthorized(t *testing.T) {
	ts := accountAPITestServer(t)
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/admin/accounts/test/portal-bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}
