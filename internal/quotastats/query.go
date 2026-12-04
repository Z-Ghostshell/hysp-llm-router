package quotastats

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrSamplingDisabled is returned when history is requested but no database is
// backing the sampler.
var ErrSamplingDisabled = errors.New("quota sampling history unavailable (no database)")

// TimeseriesFilters selects the rows for a history query.
type TimeseriesFilters struct {
	From       time.Time
	To         time.Time
	QuotaKey   string
	InstanceID string
}

// TimeseriesPoint is one bucket of quota history. Window values are averaged
// within the bucket and peaked separately; the counters are cumulative, so the
// bucket keeps the maximum and callers difference consecutive buckets to get a
// rate.
type TimeseriesPoint struct {
	T                   time.Time `json:"t"`
	Samples             int64     `json:"samples"`
	RPMLimit            int64     `json:"rpm_limit"`
	RPMEffectiveLimit   int64     `json:"rpm_effective_limit"`
	RPMInWindowAvg      float64   `json:"rpm_in_window_avg"`
	RPMInWindowMax      int64     `json:"rpm_in_window_max"`
	TPMLimit            int64     `json:"tpm_limit"`
	TPMEffectiveLimit   int64     `json:"tpm_effective_limit"`
	TPMInWindowAvg      float64   `json:"tpm_in_window_avg"`
	TPMInWindowMax      int64     `json:"tpm_in_window_max"`
	LocalRPMAvg         float64   `json:"local_rpm_in_window_avg"`
	PeerRPMAvg          float64   `json:"peer_rpm_in_window_avg"`
	LocalTPMAvg         float64   `json:"local_tpm_in_window_avg"`
	PeerTPMAvg          float64   `json:"peer_tpm_in_window_avg"`
	ActiveMax           int64     `json:"active_max"`
	WaitingMax          int64     `json:"waiting_max"`
	ETASecondsMax       float64   `json:"eta_seconds_max"`
	BreakerOpen         bool      `json:"breaker_open"`
	RejectedTotal       int64     `json:"rejected_total"`
	RPMThrottledTotal   int64     `json:"rpm_throttled_total"`
	TPMThrottledTotal   int64     `json:"tpm_throttled_total"`
	QueueAbandonedTotal int64     `json:"queue_abandoned_total"`
	BreakerTripsTotal   int64     `json:"breaker_trips_total"`
}

// SupportedBuckets maps an API bucket value to a Postgres date_trunc unit.
var SupportedBuckets = map[string]string{
	"minute": "minute",
	"1m":     "minute",
	"hour":   "hour",
	"1h":     "hour",
	"day":    "day",
	"1d":     "day",
}

// ParseBucket resolves the bucket query parameter. Empty picks a bucket from the
// range width: quota samples arrive every few seconds, so a wide range needs
// coarse buckets to stay readable.
func ParseBucket(s string, from, to time.Time) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		switch d := to.Sub(from); {
		case d <= 6*time.Hour:
			return "minute", nil
		case d <= 7*24*time.Hour:
			return "hour", nil
		default:
			return "day", nil
		}
	}
	unit, ok := SupportedBuckets[s]
	if !ok {
		return "", fmt.Errorf("invalid bucket %q (want 1m, 1h, or 1d)", s)
	}
	return unit, nil
}

// QueryTimeseries returns bucketed history for one or all quota keys.
func (r *Recorder) QueryTimeseries(ctx context.Context, f TimeseriesFilters, bucket string) ([]TimeseriesPoint, error) {
	if r == nil || r.pool == nil {
		return nil, ErrSamplingDisabled
	}
	unit, ok := SupportedBuckets[bucket]
	if !ok {
		return nil, fmt.Errorf("invalid bucket %q", bucket)
	}
	where := []string{"created_at >= $1", "created_at < $2"}
	args := []any{f.From, f.To}
	if k := strings.TrimSpace(f.QuotaKey); k != "" {
		args = append(args, k)
		where = append(where, fmt.Sprintf("quota_key = $%d", len(args)))
	}
	if id := strings.TrimSpace(f.InstanceID); id != "" {
		args = append(args, id)
		where = append(where, fmt.Sprintf("instance_id = $%d", len(args)))
	}
	sql := fmt.Sprintf(`
SELECT
  date_trunc('%s', created_at AT TIME ZONE 'UTC') AS bucket,
  COUNT(*)::bigint,
  COALESCE(MAX(rpm_limit), 0)::bigint,
  COALESCE(MAX(rpm_effective_limit), 0)::bigint,
  COALESCE(AVG(rpm_in_window), 0)::double precision,
  COALESCE(MAX(rpm_in_window), 0)::bigint,
  COALESCE(MAX(tpm_limit), 0)::bigint,
  COALESCE(MAX(tpm_effective_limit), 0)::bigint,
  COALESCE(AVG(tpm_in_window), 0)::double precision,
  COALESCE(MAX(tpm_in_window), 0)::bigint,
  COALESCE(AVG(local_rpm_in_window), 0)::double precision,
  COALESCE(AVG(peer_rpm_in_window), 0)::double precision,
  COALESCE(AVG(local_tpm_in_window), 0)::double precision,
  COALESCE(AVG(peer_tpm_in_window), 0)::double precision,
  COALESCE(MAX(active), 0)::bigint,
  COALESCE(MAX(waiting), 0)::bigint,
  COALESCE(MAX(eta_seconds), 0)::double precision,
  COALESCE(BOOL_OR(breaker_open), FALSE),
  COALESCE(MAX(rejected_total), 0)::bigint,
  COALESCE(MAX(rpm_throttled_total), 0)::bigint,
  COALESCE(MAX(tpm_throttled_total), 0)::bigint,
  COALESCE(MAX(queue_abandoned_total), 0)::bigint,
  COALESCE(MAX(breaker_trips_total), 0)::bigint
FROM llm_quota_samples
WHERE %s
GROUP BY 1
ORDER BY 1`, unit, strings.Join(where, " AND "))

	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []TimeseriesPoint
	for rows.Next() {
		var p TimeseriesPoint
		if err := rows.Scan(
			&p.T, &p.Samples,
			&p.RPMLimit, &p.RPMEffectiveLimit, &p.RPMInWindowAvg, &p.RPMInWindowMax,
			&p.TPMLimit, &p.TPMEffectiveLimit, &p.TPMInWindowAvg, &p.TPMInWindowMax,
			&p.LocalRPMAvg, &p.PeerRPMAvg, &p.LocalTPMAvg, &p.PeerTPMAvg,
			&p.ActiveMax, &p.WaitingMax, &p.ETASecondsMax, &p.BreakerOpen,
			&p.RejectedTotal, &p.RPMThrottledTotal, &p.TPMThrottledTotal, &p.QueueAbandonedTotal, &p.BreakerTripsTotal,
		); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// Meta describes what history is available.
type Meta struct {
	Enabled  bool       `json:"enabled"`
	RowCount int64      `json:"row_count"`
	Earliest *time.Time `json:"earliest,omitempty"`
	Latest   *time.Time `json:"latest,omitempty"`
}

// QueryMeta returns row bounds for the samples table.
func (r *Recorder) QueryMeta(ctx context.Context) (*Meta, error) {
	if r == nil || r.pool == nil {
		return &Meta{Enabled: false}, nil
	}
	out := &Meta{Enabled: true}
	row := r.pool.QueryRow(ctx, `SELECT COUNT(*), MIN(created_at), MAX(created_at) FROM llm_quota_samples`)
	var earliest, latest *time.Time
	if err := row.Scan(&out.RowCount, &earliest, &latest); err != nil {
		return nil, err
	}
	out.Earliest = earliest
	out.Latest = latest
	return out, nil
}
