package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTPMCfg(t *testing.T, models string) string {
	t.Helper()
	t.Setenv("K_OA", "x")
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
    api_key_env: K_OA
models:
` + models
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad_maxTPMRejectedOnImageModel(t *testing.T) {
	path := writeTPMCfg(t, `
  img:
    capabilities: [image]
    client_apis: [openai_images]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_tpm: 1000
`)
	_, _, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "max_tpm is only valid") {
		t.Fatalf("expected max_tpm rejection on image model, got %v", err)
	}
}

func TestLoad_negativeMaxConcurrencyRejected(t *testing.T) {
	path := writeTPMCfg(t, `
  chat:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_concurrency: -1
`)
	_, _, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "max_concurrency") {
		t.Fatalf("expected max_concurrency error, got %v", err)
	}
}

func TestLoad_maxTPMAllowedOnChat(t *testing.T) {
	path := writeTPMCfg(t, `
  chat:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_tpm: 200000
          tpm_estimate:
            bytes_per_token: 4
            ewma_alpha: 0.2
`)
	_, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoad_maxTPMInvalidAlpha(t *testing.T) {
	path := writeTPMCfg(t, `
  chat:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
          max_tpm: 1000
          tpm_estimate:
            ewma_alpha: 2
`)
	_, _, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "ewma_alpha") {
		t.Fatalf("expected ewma_alpha error, got %v", err)
	}
}
