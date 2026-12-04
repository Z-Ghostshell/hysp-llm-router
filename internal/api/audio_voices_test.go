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
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"
)

func TestAudioVoices_listsYAMLStaticVoices(t *testing.T) {
	t.Setenv("K", "sk-test")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
router:
  api_key_env: ""
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices:
      - id: alloy
      - id: sage
        name: Sage
        description: Example desc
        group: base
      - id: role_a
        name: Role A
        group: icl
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

	res, err := http.Get(ts.URL + "/v1/audio/voices?model=tts")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var out struct {
		Object string `json:"object"`
		Model  string `json:"model"`
		Data   []struct {
			Object      string `json:"object"`
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Group       string `json:"group"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "tts" || len(out.Data) != 3 {
		t.Fatalf("out: %+v", out)
	}
	byID := map[string]struct {
		Name        string
		Description string
		Group       string
	}{}
	for _, row := range out.Data {
		byID[row.ID] = struct {
			Name        string
			Description string
			Group       string
		}{row.Name, row.Description, row.Group}
	}
	if byID["sage"].Group != "base" || byID["sage"].Description != "Example desc" {
		t.Fatalf("sage: %+v", byID["sage"])
	}
	if byID["role_a"].Group != "icl" {
		t.Fatalf("role_a: %+v", byID["role_a"])
	}

	fres, err := http.Get(ts.URL + "/v1/audio/voices?model=tts&group=icl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fres.Body.Close() }()
	var filtered struct {
		Data []struct {
			ID    string `json:"id"`
			Group string `json:"group"`
		} `json:"data"`
	}
	if err := json.NewDecoder(fres.Body).Decode(&filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Data) != 1 || filtered.Data[0].ID != "role_a" {
		t.Fatalf("group=icl filter: %+v", filtered.Data)
	}
	if out.Object != "list" {
		t.Fatalf("unexpected object: %q", out.Object)
	}
	if byID["alloy"].Name != "alloy" {
		t.Fatalf("alloy defaults name to id: %+v", byID["alloy"])
	}
}

func TestAudioVoices_requiresModelQuery(t *testing.T) {
	t.Setenv("K", "sk-test")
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
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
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

	res, err := http.Get(ts.URL + "/v1/audio/voices")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusBadRequest {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
}

func TestAudioVoices_unknownModel404(t *testing.T) {
	t.Setenv("K", "sk-test")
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
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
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

	res, err := http.Get(ts.URL + "/v1/audio/voices?model=nope")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
}

func TestAudioVoices_emptyWhenNoSpeechVoicesInYAML(t *testing.T) {
	t.Setenv("K", "sk-test")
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
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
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

	res, err := http.Get(ts.URL + "/v1/audio/voices?model=tts")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var out struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 0 {
		t.Fatalf("want empty data, got %d", len(out.Data))
	}
}

func TestAudioVoices_inworldAdapterProxiesList(t *testing.T) {
	t.Setenv("KIW", "cred")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/voices/v1/voices" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Basic cred" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		langs := r.URL.Query()["languages"]
		if len(langs) != 1 || langs[0] != "EN_US" {
			http.Error(w, "langs", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"voices": []map[string]string{
				{"voiceId": "Alex", "displayName": "Alex", "description": "Hi"},
			},
		})
	}))
	t.Cleanup(up.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: iw
    kind: inworld
    base_url: "` + up.URL + `"
    api_key_env: KIW
models:
  tts:
    upstream_model: inworld-tts-1.5-max
    capabilities: [audio]
    speech_voices:
      - adapter: inworld
        languages:
          - EN_US
    routing:
      strategy: round_robin
      accounts:
        - provider: iw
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

	res, err := http.Get(ts.URL + "/v1/audio/voices?model=tts")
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
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 1 || out.Data[0].ID != "Alex" {
		t.Fatalf("%+v", out.Data)
	}
}

func TestAudioVoices_modelQueryStillServesCatalogWhenVoiceRegistryConfigured(t *testing.T) {
	t.Setenv("K", "sk-test")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
router:
  api_key_env: ""
defaults:
  upstream_timeout: 30s
providers:
  - id: oa
    kind: openai
    base_url: "http://127.0.0.1:9/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices:
      - id: alloy
        name: Alloy
      - id: nova
        name: Nova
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
	// Non-nil voices store flips Router() into registry mode for mutation routes;
	// GET with ?model= must still return the YAML speech catalog.
	srv.voices = &voices.Store{}
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/v1/audio/voices?model=tts")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var out struct {
		Model string `json:"model"`
		Data  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "tts" || len(out.Data) != 2 {
		t.Fatalf("unexpected: %+v", out)
	}
	if out.Data[0].ID != "alloy" || out.Data[0].Name != "Alloy" {
		t.Fatalf("row0: %+v", out.Data[0])
	}
	if out.Data[1].ID != "nova" || out.Data[1].Name != "Nova" {
		t.Fatalf("row1: %+v", out.Data[1])
	}
}
