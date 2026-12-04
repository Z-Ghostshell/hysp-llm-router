package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
)

const portalBootstrapTTL = 120 * time.Second

func (s *Server) requireAccountKeys(w http.ResponseWriter) bool {
	if !s.cfg.AccountKeys.Enabled || s.acctStore == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "account keys disabled")
		return false
	}
	return true
}

func (s *Server) handleAdminCreateAccount(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	var body struct {
		ID             string           `json:"id"`
		ModelAllowlist []string         `json:"model_allowlist"`
		Limits         *accounts.Limits `json:"limits"`
		Secure         bool             `json:"secure"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	acct, adminKey, err := s.acctStore.CreateAccount(r.Context(), body.ID, body.ModelAllowlist, body.Limits, body.Secure)
	if err != nil {
		if errors.Is(err, accounts.ErrAccountExists) {
			s.jsonError(w, http.StatusConflict, "account already exists")
			return
		}
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.keyStore != nil {
		s.keyStore.Invalidate(acct.AdminKeyHash)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"account": map[string]any{
			"id":                  acct.ID,
			"admin_key_prefix":    acct.AdminKeyPrefix,
			"admin_key_suffix":    acct.AdminKeySuffix,
			"admin_key_plaintext": acct.AdminKeyPlaintext,
			"model_allowlist":     acct.ModelAllowlist,
			"limits":              acct.Limits,
			"disabled":            acct.Disabled,
			"created_at":          acct.CreatedAt,
		},
		"admin_key": adminKey,
	})
}

func (s *Server) handleAdminListAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	list, err := s.acctStore.ListAccounts(r.Context())
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"accounts": list})
}

func (s *Server) handleAdminListKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	keys, err := s.acctStore.ListAllServiceKeys(r.Context())
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}

func (s *Server) handleAdminPatchAccount(w http.ResponseWriter, r *http.Request, id string) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	var body struct {
		ModelAllowlist *[]string        `json:"model_allowlist"`
		Limits         *accounts.Limits `json:"limits"`
		Disabled       *bool            `json:"disabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	acct, err := s.acctStore.UpdateAccount(r.Context(), id, body.ModelAllowlist, body.Limits, body.Disabled)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"account": acct})
}

func (s *Server) handleAdminRotateAdminKey(w http.ResponseWriter, r *http.Request, id string) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	var body struct {
		Secure bool `json:"secure"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.jsonError(w, http.StatusBadRequest, "invalid json")
			return
		}
	} else {
		// Backward compat: no body keeps prior behavior (store plaintext when account already does).
		acct, err := s.acctStore.GetAccount(r.Context(), id)
		if err != nil {
			if errors.Is(err, accounts.ErrNotFound) {
				s.jsonError(w, http.StatusNotFound, "not found")
				return
			}
			s.jsonError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		body.Secure = acct.AdminKeyPlaintext == nil
	}
	plaintext, hash, err := s.acctStore.RotateAdminKey(r.Context(), id, body.Secure)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if s.keyStore != nil {
		s.keyStore.Invalidate(hash)
	}
	acct, err := s.acctStore.GetAccount(r.Context(), id)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"admin_key": plaintext,
		"account":   acct,
	})
}

func (s *Server) handleAdminPatchAccountRoute(w http.ResponseWriter, r *http.Request) {
	s.handleAdminPatchAccount(w, r, r.PathValue("id"))
}

func (s *Server) handleAdminRotateAdminKeyRoute(w http.ResponseWriter, r *http.Request) {
	s.handleAdminRotateAdminKey(w, r, r.PathValue("id"))
}

func (s *Server) handleAdminDeleteAccount(w http.ResponseWriter, r *http.Request, id string) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hash, err := s.acctStore.DeleteAccount(r.Context(), id)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if s.keyStore != nil && hash != "" {
		s.keyStore.Invalidate(hash)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminDeleteAccountRoute(w http.ResponseWriter, r *http.Request) {
	s.handleAdminDeleteAccount(w, r, r.PathValue("id"))
}

func (s *Server) handleAdminMintPortalBootstrapRoute(w http.ResponseWriter, r *http.Request) {
	s.handleAdminMintPortalBootstrap(w, r, r.PathValue("id"))
}

func (s *Server) handleAdminMintPortalBootstrap(w http.ResponseWriter, r *http.Request, id string) {
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.requireAccountKeys(w) {
		return
	}
	if s.bootstrapKV == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "bootstrap tokens unavailable")
		return
	}
	acct, err := s.acctStore.GetAccount(r.Context(), id)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if acct.Disabled {
		s.jsonError(w, http.StatusConflict, "account disabled")
		return
	}
	if acct.AdminKeyPlaintext == nil || strings.TrimSpace(*acct.AdminKeyPlaintext) == "" {
		s.jsonError(w, http.StatusConflict, "account has no stored admin key (secure account)")
		return
	}
	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindPortalBootstrap)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	expiresAt := time.Now().UTC().Add(portalBootstrapTTL)
	if err := s.bootstrapKV.Set(r.Context(), accounts.HashKey(plain), id, portalBootstrapTTL); err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	s.log.Info("portal bootstrap minted", slog.String("account_id", id))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":      plain,
		"expires_at": expiresAt.Format(time.RFC3339),
	})
}
