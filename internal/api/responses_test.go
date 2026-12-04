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

func TestResponses_passthroughRewriteModel(t *testing.T) {
	t.Setenv("TEST_KEY", "sk-upstream")
	var sawModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var m struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(body, &m); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sawModel = m.Model
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "` + upstream.URL + `/v1"
    api_key_env: TEST_KEY
models:
  logical-m:
    upstream_model: gpt-4o-mini
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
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

	payload := map[string]any{"model": "logical-m", "input": "hi"}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(ts.URL+"/v1/responses", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	if sawModel != "gpt-4o-mini" {
		t.Fatalf("upstream model: got %q want gpt-4o-mini", sawModel)
	}
}

func TestResponses_clientApisMetadataOnlyDoesNotBlockRuntime(t *testing.T) {
	t.Setenv("TEST_KEY", "sk-upstream")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "` + upstream.URL + `/v1"
    api_key_env: TEST_KEY
models:
  m-only-chat-in-metadata:
    capabilities: [chat]
    client_apis: [openai_chat]
    upstream_model: gpt-4o-mini
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("models_list_omits_responses", func(t *testing.T) {
		eng := router.NewEngine(cfg, idx, http.DefaultClient)
		srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
		ts := httptest.NewServer(srv.Router())
		t.Cleanup(ts.Close)
		res, err := http.Get(ts.URL + "/v1/models")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var out struct {
			Data []struct {
				ID                string `json:"id"`
				InboundClientAPIs []struct {
					ID string `json:"id"`
				} `json:"inbound_client_apis"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		var apis []string
		for _, row := range out.Data {
			if row.ID != "m-only-chat-in-metadata" {
				continue
			}
			for _, a := range row.InboundClientAPIs {
				apis = append(apis, a.ID)
			}
		}
		if len(apis) != 1 || apis[0] != "openai_chat" {
			t.Fatalf("inbound apis: %v", apis)
		}
	})

	t.Run("post_responses_still_works", func(t *testing.T) {
		eng := router.NewEngine(cfg, idx, http.DefaultClient)
		srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
		ts := httptest.NewServer(srv.Router())
		t.Cleanup(ts.Close)
		raw := []byte(`{"model":"m-only-chat-in-metadata","input":"x"}`)
		res, err := http.Post(ts.URL+"/v1/responses", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("status %d: %s", res.StatusCode, b)
		}
	})
}
