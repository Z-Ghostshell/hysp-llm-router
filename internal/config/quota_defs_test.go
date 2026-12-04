package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeQuotaConfig lays out a main config plus a shared definitions file and
// returns the main config path.
func writeQuotaConfig(t *testing.T, main, defs string) string {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(mainPath, []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}
	if defs != "" {
		if err := os.WriteFile(filepath.Join(dir, "quotas.yaml"), []byte(defs), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return mainPath
}

const quotaDefsMain = `
quota_defs_file: quotas.yaml
models:
  gemini-3.5-flash:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      accounts:
        - provider: vertex-bundle-d
          kind: vertexai
          quota: vertex-d/us-central1/gemini-3.5-flash
        - provider: vertex-bundle-d
          kind: vertexai-native
          quota: vertex-d/us-central1/gemini-3.5-flash
`

const quotaDefsShared = `
providers:
  - id: vertex-bundle-d
    kind: vertexai
    project_id: your-gcp-project
    api_key_env: K_VERTEX_D
  - id: azure-openai-example
    kind: openai
    base_url: "https://example.openai.azure.com/openai/v1"
    api_key_env: K_AZURE_EXAMPLE
    endpoint_mode: configured

quotas:
  vertex-d/us-central1/gemini-3.5-flash:
    providers: [vertex-bundle-d]
    max_rpm: 1000
    max_tpm: 2000000
    max_concurrency: 20
    queue_capacity: 100
    note: "project x region x base model; compat and native share it"

  azure-example/gpt-5.6-sol:
    providers: [azure-openai-example]
    upstream_model: gpt-5.6-sol
    max_rpm: 15000
    max_tpm: 15000000
`

func TestQuotaDefsFileFeedsTheSharedGate(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	path := writeQuotaConfig(t, quotaDefsMain, quotaDefsShared)
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Quotas) != 1 {
		t.Fatalf("both rows name one key, so one group is expected: %+v", idx.Quotas)
	}
	g := idx.Quotas[0]
	if !g.Defined || g.MaxRPM != 1000 || g.MaxTPM != 2_000_000 {
		t.Fatalf("limits should come from the shared file: %+v", g)
	}
	if g.MaxConcurrency != 20 || g.QueueCapacity != 100 {
		t.Fatalf("local defaults should come from the shared file: %+v", g)
	}
	if g.Note == "" {
		t.Fatal("the note should survive to the snapshot; it is what review reads")
	}
	// The unrouted Azure provider must not have demanded a credential.
	if _, ok := idx.Providers["azure-openai-example"]; ok {
		t.Fatal("an unrouted provider should stay out of the index")
	}
}

func TestQuotaOverridesWinOverSharedDefaults(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	main := quotaDefsMain + `
quota_overrides:
  vertex-d/us-central1/gemini-3.5-flash:
    max_concurrency: 8
    queue_capacity: 0
`
	_, idx, err := Load(writeQuotaConfig(t, main, quotaDefsShared))
	if err != nil {
		t.Fatal(err)
	}
	g := idx.QuotaByKey["vertex-d/us-central1/gemini-3.5-flash"]
	if g.MaxConcurrency != 8 {
		t.Fatalf("instance override should win, got %d", g.MaxConcurrency)
	}
	if g.QueueCapacity != 0 {
		t.Fatalf("an explicit 0 means unlimited and must not fall back to the default, got %d", g.QueueCapacity)
	}
	if g.MaxRPM != 1000 {
		t.Fatalf("an override must not touch the upstream limits, got %d", g.MaxRPM)
	}
}

func TestQuotaOverrideForUnknownKeyRejected(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	main := quotaDefsMain + `
quota_overrides:
  vertex-d/us-central1/gemini-3.5-flsah:
    max_concurrency: 8
`
	if _, _, err := Load(writeQuotaConfig(t, main, quotaDefsShared)); err == nil || !strings.Contains(err.Error(), "quota_overrides") {
		t.Fatalf("a typo in an override key must not fail silently, got %v", err)
	}
}

func TestQuotaDefsRejectRowThatAlsoSetsLimits(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	main := strings.Replace(quotaDefsMain,
		"          quota: vertex-d/us-central1/gemini-3.5-flash\n        - provider: vertex-bundle-d",
		"          quota: vertex-d/us-central1/gemini-3.5-flash\n          max_rpm: 500\n        - provider: vertex-bundle-d", 1)
	if _, _, err := Load(writeQuotaConfig(t, main, quotaDefsShared)); err == nil || !strings.Contains(err.Error(), "max_rpm") {
		t.Fatalf("expected a conflict between the entry and the definition, got %v", err)
	}
}

func TestQuotaDefsRejectRowFromAnotherProvider(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	t.Setenv("K_AZURE_EXAMPLE", "x")
	main := `
quota_defs_file: quotas.yaml
models:
  gpt-5.6-sol:
    capabilities: [chat]
    client_apis: [openai_chat]
    routing:
      accounts:
        - provider: azure-openai-example
          quota: vertex-d/us-central1/gemini-3.5-flash
`
	if _, _, err := Load(writeQuotaConfig(t, main, quotaDefsShared)); err == nil || !strings.Contains(err.Error(), "must belong to it") {
		t.Fatalf("a row from an unrelated account must not draw on this boundary, got %v", err)
	}
}

func TestQuotaDefsRejectDuplicateBoundary(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	defs := quotaDefsShared + `
  azure-example/gpt-5.6-sol-copy:
    providers: [azure-openai-example]
    upstream_model: gpt-5.6-sol
    max_rpm: 15000
`
	if _, _, err := Load(writeQuotaConfig(t, quotaDefsMain, defs)); err == nil || !strings.Contains(err.Error(), "same boundary") {
		t.Fatalf("one allowance handed out under two keys must be caught, got %v", err)
	}
}

func TestQuotaDefsRejectDuplicateDefinition(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	main := quotaDefsMain + `
quotas:
  vertex-d/us-central1/gemini-3.5-flash:
    max_rpm: 5
`
	if _, _, err := Load(writeQuotaConfig(t, main, quotaDefsShared)); err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Fatalf("a shadowed key would make the limit depend on load order, got %v", err)
	}
}

func TestQuotaDefsFileRejectsAbsolutePathAndUnknownKeys(t *testing.T) {
	t.Setenv("K_VERTEX_D", "x")
	if _, _, err := Load(writeQuotaConfig(t, "quota_defs_file: /etc/quotas.yaml\n", quotaDefsShared)); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("expected an absolute-path rejection, got %v", err)
	}
	if _, _, err := Load(writeQuotaConfig(t, quotaDefsMain, "quotaDefs:\n  quotas: {}\n")); err == nil || !strings.Contains(err.Error(), "yaml") {
		t.Fatalf("a values-wrapped file should be reported, not silently ignored, got %v", err)
	}
}

func TestQuotaDefsUndefinedKeyStaysAGroupingLabel(t *testing.T) {
	t.Setenv("K_V", "x")
	c := &Config{
		Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_V"}},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing: Routing{Accounts: []AccountEntry{
					{Provider: "vertex-d", Kind: "vertexai", Quota: "vertex-d/gemini", MaxTPM: 2_000_000, TPMWindow: time.Minute},
					{Provider: "vertex-d", Kind: "vertexai-native", Quota: "vertex-d/gemini", MaxTPM: 2_000_000, TPMWindow: time.Minute},
				}},
			},
		},
	}
	idx, err := c.Index()
	if err != nil {
		t.Fatalf("an undefined key groups rows without a definition: %v", err)
	}
	g := idx.QuotaByKey["vertex-d/gemini"]
	if g.Defined {
		t.Fatalf("no definition backs this key: %+v", g)
	}
	if g.MaxTPM != 2_000_000 {
		t.Fatalf("the limit should still come from the entries, got %d", g.MaxTPM)
	}
}
