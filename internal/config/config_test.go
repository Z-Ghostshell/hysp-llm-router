package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadExampleConfig(t *testing.T) {
	t.Setenv("TEST_OPENAI_KEY", "sk-test")
	t.Setenv("TEST_GEMINI_KEY", "gemini-test")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: TEST_OPENAI_KEY
  - id: gm
    kind: google
    base_url: ""
    api_key_env: TEST_GEMINI_KEY
models:
  "gpt-4o-mini":
    upstream_model: "gpt-4o-mini"
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
  "google/gemini-2.5-flash":
    upstream_model: "gemini-2.5-flash"
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: gm
catalog:
  auto:
    - model: gpt-4o-mini
      price: 1
      latency: 2
      context_window: 128000
    - model: google/gemini-2.5-flash
      price: 2
      latency: 1
      context_window: 1000000
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Listen != ":0" {
		t.Fatalf("listen: %s", cfg.Server.Listen)
	}
	if _, ok := idx.Models["google/gemini-2.5-flash"]; !ok {
		t.Fatal("missing model")
	}
}

func TestIndex_embeddingModelsRequiresEmbeddingCapability(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models: {}
embedding_models:
  emb:
    upstream_model: text-embedding-3-small
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error: embedding_models must include embedding capability")
	}
}

func TestIndex_rejectsBothCapabilitiesAndProfile(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
capability_profiles:
  pc: [chat]
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    capabilities_profile: pc
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error when both capabilities and capabilities_profile are set")
	}
}

func TestIndex_rejectsSameIdInModelsAndEmbeddingModels(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  dup:
    upstream_model: dup
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
embedding_models:
  dup:
    upstream_model: text-embedding-3-small
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for duplicate id in models and embedding_models")
	}
}

func TestIndex_rejectsUnknownEndpointMode(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
    endpoint_mode: not-a-mode
models:
  m:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for unknown endpoint_mode")
	}
}

func TestIndex_rejectsBothSpeechVoicesAndProfile(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
speech_voice_profiles:
  p:
    - id: alloy
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices_profile: p
    speech_voices:
      - id: echo
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error when both speech_voices and speech_voices_profile are set")
	}
}

func TestIndex_resolvesSpeechVoicesProfile(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
speech_voice_profiles:
  openai_tts_standard:
    - id: alloy
    - id: sage
      name: Sage voice
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices_profile: openai_tts_standard
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := idx.Models["tts"]
	if len(m.SpeechVoices) != 2 {
		t.Fatalf("voices: got %d", len(m.SpeechVoices))
	}
	if m.SpeechVoices[0].ID != "alloy" || m.SpeechVoices[1].Name != "Sage voice" {
		t.Fatalf("resolved: %+v", m.SpeechVoices)
	}
}

func TestIndex_rejectsDuplicateSpeechVoice(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices:
      - id: alloy
      - id: alloy
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for duplicate speech_voices id")
	}
}

func TestIndex_normalizesSpeechVoiceDefaults(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  tts:
    upstream_model: tts
    capabilities: [audio]
    speech_voices:
      - id: alloy
      - id: echo
        name: Echo voice
      - id: sage
        description: Warm tone
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := idx.Models["tts"]
	if len(m.SpeechVoices) != 3 {
		t.Fatalf("voices: got %d", len(m.SpeechVoices))
	}
	if m.SpeechVoices[0].Name != "alloy" || m.SpeechVoices[0].ID != "alloy" {
		t.Fatalf("voice0: %+v", m.SpeechVoices[0])
	}
	if m.SpeechVoices[1].Name != "Echo voice" {
		t.Fatalf("voice1 name: %q", m.SpeechVoices[1].Name)
	}
	if m.SpeechVoices[2].Description != "Warm tone" {
		t.Fatalf("voice2 description: %q", m.SpeechVoices[2].Description)
	}
}

func TestEffectiveEndpointMode_defaultsEmptyToOpenAI(t *testing.T) {
	p := Provider{EndpointMode: ""}
	if g := EffectiveEndpointMode(&p); g != "openai" {
		t.Fatalf("empty: got %q", g)
	}
	p2 := Provider{EndpointMode: "configured"}
	if g := EffectiveEndpointMode(&p2); g != "configured" {
		t.Fatalf("configured: got %q", g)
	}
}

func TestIndex_rejectsConfiguredEndpointModeOnNonOpenAI(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: gm
    kind: google
    base_url: "https://example.com"
    api_key_env: K
    endpoint_mode: configured
models:
  m:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: gm
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error: endpoint_mode configured only for kind openai")
	}
}

func TestIndex_rejectsUnknownAuthHeader(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
    auth_header: not-valid
models:
  m:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for unknown auth_header")
	}
}

func TestIndex_acceptsValidAuthHeader(t *testing.T) {
	t.Setenv("K", "x")
	cases := []struct {
		name       string
		extraLines string
		want       string
	}{
		{"empty", "", "bearer"},
		{"bearer", "    auth_header: bearer\n", "bearer"},
		{"api-key", "    auth_header: api-key\n", "api-key"},
		{"basic", "    auth_header: basic\n", "basic"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "cfg.yaml")
			content := fmt.Sprintf(`
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
%s
models:
  m:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`, tc.extraLines)
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, idx, err := Load(p)
			if err != nil {
				t.Fatal(err)
			}
			rp := idx.Providers["oa"]
			if rp.AuthHeader != tc.want {
				t.Fatalf("AuthHeader: got %q want %q", rp.AuthHeader, tc.want)
			}
		})
	}
}

func TestIndex_normalizesInputModalities(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    input_modalities: [Audio, text, image, audio, Video]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"audio", "image", "text", "video"}
	if got := idx.Models["m"].InputModalities; !reflect.DeepEqual(got, want) {
		t.Fatalf("input modalities: got %v, want %v", got, want)
	}
}

func TestIndex_acceptsVideoInputModality(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    input_modalities: [text, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"text", "video"}
	if got := idx.Models["m"].InputModalities; !reflect.DeepEqual(got, want) {
		t.Fatalf("input modalities: got %v, want %v", got, want)
	}
}

func TestIndex_rejectsInvalidInputModality(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    input_modalities: [smell]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for invalid input_modalities value")
	}
}

func TestIndex_acceptsRequestFixups(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    request_fixups: [normalize_chat_custom_tools]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := idx.Models["m"]
	if !m.HasRequestFixup("normalize_chat_custom_tools") {
		t.Fatal("expected normalize_chat_custom_tools fixup")
	}
	if len(m.RequestFixups) != 1 {
		t.Fatalf("request_fixups: %#v", m.RequestFixups)
	}
}

func TestIndex_rejectsUnknownRequestFixup(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [chat]
    request_fixups: [not_a_real_fixup]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for unknown request_fixups value")
	}
	if !strings.Contains(err.Error(), "unknown request_fixups") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoad_pinStrategy(t *testing.T) {
	t.Setenv("K", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  m:
    capabilities: [image]
    routing:
      strategy: pin
      accounts:
        - provider: oa
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.Models["m"].Routing.Strategy; got != "pin" {
		t.Fatalf("strategy %q want pin", got)
	}
}
