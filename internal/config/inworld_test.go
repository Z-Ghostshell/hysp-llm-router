package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndex_inworldDefaultsBasicAuthAndBaseURL(t *testing.T) {
	t.Setenv("INWORLD_TEST_KEY", "cred")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: iw
    kind: inworld
    api_key_env: INWORLD_TEST_KEY
models:
  m:
    capabilities: [audio]
    routing:
      strategy: round_robin
      accounts:
        - provider: iw
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	rp := idx.Providers["iw"]
	if rp.AuthHeader != "basic" {
		t.Fatalf("AuthHeader: got %q want basic", rp.AuthHeader)
	}
	if !strings.Contains(rp.BaseURL, "api.inworld.ai") {
		t.Fatalf("BaseURL: got %q", rp.BaseURL)
	}
}
