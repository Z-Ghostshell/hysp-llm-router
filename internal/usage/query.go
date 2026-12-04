package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrUsageDisabled is returned when usage tracking is not enabled.
var ErrUsageDisabled = errors.New("usage tracking disabled")

const maxQueryRange = 90 * 24 * time.Hour

// GroupBy is a whitelisted breakdown dimension.
type GroupBy string

const (
	GroupByProviderID    GroupBy = "provider_id"
	GroupByProviderKind  GroupBy = "provider_kind"
	GroupByLogicalModel  GroupBy = "logical_model"
	GroupByUpstreamModel GroupBy = "upstream_model"
	GroupByEndpoint      GroupBy = "endpoint"
	GroupByAccountID     GroupBy = "account_id"
	GroupByAPIKeyID      GroupBy = "api_key_id"
)

// ParseGroupBy validates and normalizes a group_by query value.
func ParseGroupBy(s string) (GroupBy, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "provider_id":
		return GroupByProviderID, nil
	case "provider_kind":
		return GroupByProviderKind, nil
	case "logical_model":
		return GroupByLogicalModel, nil
	case "upstream_model":
		return GroupByUpstreamModel, nil
	case "endpoint":
		return GroupByEndpoint, nil
	case "account_id":
		return GroupByAccountID, nil
	case "api_key_id":
		return GroupByAPIKeyID, nil
	default:
		return "", fmt.Errorf("invalid group_by %q (want provider_id, provider_kind, logical_model, upstream_model, endpoint, account_id, or api_key_id)", s)
	}
}

func (g GroupBy) column() string {
	return string(g)
}

// QueryFilters scopes usage queries.
type QueryFilters struct {
	From         time.Time
	To           time.Time
	Modality     Modality
	Endpoint     string
	ProviderID   string
	LogicalModel string
	AccountID    string
	APIKeyID     int64
	Unbounded    bool // when true, skip created_at time bounds (export/delete all)
}

// MetaResult describes usage tracking availability and data bounds.
type MetaResult struct {
	Enabled   bool
	Earliest  *time.Time
	Latest    *time.Time
	RowCount  int64
	Providers []string
}

// Totals aggregates token and request counts.
type Totals struct {
	Requests         int64
	SuccessCount     int64
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	TokensParseMiss  int64
	UnitKind         UnitKind `json:"unit_kind,omitempty"`
	Units            int64    `json:"units"`
	UnitSecondary    int64    `json:"unit_secondary"`
}

// SuccessRate returns the fraction of successful requests, or 0 when empty.
func (t Totals) SuccessRate() float64 {
	if t.Requests == 0 {
		return 0
	}
	return float64(t.SuccessCount) / float64(t.Requests)
}

// LatencyStats holds percentile latency in milliseconds.
type LatencyStats struct {
	QueueWaitP50 *float64 `json:"queue_wait_p50"`
	QueueWaitP95 *float64 `json:"queue_wait_p95"`
	TTFBP50      *float64 `json:"ttfb_p50"`
	TTFBP95      *float64 `json:"ttfb_p95"`
	DecodeP50    *float64 `json:"decode_p50"`
	DecodeP95    *float64 `json:"decode_p95"`
	TotalP50     *float64 `json:"total_p50"`
	TotalP95     *float64 `json:"total_p95"`
}

// BreakdownRow is one group in a dimensional breakdown.
type BreakdownRow struct {
	Group           string  `json:"group"`
	Key             string  `json:"key"`
	Requests        int64   `json:"requests"`
	SuccessCount    int64   `json:"success_count"`
	SuccessRate     float64 `json:"success_rate"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	Units           int64   `json:"units"`
	ShareRequests   float64 `json:"share_requests"`
}

// SummaryResult is the response for usage summary queries.
type SummaryResult struct {
	From      time.Time
	To        time.Time
	Totals    Totals
	Latency   LatencyStats
	Breakdown []BreakdownRow
	GroupBy   GroupBy
}

// TimeseriesPoint is one time bucket in a usage trend.
type TimeseriesPoint struct {
	T               time.Time `json:"t"`
	Requests        int64     `json:"requests"`
	InputTokens     int64     `json:"input_tokens"`
	OutputTokens    int64     `json:"output_tokens"`
	CacheReadTokens int64     `json:"cache_read_tokens"`
	Units           int64     `json:"units"`
	UnitSecondary   int64     `json:"unit_secondary"`
}

// RecordRow is one usage record for the admin records table.
type RecordRow struct {
	ID                int64           `json:"id"`
	RequestID         string          `json:"request_id"`
	CreatedAt         time.Time       `json:"created_at"`
	Endpoint          string          `json:"endpoint"`
	Modality          string          `json:"modality"`
	ProviderID        *string         `json:"provider_id"`
	ProviderKind      *string         `json:"provider_kind"`
	LogicalModel      *string         `json:"logical_model"`
	UpstreamModel     *string         `json:"upstream_model"`
	AccountID         *string         `json:"account_id"`
	APIKeyID          *int64          `json:"api_key_id"`
	Stream            bool            `json:"stream"`
	StatusCode        int             `json:"status_code"`
	Success           bool            `json:"success"`
	QueueWaitMs       int64           `json:"queue_wait_ms"`
	UpstreamHeadersMs int64           `json:"upstream_headers_ms"`
	TTFBMs            int64           `json:"ttfb_ms"`
	DecodeMs          int64           `json:"decode_ms"`
	TotalMs           int64           `json:"total_ms"`
	InputTokens       *int            `json:"input_tokens"`
	OutputTokens      *int            `json:"output_tokens"`
	CacheReadTokens   *int            `json:"cache_read_tokens"`
	CacheWriteTokens  *int            `json:"cache_write_tokens"`
	ReasoningTokens   *int            `json:"reasoning_tokens"`
	TotalTokens       *int            `json:"total_tokens"`
	ImageInputTokens  *int            `json:"image_input_tokens"`
	ImageCachedTokens *int            `json:"image_cached_tokens"`
	ImageOutputTokens *int            `json:"image_output_tokens"`
	UnitKind          *string         `json:"unit_kind"`
	Units             *int64          `json:"units"`
	UnitSecondary     *int64          `json:"unit_secondary"`
	UsageJSON         json.RawMessage `json:"usage_json,omitempty"`
}

// RecordsPage is a paginated list of usage records.
type RecordsPage struct {
	From    time.Time
	To      time.Time
	Total   int64
	Limit   int
	Offset  int
	Records []RecordRow
}

// ParseTimeRange parses from/to query params. Empty from defaults to now-24h; empty to defaults to now.
func ParseTimeRange(fromStr, toStr string, now time.Time) (time.Time, time.Time, error) {
	now = now.UTC()
	to, err := parseTimeParam(toStr, now, now)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("to: %w", err)
	}
	fromDefault := now.Add(-24 * time.Hour)
	from, err := parseTimeParam(fromStr, fromDefault, now)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("from: %w", err)
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, fmt.Errorf("from must be before to")
	}
	if to.Sub(from) > maxQueryRange {
		return time.Time{}, time.Time{}, fmt.Errorf("range exceeds maximum of 90 days")
	}
	return from, to, nil
}

func parseTimeParam(s string, defaultTime, refNow time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultTime.UTC(), nil
	}
	if strings.HasPrefix(strings.ToLower(s), "now") {
		return parseRelativeTime(s, refNow)
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid time %q (want RFC3339 or now-24h)", s)
	}
	return t.UTC(), nil
}

func parseRelativeTime(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "now" {
		return now.UTC(), nil
	}
	if !strings.HasPrefix(s, "now-") {
		return time.Time{}, fmt.Errorf("invalid relative time %q", s)
	}
	rest := strings.TrimPrefix(s, "now-")
	dur, err := parseDuration(rest)
	if err != nil {
		return time.Time{}, err
	}
	return now.Add(-dur).UTC(), nil
}

func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	unit := s[len(s)-1]
	numStr := s[:len(s)-1]
	n, err := strconv.Atoi(numStr)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	switch unit {
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'm':
		return time.Duration(n) * time.Minute, nil
	default:
		return 0, fmt.Errorf("invalid duration unit in %q (want h, d, or m)", s)
	}
}

// ParseBucket selects a timeseries bucket (1h or 1d).
func ParseBucket(s string, from, to time.Time) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if to.Sub(from) <= 48*time.Hour {
			return "hour", nil
		}
		return "day", nil
	}
	switch strings.ToLower(s) {
	case "1h", "hour":
		return "hour", nil
	case "1d", "day":
		return "day", nil
	default:
		return "", fmt.Errorf("invalid bucket %q (want 1h or 1d)", s)
	}
}

// QueryMeta returns usage tracking status and data bounds.
func (r *Recorder) QueryMeta(ctx context.Context) (*MetaResult, error) {
	if r == nil || r.pool == nil {
		return &MetaResult{Enabled: false}, nil
	}
	var out MetaResult
	out.Enabled = true
	row := r.pool.QueryRow(ctx, `
SELECT COUNT(*), MIN(created_at), MAX(created_at)
FROM llm_usage_records`)
	var earliest, latest *time.Time
	if err := row.Scan(&out.RowCount, &earliest, &latest); err != nil {
		return nil, err
	}
	out.Earliest = earliest
	out.Latest = latest
	providers, err := r.DistinctProviders(ctx)
	if err != nil {
		return nil, err
	}
	out.Providers = providers
	return &out, nil
}

// QuerySummary returns aggregated totals, latency percentiles, and a dimensional breakdown.
func (r *Recorder) QuerySummary(ctx context.Context, f QueryFilters, groupBy GroupBy) (*SummaryResult, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	where, args := buildWhere(f)
	out := &SummaryResult{From: f.From, To: f.To, GroupBy: groupBy, Breakdown: []BreakdownRow{}}

	totalsSQL := `
SELECT
  COUNT(*)::bigint,
  COUNT(*) FILTER (WHERE success)::bigint,
  COALESCE(SUM(input_tokens), 0)::bigint,
  COALESCE(SUM(output_tokens), 0)::bigint,
  COALESCE(SUM(cache_read_tokens), 0)::bigint,
  COALESCE(SUM(cache_write_tokens), 0)::bigint,
  COALESCE(SUM(reasoning_tokens), 0)::bigint,
  COUNT(*) FILTER (WHERE success AND input_tokens IS NULL)::bigint,
  COALESCE(SUM(units), 0)::bigint,
  COALESCE(SUM(unit_secondary), 0)::bigint
FROM llm_usage_records` + where
	if err := r.pool.QueryRow(ctx, totalsSQL, args...).Scan(
		&out.Totals.Requests,
		&out.Totals.SuccessCount,
		&out.Totals.InputTokens,
		&out.Totals.OutputTokens,
		&out.Totals.CacheReadTokens,
		&out.Totals.CacheWriteTokens,
		&out.Totals.ReasoningTokens,
		&out.Totals.TokensParseMiss,
		&out.Totals.Units,
		&out.Totals.UnitSecondary,
	); err != nil {
		return nil, err
	}
	out.Totals.UnitKind = unitKindForModality(f.Modality)

	latencySQL := `
SELECT
  percentile_cont(0.5) WITHIN GROUP (ORDER BY queue_wait_ms) FILTER (WHERE queue_wait_ms > 0),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY queue_wait_ms) FILTER (WHERE queue_wait_ms > 0),
  percentile_cont(0.5) WITHIN GROUP (ORDER BY ttfb_ms) FILTER (WHERE ttfb_ms > 0),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY ttfb_ms) FILTER (WHERE ttfb_ms > 0),
  percentile_cont(0.5) WITHIN GROUP (ORDER BY decode_ms) FILTER (WHERE decode_ms > 0),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY decode_ms) FILTER (WHERE decode_ms > 0),
  percentile_cont(0.5) WITHIN GROUP (ORDER BY total_ms) FILTER (WHERE total_ms > 0),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY total_ms) FILTER (WHERE total_ms > 0)
FROM llm_usage_records` + where
	if err := r.pool.QueryRow(ctx, latencySQL, args...).Scan(
		&out.Latency.QueueWaitP50,
		&out.Latency.QueueWaitP95,
		&out.Latency.TTFBP50,
		&out.Latency.TTFBP95,
		&out.Latency.DecodeP50,
		&out.Latency.DecodeP95,
		&out.Latency.TotalP50,
		&out.Latency.TotalP95,
	); err != nil {
		return nil, err
	}

	col := groupBy.column()
	breakdownSQL := fmt.Sprintf(`
SELECT
  COALESCE(%s::text, '(unknown)') AS key,
  COUNT(*)::bigint,
  COUNT(*) FILTER (WHERE success)::bigint,
  COALESCE(SUM(input_tokens), 0)::bigint,
  COALESCE(SUM(output_tokens), 0)::bigint,
  COALESCE(SUM(cache_read_tokens), 0)::bigint,
  COALESCE(SUM(units), 0)::bigint
FROM llm_usage_records%s
GROUP BY 1
ORDER BY 2 DESC
LIMIT 50`, col, where)

	rows, err := r.pool.Query(ctx, breakdownSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var totalReqs float64
	if out.Totals.Requests > 0 {
		totalReqs = float64(out.Totals.Requests)
	}
	for rows.Next() {
		var row BreakdownRow
		row.Group = string(groupBy)
		if err := rows.Scan(&row.Key, &row.Requests, &row.SuccessCount, &row.InputTokens, &row.OutputTokens, &row.CacheReadTokens, &row.Units); err != nil {
			return nil, err
		}
		if row.Requests > 0 {
			row.SuccessRate = float64(row.SuccessCount) / float64(row.Requests)
		}
		if totalReqs > 0 {
			row.ShareRequests = float64(row.Requests) / totalReqs
		}
		out.Breakdown = append(out.Breakdown, row)
	}
	return out, rows.Err()
}

// QueryTimeseries returns token/request trends over time buckets.
func (r *Recorder) QueryTimeseries(ctx context.Context, f QueryFilters, bucket string) ([]TimeseriesPoint, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	where, args := buildWhere(f)
	sql := fmt.Sprintf(`
SELECT
  date_trunc('%s', created_at AT TIME ZONE 'UTC') AS bucket,
  COUNT(*)::bigint,
  COALESCE(SUM(input_tokens), 0)::bigint,
  COALESCE(SUM(output_tokens), 0)::bigint,
  COALESCE(SUM(cache_read_tokens), 0)::bigint,
  COALESCE(SUM(units), 0)::bigint,
  COALESCE(SUM(unit_secondary), 0)::bigint
FROM llm_usage_records%s
GROUP BY 1
ORDER BY 1`, bucket, where)

	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []TimeseriesPoint
	for rows.Next() {
		var p TimeseriesPoint
		if err := rows.Scan(&p.T, &p.Requests, &p.InputTokens, &p.OutputTokens, &p.CacheReadTokens, &p.Units, &p.UnitSecondary); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// QueryRecords returns a paginated list of usage records.
func (r *Recorder) QueryRecords(ctx context.Context, f QueryFilters, limit, offset int) (*RecordsPage, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	where, args := buildWhere(f)
	countSQL := `SELECT COUNT(*)::bigint FROM llm_usage_records` + where
	var total int64
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	listSQL := `
SELECT
  id, request_id, created_at, endpoint, modality,
  provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id,
  stream, status_code, success,
  queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens,
  image_input_tokens, image_cached_tokens, image_output_tokens,
  unit_kind, units, unit_secondary,
  usage_json
FROM llm_usage_records` + where + `
ORDER BY created_at DESC
LIMIT $` + strconv.Itoa(len(args)+1) + ` OFFSET $` + strconv.Itoa(len(args)+2)

	rows, err := r.pool.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	page := &RecordsPage{
		From:   f.From,
		To:     f.To,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}
	for rows.Next() {
		rec, err := scanRecordRow(rows)
		if err != nil {
			return nil, err
		}
		page.Records = append(page.Records, rec)
	}
	return page, rows.Err()
}

// DeleteRecords removes usage rows matching filters and returns the number deleted.
func (r *Recorder) DeleteRecords(ctx context.Context, f QueryFilters) (int64, error) {
	if r == nil || r.pool == nil {
		return 0, ErrUsageDisabled
	}
	where, args := buildWhere(f)
	tag, err := r.pool.Exec(ctx, `DELETE FROM llm_usage_records`+where, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// StreamRecords streams all matching usage records (no pagination) in created_at DESC order.
func (r *Recorder) StreamRecords(ctx context.Context, f QueryFilters, fn func(RecordRow) error) error {
	if r == nil || r.pool == nil {
		return ErrUsageDisabled
	}
	if fn == nil {
		return nil
	}
	where, args := buildWhere(f)
	listSQL := `
SELECT
  id, request_id, created_at, endpoint, modality,
  provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id,
  stream, status_code, success,
  queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens,
  image_input_tokens, image_cached_tokens, image_output_tokens,
  unit_kind, units, unit_secondary,
  usage_json
FROM llm_usage_records` + where + `
ORDER BY created_at DESC`

	rows, err := r.pool.Query(ctx, listSQL, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		rec, err := scanRecordRow(rows)
		if err != nil {
			return err
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
	return rows.Err()
}

// DistinctProviders returns sorted non-null provider_id values in the table.
func (r *Recorder) DistinctProviders(ctx context.Context) ([]string, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	rows, err := r.pool.Query(ctx, `
SELECT DISTINCT provider_id
FROM llm_usage_records
WHERE provider_id IS NOT NULL
ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}

func scanRecordRow(rows pgx.Rows) (RecordRow, error) {
	var rec RecordRow
	var usageJSON []byte
	if err := rows.Scan(
		&rec.ID, &rec.RequestID, &rec.CreatedAt, &rec.Endpoint, &rec.Modality,
		&rec.ProviderID, &rec.ProviderKind, &rec.LogicalModel, &rec.UpstreamModel,
		&rec.AccountID, &rec.APIKeyID,
		&rec.Stream, &rec.StatusCode, &rec.Success,
		&rec.QueueWaitMs, &rec.UpstreamHeadersMs, &rec.TTFBMs, &rec.DecodeMs, &rec.TotalMs,
		&rec.InputTokens, &rec.OutputTokens, &rec.CacheReadTokens, &rec.CacheWriteTokens, &rec.ReasoningTokens, &rec.TotalTokens,
		&rec.ImageInputTokens, &rec.ImageCachedTokens, &rec.ImageOutputTokens,
		&rec.UnitKind, &rec.Units, &rec.UnitSecondary,
		&usageJSON,
	); err != nil {
		return RecordRow{}, err
	}
	if len(usageJSON) > 0 {
		rec.UsageJSON = json.RawMessage(usageJSON)
	}
	return rec, nil
}

func buildWhere(f QueryFilters) (string, []any) {
	return buildWherePrefixed(f, "")
}

// buildWherePrefixed builds the same filters as buildWhere, optionally qualifying
// columns with a table alias (e.g. "u" → "u.created_at").
func buildWherePrefixed(f QueryFilters, alias string) (string, []any) {
	col := func(name string) string {
		if alias == "" {
			return name
		}
		return alias + "." + name
	}
	var clauses []string
	var args []any
	n := 1
	if !f.Unbounded {
		clauses = append(clauses, fmt.Sprintf("%s >= $%d", col("created_at"), n))
		args = append(args, f.From)
		n++
		clauses = append(clauses, fmt.Sprintf("%s < $%d", col("created_at"), n))
		args = append(args, f.To)
		n++
	}

	modality := f.Modality
	if modality == "" {
		modality = ModalityLM
	}
	clauses = append(clauses, fmt.Sprintf("%s = $%d", col("modality"), n))
	args = append(args, string(modality))
	n++

	if ep := strings.TrimSpace(f.Endpoint); ep != "" {
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col("endpoint"), n))
		args = append(args, ep)
		n++
	}
	if pid := strings.TrimSpace(f.ProviderID); pid != "" {
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col("provider_id"), n))
		args = append(args, pid)
		n++
	}
	if lm := strings.TrimSpace(f.LogicalModel); lm != "" {
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col("logical_model"), n))
		args = append(args, lm)
		n++
	}
	if acct := strings.TrimSpace(f.AccountID); acct != "" {
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col("account_id"), n))
		args = append(args, acct)
		n++
	}
	if f.APIKeyID > 0 {
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col("api_key_id"), n))
		args = append(args, f.APIKeyID)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// ParseEndpointFilter validates an optional endpoint filter scoped to modality.
func ParseEndpointFilter(s string, modality Modality) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if modality == "" {
		modality = ModalityLM
	}
	ep := Endpoint(s)
	if !EndpointAllowedForModality(modality, ep) {
		allowed := AllowedEndpointsForModality(modality)
		names := make([]string, len(allowed))
		for i, a := range allowed {
			names[i] = string(a)
		}
		return "", fmt.Errorf("invalid endpoint %q for modality %q (want %s)", s, modality, strings.Join(names, ", "))
	}
	return s, nil
}

func unitKindForModality(m Modality) UnitKind {
	switch m {
	case ModalityTTS:
		return UnitKindCharacters
	case ModalityImage:
		return UnitKindImages
	case ModalityVideo:
		return UnitKindVideos
	default:
		return UnitKindTokens
	}
}

// IsNoRows reports whether err is pgx.ErrNoRows.
func IsNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
