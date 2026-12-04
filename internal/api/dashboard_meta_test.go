package api

import (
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

func TestDashboardMeta_routerInboundKey(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	for _, tc := range []struct {
		name   string
		yaml   string
		assert func(t *testing.T, v bool)
	}{
		{
			name: "not_required_when_empty",
			yaml: `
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
`,
			assert: func(t *testing.T, v bool) {
				if v {
					t.Fatalf("expected router_inbound_key_required false, got true")
				}
			},
		},
		{
			name: "required_when_set",
			yaml: `
server:
  listen: ":0"
router:
  api_key_env: "TEST_ROUTER_INBOUND"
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
`,
			assert: func(t *testing.T, v bool) {
				if !v {
					t.Fatalf("expected router_inbound_key_required true, got false")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.yaml), 0o600); err != nil {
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

			res, err := http.Get(ts.URL + "/v1/dashboard/meta")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK {
				b, _ := io.ReadAll(res.Body)
				t.Fatalf("status = %d body = %q", res.StatusCode, b)
			}
			var out struct {
				RouterInboundKeyRequired bool `json:"router_inbound_key_required"`
				AdminAPIKeyRequired      bool `json:"admin_api_key_required"`
			}
			if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
			tc.assert(t, out.RouterInboundKeyRequired)
			if out.AdminAPIKeyRequired {
				t.Fatalf("expected admin_api_key_required false, got true")
			}
		})
	}
}
