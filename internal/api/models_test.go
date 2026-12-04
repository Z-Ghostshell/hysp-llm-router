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
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestModels_list_capabilitiesAndFilter(t *testing.T) {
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
models:
  "gpt-realtime-1.5":
    upstream_model: gpt-realtime-1.5
    capabilities: [realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  "gpt-5.4-mini":
    upstream_model: gpt-5.4-mini
    capabilities: [chat]
    input_modalities: [image, text, image]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  my-voice:
    upstream_model: gpt-realtime-1.5
    capabilities: [realtime]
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

	t.Run("all", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models")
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
				ID                string   `json:"id"`
				Capabilities      []string `json:"capabilities"`
				InputModalities   []string `json:"input_modalities"`
				Accounts          []string `json:"accounts"`
				InboundClientAPIs []struct {
					ID    string `json:"id"`
					Label string `json:"label"`
				} `json:"inbound_client_apis"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Data) != 3 {
			t.Fatalf("want 3 models, got %d", len(out.Data))
		}
		if out.Data[0].ID != "gpt-5.4-mini" {
			t.Fatalf("sort: first id %s", out.Data[0].ID)
		}
		for _, row := range out.Data {
			if len(row.Accounts) != 1 || row.Accounts[0] != "oa" {
				t.Fatalf("model %q: want accounts [oa], got %v", row.ID, row.Accounts)
			}
			if row.ID == "gpt-5.4-mini" && !reflect.DeepEqual(row.InputModalities, []string{"image", "text"}) {
				t.Fatalf("model %q: want input modalities [image text], got %v", row.ID, row.InputModalities)
			}
		}
		byID := map[string][]string{}
		for _, row := range out.Data {
			ids := make([]string, len(row.InboundClientAPIs))
			for i, a := range row.InboundClientAPIs {
				ids[i] = a.ID
			}
			byID[row.ID] = ids
		}
		if !reflect.DeepEqual(byID["gpt-5.4-mini"], []string{"openai_chat", "openai_responses", "openai_images", "openai_audio_speech"}) {
			t.Fatalf("gpt-5.4-mini inbound apis: %+v", byID["gpt-5.4-mini"])
		}
		if !reflect.DeepEqual(byID["gpt-realtime-1.5"], []string{"openai_chat", "openai_responses", "openai_images", "openai_audio_speech", "openai_realtime"}) {
			t.Fatalf("gpt-realtime-1.5 inbound apis: %+v", byID["gpt-realtime-1.5"])
		}
		if !reflect.DeepEqual(byID["my-voice"], []string{"openai_chat", "openai_responses", "openai_images", "openai_audio_speech", "openai_realtime"}) {
			t.Fatalf("my-voice inbound apis: %+v", byID["my-voice"])
		}
	})

	t.Run("capability_chat", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models?capability=chat")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Data) != 1 || out.Data[0].ID != "gpt-5.4-mini" {
			t.Fatalf("got %+v", out.Data)
		}
	})

	t.Run("capability_realtime", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models?capability=realtime")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Data) != 2 {
			t.Fatalf("want 2 realtime models, got %+v", out.Data)
		}
	})

	t.Run("invalid_capability", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models?capability=foo")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("status %d", res.StatusCode)
		}
	})
}

func TestModels_list_imageAndVideoCapabilities(t *testing.T) {
	t.Setenv("TEST_VX_KEY", "vx-test")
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
    base_url: ""
    api_key_env: TEST_VX_KEY
models:
  "gemini-3.1-flash-image":
    capabilities: [chat, image]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
  "veo-3.1-generate-001":
    capabilities: [chat, video]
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

	t.Run("capability_image", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models?capability=image")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Data) != 1 || out.Data[0].ID != "gemini-3.1-flash-image" {
			t.Fatalf("got %+v", out.Data)
		}
	})

	t.Run("capability_video", func(t *testing.T) {
		res, err := http.Get(ts.URL + "/v1/models?capability=video")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Data) != 1 || out.Data[0].ID != "veo-3.1-generate-001" {
			t.Fatalf("got %+v", out.Data)
		}
	})
}

func TestModels_list_audioCapability(t *testing.T) {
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
models:
  "whisper-1":
    upstream_model: whisper-1
    capabilities: [audio, chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  "tts-1":
    upstream_model: tts-1
    capabilities: [audio, chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  "gpt-5.4-mini":
    upstream_model: gpt-5.4-mini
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

	res, err := http.Get(ts.URL + "/v1/models?capability=audio")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 {
		t.Fatalf("want 2 audio models, got %+v", out.Data)
	}
	ids := []string{out.Data[0].ID, out.Data[1].ID}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	if ids[0] != "tts-1" || ids[1] != "whisper-1" {
		t.Fatalf("got ids %v", ids)
	}
}

func TestModels_inboundClientAPIs_providerKinds(t *testing.T) {
	t.Setenv("TEST_OA_KEY", "sk-test")
	t.Setenv("TEST_ANT_KEY", "sk-ant")
	t.Setenv("TEST_GEM_KEY", "gem-key")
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
  - id: claude
    kind: anthropic
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_ANT_KEY
  - id: gem
    kind: google-native
    base_url: "http://127.0.0.1:9"
    api_key_env: TEST_GEM_KEY
models:
  m-anthropic:
    upstream_model: claude-3-5-haiku
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: claude
  m-gemini-native:
    upstream_model: gemini-2.0-flash
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: gem
  m-openai:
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

	res, err := http.Get(ts.URL + "/v1/models")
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
			ID                string `json:"id"`
			InboundClientAPIs []struct {
				ID string `json:"id"`
			} `json:"inbound_client_apis"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"m-anthropic":     {"anthropic_messages"},
		"m-gemini-native": {"gemini_native"},
		"m-openai":        {"openai_chat", "openai_responses", "openai_images", "openai_audio_speech"},
	}
	got := make(map[string][]string, len(out.Data))
	for _, row := range out.Data {
		ids := make([]string, len(row.InboundClientAPIs))
		for i, a := range row.InboundClientAPIs {
			ids[i] = a.ID
		}
		got[row.ID] = ids
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inbound_client_apis\ngot  %#v\nwant %#v", got, want)
	}
}
