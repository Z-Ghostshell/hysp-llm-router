package quotastats

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	chanCap        = 4096
	maxBatch       = 200
	maxDelay       = 500 * time.Millisecond
	retentionEvery = 10 * time.Minute
)

var samplesDropped = promauto.NewCounter(
	prometheus.CounterOpts{
		Name: "hysp_llm_router_quota_samples_dropped_total",
		Help: "Quota samples dropped because the recorder channel was full.",
	},
)

const createTableSQL = `
CREATE TABLE IF NOT EXISTS llm_quota_samples (
  id                    BIGSERIAL PRIMARY KEY,
  created_at            TIMESTAMPTZ NOT NULL,
  instance_id           TEXT NOT NULL,
  quota_key             TEXT NOT NULL,
  rpm_limit             BIGINT NOT NULL DEFAULT 0,
  rpm_effective_limit   BIGINT NOT NULL DEFAULT 0,
  rpm_in_window         BIGINT NOT NULL DEFAULT 0,
  tpm_limit             BIGINT NOT NULL DEFAULT 0,
  tpm_effective_limit   BIGINT NOT NULL DEFAULT 0,
  tpm_in_window         BIGINT NOT NULL DEFAULT 0,
  active                INT NOT NULL DEFAULT 0,
  waiting               INT NOT NULL DEFAULT 0,
  queue_depth           INT NOT NULL DEFAULT 0,
  eta_seconds           DOUBLE PRECISION NOT NULL DEFAULT 0,
  breaker_open          BOOLEAN NOT NULL DEFAULT FALSE,
  rejected_total        BIGINT NOT NULL DEFAULT 0,
  rpm_throttled_total   BIGINT NOT NULL DEFAULT 0,
  tpm_throttled_total   BIGINT NOT NULL DEFAULT 0,
  queue_abandoned_total BIGINT NOT NULL DEFAULT 0,
  breaker_trips_total   BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_llm_quota_samples_key_created ON llm_quota_samples (quota_key, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_llm_quota_samples_created ON llm_quota_samples (created_at);
`

// migrateTableSQL brings a table created before the cross-instance exchange up
// to date. Rows written earlier keep 0 in the new columns, which reads as "all
// of this window was local" — true at the time, since nothing was federated yet.
const migrateTableSQL = `
ALTER TABLE llm_quota_samples ADD COLUMN IF NOT EXISTS local_rpm_in_window BIGINT NOT NULL DEFAULT 0;
ALTER TABLE llm_quota_samples ADD COLUMN IF NOT EXISTS peer_rpm_in_window BIGINT NOT NULL DEFAULT 0;
ALTER TABLE llm_quota_samples ADD COLUMN IF NOT EXISTS local_tpm_in_window BIGINT NOT NULL DEFAULT 0;
ALTER TABLE llm_quota_samples ADD COLUMN IF NOT EXISTS peer_tpm_in_window BIGINT NOT NULL DEFAULT 0;
`

// Sample is one persisted row: the state of one quota at one instant.
type Sample struct {
	CreatedAt  time.Time
	InstanceID string
	QuotaKey   string

	RPMLimit          int64
	RPMEffectiveLimit int64
	RPMInWindow       int64
	TPMLimit          int64
	TPMEffectiveLimit int64
	TPMInWindow       int64

	// The same windows split by who spent them, so history can show whether a
	// quota was being consumed here or elsewhere.
	LocalRPMInWindow int64
	PeerRPMInWindow  int64
	LocalTPMInWindow int64
	PeerTPMInWindow  int64

	Active     int
	Waiting    int
	QueueDepth int
	ETASeconds float64

	BreakerOpen bool

	RejectedTotal       int64
	RPMThrottledTotal   int64
	TPMThrottledTotal   int64
	QueueAbandonedTotal int64
	BreakerTripsTotal   int64
}

func sampleFrom(now time.Time, instanceID string, q QuotaState) *Sample {
	return &Sample{
		CreatedAt:           now.UTC(),
		InstanceID:          instanceID,
		QuotaKey:            q.QuotaKey,
		RPMLimit:            q.MaxRPM,
		RPMEffectiveLimit:   q.EffectiveMaxRPM,
		RPMInWindow:         q.RPMInWindow,
		TPMLimit:            q.MaxTPM,
		TPMEffectiveLimit:   q.EffectiveMaxTPM,
		TPMInWindow:         q.TPMInWindow,
		LocalRPMInWindow:    q.LocalRPMInWindow,
		PeerRPMInWindow:     q.PeerRPMInWindow,
		LocalTPMInWindow:    q.LocalTPMInWindow,
		PeerTPMInWindow:     q.PeerTPMInWindow,
		Active:              q.Active,
		Waiting:             q.Waiting,
		QueueDepth:          q.QueueDepth,
		ETASeconds:          q.ETASeconds,
		BreakerOpen:         q.BreakerOpen,
		RejectedTotal:       q.RejectedTotal,
		RPMThrottledTotal:   q.RPMThrottledTotal,
		TPMThrottledTotal:   q.TPMThrottledTotal,
		QueueAbandonedTotal: q.QueueAbandonedTotal,
		BreakerTripsTotal:   q.BreakerTripsTotal,
	}
}

// Recorder asynchronously persists quota samples to Postgres and purges rows
// past the retention window. It never blocks the sampler: a full channel drops
// the sample and increments a counter.
type Recorder struct {
	ch        chan *Sample
	pool      *pgxpool.Pool
	retention time.Duration
	dropped   atomic.Int64

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewRecorderWithPool creates a Recorder on an existing pool and ensures the
// table exists.
func NewRecorderWithPool(parent context.Context, pool *pgxpool.Pool, retention time.Duration) (*Recorder, error) {
	if pool == nil {
		return nil, fmt.Errorf("quota sample recorder: nil pool")
	}
	if _, err := pool.Exec(parent, createTableSQL); err != nil {
		return nil, fmt.Errorf("quota samples create table: %w", err)
	}
	if _, err := pool.Exec(parent, migrateTableSQL); err != nil {
		return nil, fmt.Errorf("quota samples migrate table: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	r := &Recorder{
		ch:        make(chan *Sample, chanCap),
		pool:      pool,
		retention: retention,
		cancel:    cancel,
	}
	r.wg.Add(1)
	go r.run(ctx)
	return r, nil
}

// Submit enqueues a sample without blocking.
func (r *Recorder) Submit(s *Sample) {
	if r == nil || s == nil {
		return
	}
	select {
	case r.ch <- s:
	default:
		r.dropped.Add(1)
		samplesDropped.Inc()
	}
}

// Dropped returns how many samples were discarded due to backpressure.
func (r *Recorder) Dropped() int64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

// Close stops the worker and flushes pending samples.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
}

func (r *Recorder) run(ctx context.Context) {
	defer r.wg.Done()
	batch := make([]*Sample, 0, maxBatch)
	ticker := time.NewTicker(maxDelay)
	defer ticker.Stop()
	retentionTicker := time.NewTicker(retentionEvery)
	defer retentionTicker.Stop()

	flush := func(flushCtx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := r.insertBatch(flushCtx, batch); err != nil {
			slog.Warn("quota sample flush failed", "error", err, "batch_size", len(batch))
		}
		batch = batch[:0]
	}

	purge := func(purgeCtx context.Context) {
		if r.retention <= 0 {
			return
		}
		cutoff := time.Now().Add(-r.retention)
		if _, err := r.pool.Exec(purgeCtx, `DELETE FROM llm_quota_samples WHERE created_at < $1`, cutoff); err != nil {
			slog.Warn("quota sample retention purge failed", "error", err)
		}
	}

	purge(ctx)
	for {
		select {
		case s := <-r.ch:
			batch = append(batch, s)
			if len(batch) >= maxBatch {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		case <-retentionTicker.C:
			purge(ctx)
		case <-ctx.Done():
			for {
				select {
				case s := <-r.ch:
					batch = append(batch, s)
				default:
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					flush(shutdownCtx)
					cancel()
					return
				}
			}
		}
	}
}

const insertColumns = 23

func (r *Recorder) insertBatch(ctx context.Context, batch []*Sample) error {
	if len(batch) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO llm_quota_samples (
  created_at, instance_id, quota_key,
  rpm_limit, rpm_effective_limit, rpm_in_window,
  tpm_limit, tpm_effective_limit, tpm_in_window,
  local_rpm_in_window, peer_rpm_in_window, local_tpm_in_window, peer_tpm_in_window,
  active, waiting, queue_depth, eta_seconds, breaker_open,
  rejected_total, rpm_throttled_total, tpm_throttled_total, queue_abandoned_total, breaker_trips_total
) VALUES `)
	args := make([]any, 0, len(batch)*insertColumns)
	for i, s := range batch {
		if i > 0 {
			sb.WriteByte(',')
		}
		base := i * insertColumns
		sb.WriteByte('(')
		for j := 0; j < insertColumns; j++ {
			if j > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, "$%d", base+j+1)
		}
		sb.WriteByte(')')
		args = append(args,
			s.CreatedAt,
			s.InstanceID,
			s.QuotaKey,
			s.RPMLimit,
			s.RPMEffectiveLimit,
			s.RPMInWindow,
			s.TPMLimit,
			s.TPMEffectiveLimit,
			s.TPMInWindow,
			s.LocalRPMInWindow,
			s.PeerRPMInWindow,
			s.LocalTPMInWindow,
			s.PeerTPMInWindow,
			s.Active,
			s.Waiting,
			s.QueueDepth,
			s.ETASeconds,
			s.BreakerOpen,
			s.RejectedTotal,
			s.RPMThrottledTotal,
			s.TPMThrottledTotal,
			s.QueueAbandonedTotal,
			s.BreakerTripsTotal,
		)
	}
	_, err := r.pool.Exec(ctx, sb.String(), args...)
	return err
}
