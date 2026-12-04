package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_speechVoicesAdapterInworld(t *testing.T) {
	t.Setenv("KIW", "basic-cred")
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
    api_key_env: KIW
models:
  tts-iw:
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
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := idx.Models["tts-iw"]
	if m.SpeechVoicesAdapter != "inworld" {
		t.Fatalf("adapter %q", m.SpeechVoicesAdapter)
	}
	if len(m.SpeechVoicesAdapterLanguages) != 1 || m.SpeechVoicesAdapterLanguages[0] != "EN_US" {
		t.Fatalf("langs %v", m.SpeechVoicesAdapterLanguages)
	}
	if len(m.SpeechVoices) != 0 {
		t.Fatalf("expected SpeechVoices cleared, got %d", len(m.SpeechVoices))
	}
}

func TestLoad_speechVoicesAdapterRejectsMixedList(t *testing.T) {
	t.Setenv("KIW", "x")
	t.Setenv("K", "y")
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
    api_key_env: KIW
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  bad:
    capabilities: [audio]
    speech_voices:
      - adapter: inworld
      - id: alloy
    routing:
      strategy: round_robin
      accounts:
        - provider: iw
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected error for mixed adapter + static speech_voices")
	}
}
