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
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestAdminOverview_routeAbsentWhenUnconfigured(t *testing.T) {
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

	res, err := http.Get(ts.URL + "/v1/admin/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
}

func TestAdminOverview_successWithBearer(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("ADMIN_K", "adm-secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
router:
  admin_api_key_env: ADMIN_K
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models:
  zebra:
    upstream_model: zebra
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  alpha:
    upstream_model: alpha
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

	t.Run("unauthorized", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/admin/overview")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusUnauthorized {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("status = %d body = %q", res.StatusCode, b)
		}
	})

	t.Run("ok", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/admin/overview", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer adm-secret")
		res, err := http.DefaultClient.Do(req)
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
		if out["auth"] != "admin" {
			t.Fatalf("auth: %#v", out["auth"])
		}
		models, _ := out["models"].([]any)
		if len(models) != 2 {
			t.Fatalf("models: %#v", models)
		}
		ids := make([]string, 0, len(models))
		for _, m := range models {
			ids = append(ids, m.(string))
		}
		// sort.Strings order in handler
		if ids[0] != "alpha" || ids[1] != "zebra" {
			t.Fatalf("order: %v", ids)
		}
	})

	t.Run("x-api-key", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/admin/overview", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("x-api-key", "adm-secret")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("status = %d body = %q", res.StatusCode, b)
		}
	})
}

func TestBuildVersion(t *testing.T) {
	v := buildVersion()
	if strings.TrimSpace(v) == "" {
		t.Fatal("empty version")
	}
}
