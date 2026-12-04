package api

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
)

func (s *Server) extractInboundKey(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if k := strings.TrimSpace(auth[7:]); k != "" {
			return k
		}
	}
	if k := r.Header.Get("x-api-key"); k != "" {
		return k
	}
	if k := strings.TrimSpace(r.URL.Query().Get("api_key")); k != "" {
		return k
	}
	return ""
}

// authenticateBusiness resolves the caller for business endpoints.
func (s *Server) authenticateBusiness(r *http.Request) (*accounts.Identity, bool) {
	if !s.cfg.AccountKeys.Enabled || s.keyStore == nil {
		return s.legacyOrOpenIdentity(r)
	}
	raw := s.extractInboundKey(r)
	if raw == "" {
		return nil, false
	}
	if kind, ok := accounts.ValidateKeyFormat(raw); ok {
		switch kind {
		case accounts.KeyKindService:
			hash := accounts.HashKey(raw)
			info, err := s.keyStore.LookupService(r.Context(), hash)
			if err != nil || info == nil || info.Disabled {
				return nil, false
			}
			id := &accounts.Identity{
				AccountID:        info.AccountID,
				KeyID:            info.KeyID,
				AccountAllowlist: info.AccountAllowlist,
				KeyAllowlist:     info.KeyAllowlist,
				Limits:           info.Limits,
			}
			if s.lastUsed != nil {
				s.lastUsed.Touch(r.Context(), info.KeyID)
			}
			return id, true
		case accounts.KeyKindAdmin, accounts.KeyKindPortalBootstrap:
			return nil, false
		}
	}
	if s.authorizeKey(r, s.cfg.Router.AdminAPIKeyEnv, false) {
		return nil, false
	}
	return s.legacyOrOpenIdentityWithKey(r, raw)
}

func (s *Server) legacyOrOpenIdentity(r *http.Request) (*accounts.Identity, bool) {
	return s.legacyOrOpenIdentityWithKey(r, s.extractInboundKey(r))
}

func (s *Server) legacyOrOpenIdentityWithKey(r *http.Request, raw string) (*accounts.Identity, bool) {
	env := strings.TrimSpace(s.cfg.Router.APIKeyEnv)
	if env == "" {
		return accounts.LegacyIdentity(), true
	}
	key := strings.TrimSpace(os.Getenv(env))
	if key == "" {
		return nil, false
	}
	if raw == "" {
		return nil, false
	}
	if raw != key {
		return nil, false
	}
	return accounts.LegacyIdentity(), true
}

// authenticateAccountAdmin resolves ak- key for /v1/account/* endpoints.
func (s *Server) authenticateAccountAdmin(r *http.Request) (accountID string, ok bool) {
	if !s.cfg.AccountKeys.Enabled || s.keyStore == nil {
		return "", false
	}
	raw := s.extractInboundKey(r)
	if raw == "" {
		return "", false
	}
	kind, valid := accounts.ValidateKeyFormat(raw)
	if !valid || kind != accounts.KeyKindAdmin {
		return "", false
	}
	info, err := s.keyStore.LookupAdmin(r.Context(), accounts.HashKey(raw))
	if err != nil || info == nil || info.Disabled {
		return "", false
	}
	return info.AccountID, true
}

func (s *Server) withIdentity(r *http.Request, id *accounts.Identity) *http.Request {
	if id == nil {
		return r
	}
	return r.WithContext(accounts.WithIdentity(r.Context(), id))
}

func (s *Server) checkModelAllowed(w http.ResponseWriter, r *http.Request, model string) bool {
	id := accounts.IdentityFrom(r.Context())
	if id == nil {
		return true
	}
	if accounts.ModelAllowedAll(model, id.AccountAllowlist, id.KeyAllowlist) {
		return true
	}
	s.jsonError(w, http.StatusNotFound, accounts.ModelNotFoundError(model))
	return false
}

func (s *Server) acquireLimits(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	if s.limiter == nil {
		return func() {}, true
	}
	id := accounts.IdentityFrom(r.Context())
	if id == nil {
		return func() {}, true
	}
	release, err := s.limiter.Acquire(r.Context(), id.AccountID, id.KeyID, id.Limits)
	if err != nil {
		if err == accounts.ErrRateLimited {
			s.jsonError(w, http.StatusTooManyRequests, "rate_limit_exceeded")
			return nil, false
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return nil, false
	}
	return release, true
}

func usageIdentityFields(r *http.Request) (accountID string, keyID int64) {
	if id := accounts.IdentityFrom(r.Context()); id != nil {
		return id.AccountID, id.KeyID
	}
	return "", 0
}

// HeaderSubOwner names the trusted first-party header that asserts a sub-tenant
// (e.g. a caller workspace id) within the authenticated account. The router
// trusts the caller to set it honestly; it is only meaningful for first-party
// server-to-server integrations.
const HeaderSubOwner = "X-Sub-Owner"

// authorize wraps authenticateBusiness for backward compatibility in tests.
func (s *Server) authorize(r *http.Request) bool {
	id, ok := s.authenticateBusiness(r)
	if !ok {
		return false
	}
	if id != nil {
		if sub := strings.TrimSpace(r.Header.Get(HeaderSubOwner)); sub != "" {
			id.SubOwner = sub
		}
	}
	*r = *s.withIdentity(r, id)
	return true
}

func parseExpiresAt(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, err
	}
	utc := t.UTC()
	return &utc, nil
}
