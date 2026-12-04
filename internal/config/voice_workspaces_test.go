package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCfg(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const minimalServer = `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
`

func TestProviderWorkspaces_resolveAndDefaults(t *testing.T) {
	t.Setenv("IW_CLONE_KEY", "cred-abc")
	path := writeCfg(t, minimalServer+`
provider_workspaces:
  - id: iw_clone_a
    vendor: inworld
    role: clone_target
    api_key_env: IW_CLONE_KEY
    workspace_id: ws-123
`)
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	w, ok := idx.ProviderWorkspaces["iw_clone_a"]
	if !ok {
		t.Fatal("workspace not resolved")
	}
	if w.APIKey != "cred-abc" {
		t.Errorf("APIKey = %q, want cred-abc", w.APIKey)
	}
	if w.AuthHeader != "basic" {
		t.Errorf("AuthHeader = %q, want basic (inworld default)", w.AuthHeader)
	}
	if w.BaseURL != "https://api.inworld.ai" {
		t.Errorf("BaseURL = %q, want inworld default", w.BaseURL)
	}
	if got := w.ResolvedWorkspaceID(); got != "ws-123" {
		t.Errorf("ResolvedWorkspaceID = %q, want ws-123", got)
	}
	if p := w.AsProvider(); p.Kind != "inworld" || p.APIKey != "cred-abc" {
		t.Errorf("AsProvider = %+v, want kind=inworld key=cred-abc", p)
	}
}

func TestCloneTargetForVendor_prefersCloneTarget(t *testing.T) {
	t.Setenv("IW_SHARED", "s")
	t.Setenv("IW_CLONE", "c")
	path := writeCfg(t, minimalServer+`
provider_workspaces:
  - id: iw_shared
    vendor: inworld
    role: shared_pool
    api_key_env: IW_SHARED
  - id: iw_clone
    vendor: inworld
    role: clone_target
    api_key_env: IW_CLONE
`)
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	w, ok := CloneTargetForVendor(idx, "inworld")
	if !ok {
		t.Fatal("no clone target found")
	}
	if w.ID != "iw_clone" {
		t.Errorf("clone target = %q, want iw_clone (clone_target preferred over shared_pool)", w.ID)
	}
	if _, ok := CloneTargetForVendor(idx, "fish"); ok {
		t.Error("expected no fish clone target")
	}
}

func TestProviderWorkspaces_rejectsUnknownVendor(t *testing.T) {
	t.Setenv("K", "v")
	path := writeCfg(t, minimalServer+`
provider_workspaces:
  - id: bad
    vendor: nope
    api_key_env: K
`)
	if _, _, err := Load(path); err == nil {
		t.Fatal("expected error for unknown vendor")
	}
}

func TestProviderWorkspaces_missingEnvIsSkipped(t *testing.T) {
	path := writeCfg(t, minimalServer+`
provider_workspaces:
  - id: iw
    vendor: inworld
    api_key_env: DEFINITELY_UNSET_ENV_XYZ
`)
	_, idx, err := Load(path)
	if err != nil {
		t.Fatalf("an unset clone-workspace key must not block startup: %v", err)
	}
	if _, ok := idx.ProviderWorkspaces["iw"]; ok {
		t.Fatal("expected the workspace without a credential to be omitted")
	}
	if len(idx.ProviderWorkspaceOrder) != 0 {
		t.Fatalf("order=%v: skipped workspaces must not appear in the lookup order", idx.ProviderWorkspaceOrder)
	}
}

func TestProviderWorkspaces_empty_ok(t *testing.T) {
	path := writeCfg(t, minimalServer)
	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.ProviderWorkspaces) != 0 {
		t.Errorf("expected no workspaces, got %d", len(idx.ProviderWorkspaces))
	}
}
