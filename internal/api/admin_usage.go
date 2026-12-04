package api

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) requireAdminUsage(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(s.cfg.Router.AdminAPIKeyEnv) != "" && !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (s *Server) usageDisabled(w http.ResponseWriter) {
	s.jsonError(w, http.StatusServiceUnavailable, "usage tracking disabled")
}

func (s *Server) usageQueryError(w http.ResponseWriter, err error) {
	if errors.Is(err, usage.ErrUsageDisabled) {
		s.usageDisabled(w)
		return
	}
	s.jsonError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) parseUsageFilters(r *http.Request) (usage.QueryFilters, error) {
	now := time.Now().UTC()
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	from, to, err := usage.ParseTimeRange(fromStr, toStr, now)
	if err != nil {
		return usage.QueryFilters{}, err
	}
	modality, err := usage.ParseModalityFilter(r.URL.Query().Get("modality"))
	if err != nil {
		return usage.QueryFilters{}, err
	}
	ep, err := usage.ParseEndpointFilter(r.URL.Query().Get("endpoint"), modality)
	if err != nil {
		return usage.QueryFilters{}, err
	}
	return usage.QueryFilters{
		From:         from,
		To:           to,
		Modality:     modality,
		Endpoint:     ep,
		ProviderID:   strings.TrimSpace(r.URL.Query().Get("provider_id")),
		LogicalModel: strings.TrimSpace(r.URL.Query().Get("logical_model")),
		AccountID:    strings.TrimSpace(r.URL.Query().Get("account_id")),
	}, nil
}

func (s *Server) parseUsageScope(r *http.Request) (usage.QueryFilters, error) {
	all := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("all")), "true")
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		return usage.QueryFilters{}, err
	}
	if all {
		filters.Unbounded = true
	}
	return filters, nil
}

func usageScopeSpecified(r *http.Request) bool {
	q := r.URL.Query()
	if strings.EqualFold(strings.TrimSpace(q.Get("all")), "true") {
		return true
	}
	for _, k := range []string{"from", "to", "provider_id", "endpoint", "logical_model", "modality", "account_id"} {
		if strings.TrimSpace(q.Get(k)) != "" {
			return true
		}
	}
	return false
}

func (s *Server) handleUsageMeta(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.usage == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false})
		return
	}
	meta, err := s.usage.QueryMeta(r.Context())
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := map[string]any{"enabled": meta.Enabled, "row_count": meta.RowCount}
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

func (s *Server) handleUsageSummary(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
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
			"unit_kind":          result.Totals.UnitKind,
			"units":              result.Totals.Units,
			"unit_secondary":     result.Totals.UnitSecondary,
		},
		"latency_ms": result.Latency,
		"breakdown":  result.Breakdown,
	})
}

func (s *Server) handleUsageCostEstimate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	result, err := s.usage.QueryCostEstimate(r.Context(), filters)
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
		"total":          result.Total,
		"input":          result.Input,
		"input_uncached": result.InputUncached,
		"input_cached":   result.InputCached,
		"output":         result.Output,
		"image_input":    result.ImageInput,
		"image_output":   result.ImageOutput,
		"rows":           result.Rows,
		"priced_rows":    result.PricedRows,
	})
}

func (s *Server) handleUsageCostTimeseries(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	bucket, err := usage.ParseBucket(r.URL.Query().Get("bucket"), filters.From, filters.To)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	points, err := s.usage.QueryCostTimeseries(r.Context(), filters, bucket)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	serialized := make([]map[string]any, 0, len(points))
	for _, p := range points {
		serialized = append(serialized, map[string]any{
			"t":              p.T.UTC().Format(time.RFC3339),
			"input_uncached": p.InputUncached,
			"input_cached":   p.InputCached,
			"input":          p.Input,
			"output":         p.Output,
			"image_input":    p.ImageInput,
			"image_output":   p.ImageOutput,
			"total":          p.Total,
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

func (s *Server) handleUsageCostBreakdown(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	filters, err := s.parseUsageFilters(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	groupBy, err := usage.ParseGroupBy(r.URL.Query().Get("group_by"))
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	rows, err := s.usage.QueryCostBreakdown(r.Context(), filters, groupBy)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"range": map[string]string{
			"from": filters.From.Format(time.RFC3339),
			"to":   filters.To.Format(time.RFC3339),
		},
		"group_by":  string(groupBy),
		"breakdown": rows,
	})
}

func (s *Server) handleUsageTimeseries(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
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
			"units":             p.Units,
			"unit_secondary":    p.UnitSecondary,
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

func (s *Server) handleUsageRecords(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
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
	limit := 50
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			s.usageQueryError(w, errors.New("invalid limit"))
			return
		}
		limit = n
	}
	offset := 0
	if v := strings.TrimSpace(r.URL.Query().Get("offset")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.usageQueryError(w, errors.New("invalid offset"))
			return
		}
		offset = n
	}
	page, err := s.usage.QueryRecords(r.Context(), filters, limit, offset)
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

func (s *Server) handleUsageDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAdminUsage(w, r) {
		return
	}
	if !usageScopeSpecified(r) {
		s.jsonError(w, http.StatusBadRequest, "specify time range or filters, or all=true")
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	filters, err := s.parseUsageScope(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	deleted, err := s.usage.DeleteRecords(r.Context(), filters)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"deleted": deleted})
}

func (s *Server) handleUsageExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.usage == nil {
		s.usageDisabled(w)
		return
	}
	filters, err := s.parseUsageScope(r)
	if err != nil {
		s.usageQueryError(w, err)
		return
	}
	filename := fmt.Sprintf("usage-export-%s.csv", time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))

	cw := csv.NewWriter(w)
	if err := cw.Write(usageExportCSVHeader()); err != nil {
		s.log.Warn("usage export header", "error", err)
		return
	}
	err = s.usage.StreamRecords(r.Context(), filters, func(rec usage.RecordRow) error {
		row, err := usageRecordCSVRow(rec)
		if err != nil {
			return err
		}
		return cw.Write(row)
	})
	cw.Flush()
	if err != nil {
		if errors.Is(err, usage.ErrUsageDisabled) {
			s.usageDisabled(w)
			return
		}
		s.log.Warn("usage export stream", "error", err)
	}
	if err := cw.Error(); err != nil {
		s.log.Warn("usage export flush", "error", err)
	}
}

var usageExportCSVHeaders = []string{
	"id", "request_id", "created_at", "endpoint", "modality",
	"provider_id", "provider_kind", "logical_model", "upstream_model",
	"account_id", "api_key_id",
	"stream", "status_code", "success",
	"queue_wait_ms", "upstream_headers_ms", "ttfb_ms", "decode_ms", "total_ms",
	"input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "total_tokens",
	"unit_kind", "units", "unit_secondary",
	"usage_json",
}

func usageExportCSVHeader() []string {
	return usageExportCSVHeaders
}

func usageRecordCSVRow(rec usage.RecordRow) ([]string, error) {
	usageJSON := ""
	if len(rec.UsageJSON) > 0 {
		usageJSON = string(rec.UsageJSON)
	}
	return []string{
		strconv.FormatInt(rec.ID, 10),
		rec.RequestID,
		rec.CreatedAt.UTC().Format(time.RFC3339),
		rec.Endpoint,
		rec.Modality,
		ptrStr(rec.ProviderID),
		ptrStr(rec.ProviderKind),
		ptrStr(rec.LogicalModel),
		ptrStr(rec.UpstreamModel),
		ptrStr(rec.AccountID),
		ptrInt64(rec.APIKeyID),
		strconv.FormatBool(rec.Stream),
		strconv.Itoa(rec.StatusCode),
		strconv.FormatBool(rec.Success),
		strconv.FormatInt(rec.QueueWaitMs, 10),
		strconv.FormatInt(rec.UpstreamHeadersMs, 10),
		strconv.FormatInt(rec.TTFBMs, 10),
		strconv.FormatInt(rec.DecodeMs, 10),
		strconv.FormatInt(rec.TotalMs, 10),
		ptrInt(rec.InputTokens),
		ptrInt(rec.OutputTokens),
		ptrInt(rec.CacheReadTokens),
		ptrInt(rec.CacheWriteTokens),
		ptrInt(rec.ReasoningTokens),
		ptrInt(rec.TotalTokens),
		ptrStr(rec.UnitKind),
		ptrInt64(rec.Units),
		ptrInt64(rec.UnitSecondary),
		usageJSON,
	}, nil
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ptrInt(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func ptrInt64(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}
