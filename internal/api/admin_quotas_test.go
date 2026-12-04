package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func quotaTestServer(t *testing.T, attach bool) *httptest.Server {
	t.Helper()
	srv := quotaTestBackend(t, attach)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts
}

// quotaTestBackend builds the API server behind quotaTestServer, so a test that
// needs to attach something else (the alert evaluator) can reuse the same config.
func quotaTestBackend(t *testing.T, attach bool) *Server {
	t.Helper()
	t.Setenv("TEST_OA_KEY", "sk-test")
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	content := `
server:
  listen: ":0"
cluster:
  instance_id: test-instance
observability:
  quota_sampling:
    enabled: true
    interval: 1s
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
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_rpm: 60
          max_tpm: 1000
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
	if attach {
		sampler := quotastats.NewSampler(eng, nil, quotastats.Options{
			InstanceID: cfg.InstanceID("fallback"),
			Interval:   time.Minute,
			SkipIdle:   cfg.Observability.QuotaSampling.SkipIdleEnabled(),
		})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go sampler.Run(ctx)
		// Run takes an immediate pass; wait for it so the snapshot is populated.
		deadline := time.Now().Add(2 * time.Second)
		for len(sampler.Snapshot().Quotas) == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		srv.AttachQuotaStats(sampler)
	}
	return srv
}

func TestAdminQuotas_liveSnapshotWithoutDatabase(t *testing.T) {
	ts := quotaTestServer(t, true)
	res, err := http.Get(ts.URL + "/v1/admin/quotas")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
	var out struct {
		InstanceID string `json:"instance_id"`
		Persisted  bool   `json:"persisted"`
		Quotas     []struct {
			QuotaKey    string  `json:"quota_key"`
			MaxRPM      int64   `json:"max_rpm"`
			MaxTPM      int64   `json:"max_tpm"`
			Utilization float64 `json:"utilization"`
			Members     []struct {
				Model    string `json:"model"`
				Provider string `json:"provider"`
			} `json:"members"`
		} `json:"quotas"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.InstanceID != "test-instance" {
		t.Fatalf("instance_id: %q", out.InstanceID)
	}
	if out.Persisted {
		t.Fatal("expected persisted=false with no database")
	}
	if len(out.Quotas) != 1 {
		t.Fatalf("expected the configured quota, got %+v", out.Quotas)
	}
	q := out.Quotas[0]
	if q.QuotaKey != "models/m1|oa|" {
		t.Fatalf("expected the synthesized default key, got %q", q.QuotaKey)
	}
	if q.MaxRPM != 60 || q.MaxTPM != 1000 {
		t.Fatalf("limits: rpm=%d tpm=%d", q.MaxRPM, q.MaxTPM)
	}
	if len(q.Members) != 1 || q.Members[0].Provider != "oa" {
		t.Fatalf("members: %+v", q.Members)
	}
}

func TestAdminQuotas_fleetScopeAttributesTheWindowByInstance(t *testing.T) {
	ts := quotaTestServer(t, true)
	res, err := http.Get(ts.URL + "/v1/admin/quotas?scope=fleet")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
	var out struct {
		Scope  string `json:"scope"`
		Quotas []struct {
			ByInstance map[string]struct {
				RPM int64 `json:"rpm"`
			} `json:"by_instance"`
		} `json:"quotas"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Scope != "fleet" {
		t.Fatalf("scope: %q", out.Scope)
	}
	if len(out.Quotas) != 1 {
		t.Fatalf("expected the configured quota, got %+v", out.Quotas)
	}
	// With no peer reporting, the whole window is this instance's — the fleet
	// view of a single-instance deployment.
	by := out.Quotas[0].ByInstance
	if len(by) != 1 {
		t.Fatalf("by_instance: %+v", by)
	}
	if _, ok := by["test-instance"]; !ok {
		t.Fatalf("expected the local instance id as a key, got %+v", by)
	}
}

func TestAdminQuotas_localScopeOmitsTheFleetBreakdown(t *testing.T) {
	ts := quotaTestServer(t, true)
	for _, q := range []string{"", "?scope=local"} {
		res, err := http.Get(ts.URL + "/v1/admin/quotas" + q)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Scope  string           `json:"scope"`
			Quotas []map[string]any `json:"quotas"`
		}
		err = json.NewDecoder(res.Body).Decode(&out)
		_ = res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if out.Scope != "local" {
			t.Fatalf("%q: scope = %q, want local by default", q, out.Scope)
		}
		if _, ok := out.Quotas[0]["by_instance"]; ok {
			t.Fatalf("%q: by_instance belongs to the fleet view only", q)
		}
	}
}

func TestAdminQuotas_rejectsAnUnknownScope(t *testing.T) {
	ts := quotaTestServer(t, true)
	res, err := http.Get(ts.URL + "/v1/admin/quotas?scope=galaxy")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.StatusCode)
	}
}

func TestAdminQuotas_disabledWhenNotSampling(t *testing.T) {
	ts := quotaTestServer(t, false)
	for _, path := range []string{"/v1/admin/quotas", "/v1/admin/quotas/timeseries"} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want 503", path, res.StatusCode)
		}
	}
}

func TestAdminQuotaMeta_reportsNoHistoryWithoutDatabase(t *testing.T) {
	ts := quotaTestServer(t, true)
	res, err := http.Get(ts.URL + "/v1/admin/quotas/meta")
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
	if out["enabled"] != false {
		t.Fatalf("expected enabled=false without a database, got %#v", out["enabled"])
	}
	if out["sampling"] != true {
		t.Fatalf("expected sampling=true, got %#v", out["sampling"])
	}
}

func TestAdminOverviewGatesCarryQuotaKeys(t *testing.T) {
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
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models:
  m1:
    upstream_model: m1
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_rpm: 30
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

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/admin/overview", nil)
	req.Header.Set("Authorization", "Bearer adm-secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Gates []struct {
			QuotaKey string `json:"quota_key"`
			Model    string `json:"model"`
			Members  []struct {
				Section string `json:"section"`
			} `json:"members"`
			Stats struct {
				MaxRPM        int   `json:"max_rpm"`
				RejectedTotal int64 `json:"rejected_total"`
			} `json:"stats"`
		} `json:"gates"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Gates) != 1 {
		t.Fatalf("expected one gate row, got %+v", out.Gates)
	}
	g := out.Gates[0]
	if g.QuotaKey == "" {
		t.Fatal("expected the gate row to carry a quota key")
	}
	if g.Model != "m1" || g.Stats.MaxRPM != 30 {
		t.Fatalf("gate row: %+v", g)
	}
	if len(g.Members) != 1 || g.Members[0].Section != config.SectionModels {
		t.Fatalf("members: %+v", g.Members)
	}
}
