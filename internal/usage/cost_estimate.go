package usage

import (
	"context"
	"fmt"
	"time"
)

// CostEstimateTotals is aggregated USD cost for matching usage records.
// Missing binding/rate/price fields contribute $0 (same as frontend sumCostEstimates).
type CostEstimateTotals struct {
	Total         float64   `json:"total"`
	Input         float64   `json:"input"`
	InputUncached float64   `json:"input_uncached"`
	InputCached   float64   `json:"input_cached"`
	Output        float64   `json:"output"`
	ImageInput    float64   `json:"image_input"`
	ImageOutput   float64   `json:"image_output"`
	Rows          int64     `json:"rows"`
	PricedRows    int64     `json:"priced_rows"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
}

// CostTimeseriesPoint is estimated USD cost for one time bucket.
type CostTimeseriesPoint struct {
	T             time.Time `json:"t"`
	InputUncached float64   `json:"input_uncached"`
	InputCached   float64   `json:"input_cached"`
	Input         float64   `json:"input"`
	Output        float64   `json:"output"`
	ImageInput    float64   `json:"image_input"`
	ImageOutput   float64   `json:"image_output"`
	Total         float64   `json:"total"`
}

// CostBreakdownRow is estimated USD cost for one group_by key.
type CostBreakdownRow struct {
	Group         string  `json:"group"`
	Key           string  `json:"key"`
	Requests      int64   `json:"requests"`
	InputUncached float64 `json:"input_uncached"`
	InputCached   float64 `json:"input_cached"`
	Input         float64 `json:"input"`
	Output        float64 `json:"output"`
	ImageInput    float64 `json:"image_input"`
	ImageOutput   float64 `json:"image_output"`
	Total         float64 `json:"total"`
	ShareTotal    float64 `json:"share_total"`
}

// Shared join: usage row → provider binding → rate effective at created_at.
const costRateJoinSQL = `
LEFT JOIN llm_usage_provider_price_bindings b
  ON b.provider_id = u.provider_id
LEFT JOIN LATERAL (
  SELECT r.id,
    r.input_uncached_per_mtok, r.input_cached_per_mtok, r.output_uncached_per_mtok,
    r.image_input_uncached_per_mtok, r.image_input_cached_per_mtok, r.image_output_per_mtok
  FROM llm_usage_price_rates r
  WHERE r.collection_id = b.collection_id
    AND r.upstream_model = u.upstream_model
    AND r.effective_from <= u.created_at
    AND (r.effective_to IS NULL OR u.created_at < r.effective_to)
  ORDER BY r.effective_from DESC
  LIMIT 1
) rate ON TRUE`

// Text vs image token prices. image_* columns are the image portion of the
// totals; LM rows leave them NULL, which COALESCE treats as 0.
const costTextInputUncachedSQL = `(GREATEST(COALESCE(u.input_tokens, 0) - COALESCE(u.image_input_tokens, 0) - GREATEST(COALESCE(u.cache_read_tokens, 0) - COALESCE(u.image_cached_tokens, 0), 0), 0)::numeric / 1000000.0) * COALESCE(rate.input_uncached_per_mtok, 0)`
const costTextInputCachedSQL = `(GREATEST(COALESCE(u.cache_read_tokens, 0) - COALESCE(u.image_cached_tokens, 0), 0)::numeric / 1000000.0) * COALESCE(rate.input_cached_per_mtok, 0)`
const costImageInputUncachedSQL = `(GREATEST(COALESCE(u.image_input_tokens, 0) - COALESCE(u.image_cached_tokens, 0), 0)::numeric / 1000000.0) * COALESCE(rate.image_input_uncached_per_mtok, 0)`
const costImageInputCachedSQL = `(GREATEST(COALESCE(u.image_cached_tokens, 0), 0)::numeric / 1000000.0) * COALESCE(rate.image_input_cached_per_mtok, 0)`
const costTextOutputSQL = `(GREATEST(COALESCE(u.output_tokens, 0) - COALESCE(u.image_output_tokens, 0), 0)::numeric / 1000000.0) * COALESCE(rate.output_uncached_per_mtok, 0)`
const costImageOutputSQL = `(GREATEST(COALESCE(u.image_output_tokens, 0), 0)::numeric / 1000000.0) * COALESCE(rate.image_output_per_mtok, 0)`

const costInputUncachedSQL = `(` + costTextInputUncachedSQL + ` + ` + costImageInputUncachedSQL + `)`
const costInputCachedSQL = `(` + costTextInputCachedSQL + ` + ` + costImageInputCachedSQL + `)`
const costOutputSQL = `(` + costTextOutputSQL + ` + ` + costImageOutputSQL + `)`
const costImageInputSQL = `(` + costImageInputUncachedSQL + ` + ` + costImageInputCachedSQL + `)`

// QueryCostEstimate aggregates estimated USD cost for all matching usage rows.
// Joins provider→collection bindings and the rate version effective at each
// record's created_at (upstream_model + half-open [effective_from, effective_to)).
func (r *Recorder) QueryCostEstimate(ctx context.Context, f QueryFilters) (*CostEstimateTotals, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	where, args := buildWherePrefixed(f, "u")
	sql := fmt.Sprintf(`
SELECT
  COUNT(*)::bigint AS rows,
  COUNT(*) FILTER (
    WHERE rate.id IS NOT NULL
      AND (
        rate.input_uncached_per_mtok IS NOT NULL
        OR rate.input_cached_per_mtok IS NOT NULL
        OR rate.output_uncached_per_mtok IS NOT NULL
        OR rate.image_input_uncached_per_mtok IS NOT NULL
        OR rate.image_input_cached_per_mtok IS NOT NULL
        OR rate.image_output_per_mtok IS NOT NULL
      )
  )::bigint AS priced_rows,
  COALESCE(SUM(%s), 0)::float8 AS input_uncached,
  COALESCE(SUM(%s), 0)::float8 AS input_cached,
  COALESCE(SUM(%s), 0)::float8 AS output,
  COALESCE(SUM(%s), 0)::float8 AS image_input,
  COALESCE(SUM(%s), 0)::float8 AS image_output
FROM llm_usage_records u
%s
%s`, costInputUncachedSQL, costInputCachedSQL, costOutputSQL, costImageInputSQL, costImageOutputSQL, costRateJoinSQL, where)

	var out CostEstimateTotals
	err := r.pool.QueryRow(ctx, sql, args...).Scan(
		&out.Rows,
		&out.PricedRows,
		&out.InputUncached,
		&out.InputCached,
		&out.Output,
		&out.ImageInput,
		&out.ImageOutput,
	)
	if err != nil {
		return nil, err
	}
	out.Input = out.InputUncached + out.InputCached
	out.Total = out.Input + out.Output
	out.From = f.From.UTC()
	out.To = f.To.UTC()
	return &out, nil
}

// QueryCostTimeseries returns estimated USD cost trends over time buckets.
func (r *Recorder) QueryCostTimeseries(ctx context.Context, f QueryFilters, bucket string) ([]CostTimeseriesPoint, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	where, args := buildWherePrefixed(f, "u")
	sql := fmt.Sprintf(`
SELECT
  date_trunc('%s', u.created_at AT TIME ZONE 'UTC') AS bucket,
  COALESCE(SUM(%s), 0)::float8 AS input_uncached,
  COALESCE(SUM(%s), 0)::float8 AS input_cached,
  COALESCE(SUM(%s), 0)::float8 AS output,
  COALESCE(SUM(%s), 0)::float8 AS image_input,
  COALESCE(SUM(%s), 0)::float8 AS image_output
FROM llm_usage_records u
%s
%s
GROUP BY 1
ORDER BY 1`, bucket, costInputUncachedSQL, costInputCachedSQL, costOutputSQL, costImageInputSQL, costImageOutputSQL, costRateJoinSQL, where)

	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []CostTimeseriesPoint
	for rows.Next() {
		var p CostTimeseriesPoint
		if err := rows.Scan(&p.T, &p.InputUncached, &p.InputCached, &p.Output, &p.ImageInput, &p.ImageOutput); err != nil {
			return nil, err
		}
		p.Input = p.InputUncached + p.InputCached
		p.Total = p.Input + p.Output
		points = append(points, p)
	}
	return points, rows.Err()
}

// QueryCostBreakdown returns estimated USD cost grouped by a dimension.
func (r *Recorder) QueryCostBreakdown(ctx context.Context, f QueryFilters, groupBy GroupBy) ([]CostBreakdownRow, error) {
	if r == nil || r.pool == nil {
		return nil, ErrUsageDisabled
	}
	where, args := buildWherePrefixed(f, "u")
	col := "u." + groupBy.column()
	sql := fmt.Sprintf(`
SELECT
  COALESCE(%s::text, '(unknown)') AS key,
  COUNT(*)::bigint AS requests,
  COALESCE(SUM(%s), 0)::float8 AS input_uncached,
  COALESCE(SUM(%s), 0)::float8 AS input_cached,
  COALESCE(SUM(%s), 0)::float8 AS output,
  COALESCE(SUM(%s), 0)::float8 AS image_input,
  COALESCE(SUM(%s), 0)::float8 AS image_output
FROM llm_usage_records u
%s
%s
GROUP BY 1
ORDER BY (COALESCE(SUM(%s), 0) + COALESCE(SUM(%s), 0) + COALESCE(SUM(%s), 0)) DESC
LIMIT 50`,
		col,
		costInputUncachedSQL, costInputCachedSQL, costOutputSQL, costImageInputSQL, costImageOutputSQL,
		costRateJoinSQL, where,
		costInputUncachedSQL, costInputCachedSQL, costOutputSQL,
	)

	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CostBreakdownRow, 0, 16)
	var grandTotal float64
	for rows.Next() {
		var row CostBreakdownRow
		row.Group = string(groupBy)
		if err := rows.Scan(&row.Key, &row.Requests, &row.InputUncached, &row.InputCached, &row.Output, &row.ImageInput, &row.ImageOutput); err != nil {
			return nil, err
		}
		row.Input = row.InputUncached + row.InputCached
		row.Total = row.Input + row.Output
		grandTotal += row.Total
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if grandTotal > 0 {
		for i := range out {
			out[i].ShareTotal = out[i].Total / grandTotal
		}
	}
	return out, nil
}
