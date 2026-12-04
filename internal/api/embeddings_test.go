package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestEmbeddings_routeToOpenAI(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"model":"text-embedding-3-small"`) {
			t.Errorf("expected upstream body to contain rewritten model, got %s", b)
		}
		if ah := r.Header.Get("Authorization"); !strings.HasPrefix(ah, "Bearer ") {
			t.Errorf("expected Bearer auth, got %q", ah)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","embedding":[0.1,0.2]}]}`))
	}))
	t.Cleanup(up.Close)

	v1 := strings.TrimRight(up.URL, "/") + "/v1"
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
    base_url: "` + v1 + `"
    api_key_env: TEST_OA_KEY
models: {}
embedding_models:
  "embed-sm":
    upstream_model: text-embedding-3-small
    capabilities: [embedding]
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

	reqBody := `{"model":"embed-sm","input":"hi"}`
	res, err := http.Post(ts.URL+"/v1/embeddings", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var out struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 1 || len(out.Data[0].Embedding) != 2 {
		t.Fatalf("unexpected body: %+v", out)
	}
}

func TestEmbeddingModels_list(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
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
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_OA_KEY
models: {}
embedding_models:
  b-embed:
    upstream_model: text-embedding-3-large
    capabilities: [embedding]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  a-embed:
    upstream_model: text-embedding-3-small
    capabilities: [embedding]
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

	res, err := http.Get(ts.URL + "/v1/models?capability=embedding")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var out struct {
		Data []struct {
			ID                string   `json:"id"`
			Capabilities      []string `json:"capabilities"`
			InboundClientAPIs []struct {
				ID string `json:"id"`
			} `json:"inbound_client_apis"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 {
		t.Fatalf("want 2 models, got %+v", out)
	}
	if out.Data[0].ID != "a-embed" || out.Data[1].ID != "b-embed" {
		t.Fatalf("expected sorted ids, got %s %s", out.Data[0].ID, out.Data[1].ID)
	}
	for _, row := range out.Data {
		if len(row.Capabilities) != 1 || row.Capabilities[0] != router.CapabilityEmbedding {
			t.Fatalf("model %q: want capabilities [embedding], got %v", row.ID, row.Capabilities)
		}
		ids := make([]string, len(row.InboundClientAPIs))
		for i, a := range row.InboundClientAPIs {
			ids[i] = a.ID
		}
		if !reflect.DeepEqual(ids, []string{"openai_embeddings"}) {
			t.Fatalf("model %q: want [openai_embeddings], got %v", row.ID, ids)
		}
	}
}

func TestEmbeddingModels_inboundClientAPIs_vertex(t *testing.T) {
	t.Setenv("TEST_VX_KEY", "vertex-test-key")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx
    kind: vertexai-native
    base_url: "http://127.0.0.1:9/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: TEST_VX_KEY
    project_id: p
    location: us-central1
models: {}
embedding_models:
  gem-embed:
    upstream_model: gemini-embedding-001
    capabilities: [embedding]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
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

	res, err := http.Get(ts.URL + "/v1/models?capability=embedding")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var out struct {
		Data []struct {
			ID                string   `json:"id"`
			Capabilities      []string `json:"capabilities"`
			InboundClientAPIs []struct {
				ID string `json:"id"`
			} `json:"inbound_client_apis"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 1 || out.Data[0].ID != "gem-embed" {
		t.Fatalf("got %+v", out.Data)
	}
	if len(out.Data[0].Capabilities) != 1 || out.Data[0].Capabilities[0] != router.CapabilityEmbedding {
		t.Fatalf("capabilities: %+v", out.Data[0].Capabilities)
	}
	if len(out.Data[0].InboundClientAPIs) != 1 || out.Data[0].InboundClientAPIs[0].ID != "openai_embeddings_vertex" {
		t.Fatalf("vertex embed inbound apis: %+v", out.Data[0].InboundClientAPIs)
	}
}

func TestEmbeddings_vertexaiNative(t *testing.T) {
	t.Setenv("TEST_VX_KEY", "vertex-test-key")
	vx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("want POST, got %s", r.Method)
		}
		if !strings.HasSuffix(r.URL.Path, "/v1/publishers/google/models/gemini-embedding-001:predict") {
			t.Errorf("unexpected path: %q", r.URL.Path)
		}
		if r.URL.Query().Get("key") != "vertex-test-key" {
			t.Error("expected ?key= query")
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "instances") {
			t.Errorf("expected vertex request body, got %s", b)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"predictions":[{"embeddings":{"values":[0.1,0.2,0.3]}}]}`))
	}))
	t.Cleanup(vx.Close)
	base := strings.TrimRight(vx.URL, "/") + "/v1/publishers/google/models"

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx-emb
    kind: vertexai-native
    base_url: "` + base + `"
    api_key_env: TEST_VX_KEY
models: {}
embedding_models:
  "gem-embed":
    upstream_model: gemini-embedding-001
    capabilities: [embedding]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx-emb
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

	reqBody := `{"model":"gem-embed","input":"hello from test"}`
	res, err := http.Post(ts.URL+"/v1/embeddings", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var out struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Model string `json:"model"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "gemini-embedding-001" {
		t.Fatalf("model field: %q", out.Model)
	}
	if len(out.Data) != 1 || len(out.Data[0].Embedding) != 3 {
		t.Fatalf("unexpected data: %+v", out)
	}
}
