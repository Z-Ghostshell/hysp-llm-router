package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestAuthenticateBusiness_LegacySharedKey(t *testing.T) {
	const legacy = "legacy-shared-secret"
	t.Setenv("HYSP_LEGACY_KEY", legacy)

	cfg := &config.Config{
		Router:      config.RouterAuth{APIKeyEnv: "HYSP_LEGACY_KEY"},
		AccountKeys: config.AccountKeysConfig{Enabled: false},
	}
	idx := &config.Index{Models: map[string]config.Model{}}
	eng := router.NewEngine(cfg, idx, NewDefaultClient())
	srv := NewServer(cfg, idx, eng, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+legacy)
	if !srv.authorize(req) {
		t.Fatal("expected legacy authorize")
	}
	id := accounts.IdentityFrom(req.Context())
	if id == nil || !id.Legacy || id.AccountID != accounts.LegacyAccountID {
		t.Fatalf("identity: %+v", id)
	}
}

func TestValidateKeyFormat_AdminNotBusiness(t *testing.T) {
	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindAdmin)
	if err != nil {
		t.Fatal(err)
	}
	kind, ok := accounts.ValidateKeyFormat(plain)
	if !ok || kind != accounts.KeyKindAdmin {
		t.Fatalf("kind=%v ok=%v", kind, ok)
	}
}

func TestAuthenticateBusiness_RejectsPortalBootstrapKey(t *testing.T) {
	cfg := &config.Config{
		Router:      config.RouterAuth{APIKeyEnv: ""},
		AccountKeys: config.AccountKeysConfig{Enabled: true},
	}
	idx := &config.Index{Models: map[string]config.Model{}}
	eng := router.NewEngine(cfg, idx, NewDefaultClient())
	keyStore := accounts.NewKeyStore(nil)
	srv := NewServer(cfg, idx, eng, nil, nil, nil, nil, keyStore, nil, nil, nil, nil)

	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindPortalBootstrap)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Header.Set("Authorization", "Bearer "+plain)
	if id, ok := srv.authenticateBusiness(req); ok || id != nil {
		t.Fatalf("expected reject pb- key, got id=%+v ok=%v", id, ok)
	}
}
