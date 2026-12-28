package config

import "testing"

func TestQuickstart(t *testing.T) {
	t.Setenv("UPSTREAM_API_KEY", "test-only")
	cfg, idx, err := Load("../../config.quickstart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Models["chat"]; !ok || cfg.Router.APIKeyEnv != "HYSP_LLM_ROUTER_API_KEY" || cfg.Router.AdminAPIKeyEnv != "HYSP_LLM_ROUTER_ADMIN_KEY" {
		t.Fatal("quickstart must expose chat and require distinct client and operator credentials")
	}
}
