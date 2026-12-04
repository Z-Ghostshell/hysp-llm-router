package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_vertexAIAccountKind(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	t.Setenv("K_VX", "vertex-key")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx
    kind: vertex-ai
    project_id: test-proj
    location: global
    api_key_env: K_VX
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
models:
  m1:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
          kind: vertexai-native
  m2:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
          kind: vertexai
          upstream_model: google/gemini-1
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a1 := idx.Models["m1"].Routing.Accounts[0]
	if g, w := EffectiveKind(idx.Providers["vx"].Provider, a1), "vertexai-native"; g != w {
		t.Fatalf("m1 effective kind: got %q want %q", g, w)
	}
	a2 := idx.Models["m2"].Routing.Accounts[0]
	if g, w := EffectiveKind(idx.Providers["vx"].Provider, a2), "vertexai"; g != w {
		t.Fatalf("m2 effective kind: got %q want %q", g, w)
	}
}

func TestLoad_vertexAIRequiresAccountKind(t *testing.T) {
	t.Setenv("K_VX", "vertex-key")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx
    kind: vertex-ai
    project_id: test-proj
    location: global
    api_key_env: K_VX
models:
  m1:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error when vertex-ai provider account omits kind")
	}
}

func TestLoad_clientAPIsValidation(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	t.Setenv("K_VX", "k")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx
    kind: vertex-ai
    project_id: p
    location: global
    api_key_env: K_VX
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
models:
  bad:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
          kind: vertexai-native
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error: openai_chat not satisfiable by vertexai-native only")
	}
}

func TestLoad_clientAPIs_openaiResponsesRequiresOpenaiKind(t *testing.T) {
	t.Setenv("K_VX", "k")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vx
    kind: vertex-ai
    project_id: p
    location: global
    api_key_env: K_VX
models:
  bad:
    capabilities: [chat]
    client_apis: [openai_responses]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
          kind: vertexai-native
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error: openai_responses not satisfiable by vertexai-native only")
	}
}

func TestLoad_clientAPIs_openaiResponsesOnOpenaiOK(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
models:
  m1:
    capabilities: [chat]
    client_apis: [openai_responses]
    routing:
      strategy: round_robin
      accounts:
        - provider: openai
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Models["m1"].ClientAPIs) != 1 || idx.Models["m1"].ClientAPIs[0] != "openai_responses" {
		t.Fatalf("client_apis: %+v", idx.Models["m1"].ClientAPIs)
	}
	_ = cfg
}

func TestLoad_clientAPIs_openaiAudioTranscriptionsOnOpenaiOK(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
models:
  stt:
    capabilities: [audio]
    client_apis: [openai_audio_transcriptions]
    routing:
      strategy: round_robin
      accounts:
        - provider: openai
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Models["stt"].ClientAPIs) != 1 || idx.Models["stt"].ClientAPIs[0] != "openai_audio_transcriptions" {
		t.Fatalf("client_apis: %+v", idx.Models["stt"].ClientAPIs)
	}
	_ = cfg
}

func TestLoad_clientAPIs_minimaxVideoOK(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: h3
    kind: minimax
    base_url: https://h3-api.example
models:
  minimax-h3-local:
    upstream_model: MiniMax-H3
    capabilities: [video]
    client_apis: [minimax_video]
    routing:
      strategy: round_robin
      accounts:
        - provider: h3
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Models["minimax-h3-local"].ClientAPIs) != 1 || idx.Models["minimax-h3-local"].ClientAPIs[0] != "minimax_video" {
		t.Fatalf("client_apis: %+v", idx.Models["minimax-h3-local"].ClientAPIs)
	}
	_ = cfg
}

func TestLoad_clientAPIs_xaiVideoOK(t *testing.T) {
	t.Setenv("K_XAI", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: xa
    kind: xai
    api_key_env: K_XAI
models:
  vid:
    capabilities: [video]
    client_apis: [openai_videos]
    routing:
      strategy: round_robin
      accounts:
        - provider: xa
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Models["vid"].ClientAPIs) != 1 || idx.Models["vid"].ClientAPIs[0] != "openai_videos" {
		t.Fatalf("client_apis: %+v", idx.Models["vid"].ClientAPIs)
	}
	_ = cfg
}

func TestLoad_openaiProviderRejectsKindOverride(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
models:
  m1:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: openai
          kind: vertexai-native
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for invalid kind override on openai provider")
	}
}

func TestModelSpeechStreamingSupported(t *testing.T) {
	t.Setenv("K_OPENAI", "x")
	t.Setenv("K_IW", "y")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: openai
    kind: openai
    api_key_env: K_OPENAI
  - id: iw
    kind: inworld
    api_key_env: K_IW
models:
  m-openai:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: openai
  m-inworld:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: iw
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !ModelSpeechStreamingSupported(idx, "m-openai", idx.Models["m-openai"]) {
		t.Fatal("openai-routed model with TTS should expose speech_streaming")
	}
	if !ModelSpeechStreamingSupported(idx, "m-inworld", idx.Models["m-inworld"]) {
		t.Fatal("inworld-routed model with TTS should expose speech_streaming")
	}
}
