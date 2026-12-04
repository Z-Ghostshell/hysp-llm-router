package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) requireAccountAdmin(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !s.cfg.AccountKeys.Enabled || s.keyStore == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "account keys disabled")
		return "", false
	}
	acctID, ok := s.authenticateAccountAdmin(r)
	if !ok {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return acctID, true
}

func (s *Server) handleAccountKeys(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleAccountListKeys(w, r, acctID)
}

func (s *Server) handleAccountListKeys(w http.ResponseWriter, r *http.Request, acctID string) {
	keys, err := s.acctStore.ListServiceKeys(r.Context(), acctID)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}

func (s *Server) handleAccountCreateKey(w http.ResponseWriter, r *http.Request, acctID string) {
	var body struct {
		Label          string           `json:"label"`
		ModelAllowlist []string         `json:"model_allowlist"`
		Limits         *accounts.Limits `json:"limits"`
		ExpiresAt      string           `json:"expires_at"`
		Secure         bool             `json:"secure"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	expires, err := parseExpiresAt(body.ExpiresAt)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid expires_at")
		return
	}
	acct, err := s.acctStore.GetAccount(r.Context(), acctID)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "account not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err := accounts.ValidateKeyAllowlistAgainstAccount(acct.ModelAllowlist, body.ModelAllowlist); err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	key, plaintext, err := s.acctStore.CreateServiceKey(r.Context(), acctID, body.Label, body.ModelAllowlist, body.Limits, expires, body.Secure)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "account not found")
			return
		}
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.keyStore != nil {
		s.keyStore.Invalidate(key.KeyHash)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"key":         key,
		"service_key": plaintext,
	})
}

func (s *Server) handleAccountMe(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.acctStore == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "account store unavailable")
		return
	}
	acct, err := s.acctStore.GetAccount(r.Context(), acctID)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "account not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	status := "active"
	if acct.Disabled {
		status = "disabled"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":               acct.ID,
		"status":           status,
		"disabled":         acct.Disabled,
		"admin_key_prefix": acct.AdminKeyPrefix,
		"admin_key_suffix": acct.AdminKeySuffix,
		"model_allowlist":  acct.ModelAllowlist,
		"limits":           acct.Limits,
		"created_at":       acct.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleAccountUsage(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	filters.AccountID = acctID
	groupBy, err := usage.ParseGroupBy(r.URL.Query().Get("group_by"))
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	result, err := s.usage.QuerySummary(r.Context(), filters, groupBy)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"range": map[string]string{
			"from": result.From.Format(time.RFC3339),
			"to":   result.To.Format(time.RFC3339),
		},
		"group_by": string(result.GroupBy),
		"totals": map[string]any{
			"requests":           result.Totals.Requests,
			"success_count":      result.Totals.SuccessCount,
			"success_rate":       result.Totals.SuccessRate(),
			"input_tokens":       result.Totals.InputTokens,
			"output_tokens":      result.Totals.OutputTokens,
			"cache_read_tokens":  result.Totals.CacheReadTokens,
			"cache_write_tokens": result.Totals.CacheWriteTokens,
			"reasoning_tokens":   result.Totals.ReasoningTokens,
			"tokens_parse_miss":  result.Totals.TokensParseMiss,
		},
		"latency_ms": result.Latency,
		"breakdown":  result.Breakdown,
	})
}

func (s *Server) handleAccountUsageTimeseries(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	filters.AccountID = acctID
	bucket, err := usage.ParseBucket(r.URL.Query().Get("bucket"), filters.From, filters.To)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	points, err := s.usage.QueryTimeseries(r.Context(), filters, bucket)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	serialized := make([]map[string]any, 0, len(points))
	for _, p := range points {
		serialized = append(serialized, map[string]any{
			"t":                 p.T.UTC().Format(time.RFC3339),
			"requests":          p.Requests,
			"input_tokens":      p.InputTokens,
			"output_tokens":     p.OutputTokens,
			"cache_read_tokens": p.CacheReadTokens,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"bucket": bucket,
		"range": map[string]string{
			"from": filters.From.Format(time.RFC3339),
			"to":   filters.To.Format(time.RFC3339),
		},
		"points": serialized,
	})
}

func (s *Server) handleAccountCreateKeyRoute(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	s.handleAccountCreateKey(w, r, acctID)
}

func (s *Server) handleAccountDeleteKeyRoute(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	idStr := r.PathValue("id")
	keyID, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || keyID <= 0 {
		s.jsonError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	if err := s.acctStore.RevokeServiceKey(r.Context(), acctID, keyID); err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAccountPatchKeyRoute(w http.ResponseWriter, r *http.Request) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return
	}
	idStr := r.PathValue("id")
	keyID, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || keyID <= 0 {
		s.jsonError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	s.handleAccountPatchKey(w, r, acctID, keyID)
}

func (s *Server) handleAccountPatchKey(w http.ResponseWriter, r *http.Request, acctID string, keyID int64) {
	var body struct {
		Label          *string   `json:"label"`
		ModelAllowlist *[]string `json:"model_allowlist"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Label == nil && body.ModelAllowlist == nil {
		s.jsonError(w, http.StatusBadRequest, "no fields to update")
		return
	}
	acct, err := s.acctStore.GetAccount(r.Context(), acctID)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "account not found")
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if body.ModelAllowlist != nil {
		if err := accounts.ValidateKeyAllowlistAgainstAccount(acct.ModelAllowlist, *body.ModelAllowlist); err != nil {
			s.jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	key, keyHash, err := s.acctStore.UpdateServiceKey(r.Context(), acctID, keyID, body.Label, body.ModelAllowlist)
	if err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			s.jsonError(w, http.StatusNotFound, "not found")
			return
		}
		if body.Label != nil || body.ModelAllowlist != nil {
			msg := err.Error()
			if msg == "no fields to update" || msg == "label is required" {
				s.jsonError(w, http.StatusBadRequest, msg)
				return
			}
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if s.keyStore != nil && keyHash != "" {
		s.keyStore.Invalidate(keyHash)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"key": key})
}

func (s *Server) handleAccountConsumePortalBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	token := strings.TrimSpace(body.Token)
	kind, ok := accounts.ValidateKeyFormat(token)
	if !ok || kind != accounts.KeyKindPortalBootstrap {
		s.jsonError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	if !s.cfg.AccountKeys.Enabled || s.acctStore == nil || s.bootstrapKV == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "account keys disabled")
		return
	}
	accountID, found, err := s.bootstrapKV.ConsumeOnce(r.Context(), accounts.HashKey(token))
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !found {
		s.jsonError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	acct, err := s.acctStore.GetAccount(r.Context(), accountID)
	if err != nil || acct.Disabled || acct.AdminKeyPlaintext == nil || strings.TrimSpace(*acct.AdminKeyPlaintext) == "" {
		s.jsonError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"admin_key":  *acct.AdminKeyPlaintext,
		"account_id": acct.ID,
	})
}
