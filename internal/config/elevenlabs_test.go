package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndex_elevenlabsDefaultsXiAPIKeyAndBaseURL(t *testing.T) {
	t.Setenv("ELEVENLABS_TEST_KEY", "cred")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: el
    kind: elevenlabs
    api_key_env: ELEVENLABS_TEST_KEY
models:
  m:
    capabilities: [audio]
    client_apis: [openai_audio_speech]
    routing:
      strategy: round_robin
      accounts:
        - provider: el
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	rp := idx.Providers["el"]
	if rp.AuthHeader != "xi-api-key" {
		t.Fatalf("AuthHeader: got %q want xi-api-key", rp.AuthHeader)
	}
	if !strings.Contains(rp.BaseURL, "api.elevenlabs.io") {
		t.Fatalf("BaseURL: got %q", rp.BaseURL)
	}
	sat := SatisfiableClientAPIs("m", idx.Models["m"], idx)
	if _, ok := sat["openai_audio_speech"]; !ok {
		t.Fatal("expected openai_audio_speech")
	}
	if _, ok := sat["openai_audio_transcriptions"]; ok {
		t.Fatal("elevenlabs should not advertise openai_audio_transcriptions")
	}
}
