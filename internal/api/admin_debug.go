package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) debugDisabled(w http.ResponseWriter) {
	s.jsonError(w, http.StatusServiceUnavailable, "debug capture disabled")
}

func (s *Server) debugQueryError(w http.ResponseWriter, err error) {
	if errors.Is(err, usage.ErrDebugDisabled) {
		s.debugDisabled(w)
		return
	}
	s.jsonError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) parseDebugFilters(r *http.Request) (usage.DebugQueryFilters, error) {
	now := time.Now().UTC()
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	from, to, err := usage.ParseTimeRange(fromStr, toStr, now)
	if err != nil {
		return usage.DebugQueryFilters{}, err
	}
	ep, err := usage.ParseDebugEndpointFilter(r.URL.Query().Get("endpoint"))
	if err != nil {
		return usage.DebugQueryFilters{}, err
	}
	return usage.DebugQueryFilters{
		From:         from,
		To:           to,
		Endpoint:     ep,
		ProviderID:   strings.TrimSpace(r.URL.Query().Get("provider_id")),
		LogicalModel: strings.TrimSpace(r.URL.Query().Get("logical_model")),
		AccountID:    strings.TrimSpace(r.URL.Query().Get("account_id")),
		RequestID:    strings.TrimSpace(r.URL.Query().Get("request_id")),
	}, nil
}

func (s *Server) handleDebugMeta(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.debug == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false})
		return
	}
	meta, err := s.debug.QueryMeta(r.Context())
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := map[string]any{"enabled": meta.Enabled, "row_count": meta.RowCount}
	if s.cfg.UsageTracking.DebugCapture.Retention > 0 {
		out["retention"] = s.cfg.UsageTracking.DebugCapture.Retention.String()
	}
	if meta.Earliest != nil {
		out["earliest"] = meta.Earliest.UTC().Format(time.RFC3339)
	}
	if meta.Latest != nil {
		out["latest"] = meta.Latest.UTC().Format(time.RFC3339)
	}
	if len(meta.Providers) > 0 {
		out["providers"] = meta.Providers
	} else {
		out["providers"] = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) handleDebugRecords(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.debug == nil {
		s.debugDisabled(w)
		return
	}
	filters, err := s.parseDebugFilters(r)
	if err != nil {
		s.debugQueryError(w, err)
		return
	}
	limit := 50
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			s.debugQueryError(w, errors.New("invalid limit"))
			return
		}
		limit = n
	}
	offset := 0
	if v := strings.TrimSpace(r.URL.Query().Get("offset")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.debugQueryError(w, errors.New("invalid offset"))
			return
		}
		offset = n
	}
	page, err := s.debug.QueryRecords(r.Context(), filters, limit, offset)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"range": map[string]string{
			"from": page.From.Format(time.RFC3339),
			"to":   page.To.Format(time.RFC3339),
		},
		"total":   page.Total,
		"limit":   page.Limit,
		"offset":  page.Offset,
		"records": page.Records,
	})
}

func (s *Server) handleDebugRecordByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.debug == nil {
		s.debugDisabled(w)
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/v1/admin/debug/records/")
	idStr = strings.TrimSpace(strings.TrimSuffix(idStr, "/"))
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		s.jsonError(w, http.StatusBadRequest, "invalid record id")
		return
	}
	rec, err := s.debug.QueryRecordByID(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			s.jsonError(w, http.StatusNotFound, err.Error())
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rec)
}
