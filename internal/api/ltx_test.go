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
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestLTX_nativePassthroughBearerAndBinary(t *testing.T) {
	t.Setenv("LTX_TEST_KEY", "secret-ltx")

	var gotPath string
	var gotAuth string
	var gotBody []byte

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q want application/json", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{1, 2, 3, 4})
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: ltx-p
    kind: ltx
    base_url: "` + upstream.URL + `/v1"
    api_key_env: LTX_TEST_KEY
models:
  ltx-2-fast:
    upstream_model: ltx-2-fast-vendor
    capabilities: [video]
    routing:
      strategy: round_robin
      accounts:
        - provider: ltx-p
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	payload := []byte(`{"model":"ltx-2-fast","prompt":"sunset"}`)
	res, err := http.Post(ts.URL+"/v1/native/ltx/text-to-video", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	if gotPath != "/v1/text-to-video" {
		t.Fatalf("upstream path %q", gotPath)
	}
	if gotAuth != "Bearer secret-ltx" {
		t.Fatalf("Authorization %q", gotAuth)
	}
	var upstreamPayload map[string]json.RawMessage
	if err := json.Unmarshal(gotBody, &upstreamPayload); err != nil {
		t.Fatal(err)
	}
	modelRaw := upstreamPayload["model"]
	var modelStr string
	if err := json.Unmarshal(modelRaw, &modelStr); err != nil {
		t.Fatal(err)
	}
	if modelStr != "ltx-2-fast-vendor" {
		t.Fatalf("upstream model %q", modelStr)
	}
	rb, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(rb) != "\x01\x02\x03\x04" {
		t.Fatalf("response body %q", rb)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
}

func TestLTX_nativeExtendPassthroughJSONStatus(t *testing.T) {
	t.Setenv("LTX_TEST_KEY", "k")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/extend" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"type":"error"}`))
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: lp
    kind: ltx
    base_url: "` + upstream.URL + `/v1"
    api_key_env: LTX_TEST_KEY
models:
  ltx-2-fast:
    capabilities: [video]
    routing:
      accounts:
        - provider: lp
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	res, err := http.Post(ts.URL+"/v1/native/ltx/extend", "application/json", strings.NewReader(`{"model":"ltx-2-fast"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestLTX_unknownOperation404(t *testing.T) {
	t.Setenv("LTX_TEST_KEY", "k")
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: lp
    kind: ltx
    base_url: "` + upstream.URL + `/v1"
    api_key_env: LTX_TEST_KEY
models:
  ltx-2-fast:
    capabilities: [video]
    routing:
      accounts:
        - provider: lp
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	res, err := http.Post(ts.URL+"/v1/native/ltx/nope", "application/json", strings.NewReader(`{"model":"ltx-2-fast"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestLTX_injectsDefaultModel(t *testing.T) {
	t.Setenv("LTX_TEST_KEY", "k")

	var gotBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: lp
    kind: ltx
    base_url: "` + upstream.URL + `/v1"
    api_key_env: LTX_TEST_KEY
models:
  ltx-2-fast:
    capabilities: [video]
    routing:
      accounts:
        - provider: lp
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	res, err := http.Post(ts.URL+"/v1/native/ltx/text-to-video", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d %s", res.StatusCode, b)
	}
	var m map[string]any
	if err := json.Unmarshal(gotBody, &m); err != nil {
		t.Fatal(err)
	}
	if m["model"] != "ltx-2-fast" {
		t.Fatalf("model %#v", m["model"])
	}
}

func TestParseLTXUsageFields(t *testing.T) {
	fields := parseLTXUsageFields([]byte(`{"model":"ltx-2-fast","duration":6,"resolution":"1920x1080","fps":25}`))
	if fields.Model != "ltx-2-fast" || fields.Resolution != "1920x1080" {
		t.Fatalf("%+v", fields)
	}
	if fields.Duration == nil || *fields.Duration != 6 || fields.FPS == nil || *fields.FPS != 25 {
		t.Fatalf("duration/fps: %+v", fields)
	}
	meta := ltxUsageMeta("text-to-video", fields)
	if meta["api"] != "ltx_native" || meta["op"] != "text-to-video" || meta["duration"] != int64(6) || meta["fps"] != 25 {
		t.Fatalf("%#v", meta)
	}
	if parseLTXUsageFields([]byte(`{"prompt":"x"}`)).Duration != nil {
		t.Fatal("missing duration should stay nil")
	}
}
