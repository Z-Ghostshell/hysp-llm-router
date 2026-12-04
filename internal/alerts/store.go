package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Alert event states.
const (
	stateFiring   = "firing"
	stateResolved = "resolved"
)

// Event is one state transition. It is what gets logged, persisted and posted
// to the webhook, so the three views of an alert cannot drift apart.
type Event struct {
	At         time.Time `json:"at"`
	InstanceID string    `json:"instance_id"`
	RuleID     string    `json:"rule_id"`
	Subject    string    `json:"subject"`
	// State is "firing" or "resolved".
	State     string   `json:"state"`
	Severity  Severity `json:"severity"`
	Value     float64  `json:"value"`
	Threshold float64  `json:"threshold"`
	Summary   string   `json:"summary"`
}

// ErrHistoryUnavailable is returned when alert history is asked for without a
// database behind it.
var ErrHistoryUnavailable = errors.New("alert history unavailable (no database)")

const createEventsTableSQL = `
CREATE TABLE IF NOT EXISTS llm_router_alert_events (
  id          BIGSERIAL PRIMARY KEY,
  created_at  TIMESTAMPTZ NOT NULL,
  instance_id TEXT NOT NULL,
  rule_id     TEXT NOT NULL,
  subject     TEXT NOT NULL,
  state       TEXT NOT NULL,
  severity    TEXT NOT NULL,
  value       DOUBLE PRECISION NOT NULL DEFAULT 0,
  threshold   DOUBLE PRECISION NOT NULL DEFAULT 0,
  summary     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_llm_router_alert_events_created ON llm_router_alert_events (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_llm_router_alert_events_rule ON llm_router_alert_events (rule_id, created_at DESC);
`

// Store persists alert transitions. Writes are asynchronous and dropped rather
// than retried: an alert that cannot be filed must not be able to slow down the
// evaluator, and the same transition is already in the log.
type Store struct {
	ch        chan Event
	pool      *pgxpool.Pool
	retention time.Duration
	dropped   atomic.Int64

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

const (
	eventChanCap        = 256
	eventFlushEvery     = time.Second
	eventRetentionEvery = time.Hour
	// DefaultRetention keeps enough history to look back over a bad week.
	DefaultRetention = 30 * 24 * time.Hour
)

// NewStoreWithPool creates a Store on an existing pool and ensures the table
// exists.
func NewStoreWithPool(parent context.Context, pool *pgxpool.Pool, retention time.Duration) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("alert event store: nil pool")
	}
	if _, err := pool.Exec(parent, createEventsTableSQL); err != nil {
		return nil, fmt.Errorf("alert events create table: %w", err)
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Store{
		ch:        make(chan Event, eventChanCap),
		pool:      pool,
		retention: retention,
		cancel:    cancel,
	}
	s.wg.Add(1)
	go s.run(ctx)
	return s, nil
}

// Submit files a transition without blocking.
func (s *Store) Submit(ev Event) {
	if s == nil {
		return
	}
	select {
	case s.ch <- ev:
	default:
		s.dropped.Add(1)
	}
}

// Dropped returns how many transitions were discarded under backpressure.
func (s *Store) Dropped() int64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

// Close stops the writer and flushes what is pending.
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.cancel()
	s.wg.Wait()
}

func (s *Store) run(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(eventRetentionEvery)
	defer ticker.Stop()
	s.purge(ctx)
	for {
		select {
		case ev := <-s.ch:
			s.insert(ctx, ev)
		case <-ticker.C:
			s.purge(ctx)
		case <-ctx.Done():
			// Drain what is queued on a short budget of its own: ctx is already
			// cancelled, so reusing it would fail every insert.
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			for {
				select {
				case ev := <-s.ch:
					s.insert(flushCtx, ev)
				default:
					cancel()
					return
				}
			}
		}
	}
}

func (s *Store) insert(ctx context.Context, ev Event) {
	_, err := s.pool.Exec(ctx, `
INSERT INTO llm_router_alert_events
  (created_at, instance_id, rule_id, subject, state, severity, value, threshold, summary)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		ev.At, ev.InstanceID, ev.RuleID, ev.Subject, ev.State, string(ev.Severity), ev.Value, ev.Threshold, ev.Summary)
	if err != nil {
		slog.Warn("alert event write failed", "error", err, "rule", ev.RuleID, "subject", ev.Subject)
	}
}

func (s *Store) purge(ctx context.Context) {
	if s.retention <= 0 {
		return
	}
	cutoff := time.Now().Add(-s.retention)
	if _, err := s.pool.Exec(ctx, `DELETE FROM llm_router_alert_events WHERE created_at < $1`, cutoff); err != nil {
		slog.Warn("alert event retention purge failed", "error", err)
	}
}

// EventFilters selects rows for a history query.
type EventFilters struct {
	From       time.Time
	To         time.Time
	RuleID     string
	Subject    string
	InstanceID string
	Limit      int
}

// Query event limits.
const (
	DefaultEventLimit = 100
	MaxEventLimit     = 1000
)

// QueryEvents returns transitions newest first.
func (s *Store) QueryEvents(ctx context.Context, f EventFilters) ([]Event, error) {
	if s == nil || s.pool == nil {
		return nil, ErrHistoryUnavailable
	}
	where := []string{"created_at >= $1", "created_at < $2"}
	args := []any{f.From, f.To}
	add := func(col, val string) {
		if v := strings.TrimSpace(val); v != "" {
			args = append(args, v)
			where = append(where, fmt.Sprintf("%s = $%d", col, len(args)))
		}
	}
	add("rule_id", f.RuleID)
	add("subject", f.Subject)
	add("instance_id", f.InstanceID)
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultEventLimit
	}
	if limit > MaxEventLimit {
		limit = MaxEventLimit
	}
	args = append(args, limit)
	sql := fmt.Sprintf(`
SELECT created_at, instance_id, rule_id, subject, state, severity, value, threshold, summary
FROM llm_router_alert_events
WHERE %s
ORDER BY created_at DESC, id DESC
LIMIT $%d`, strings.Join(where, " AND "), len(args))

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var ev Event
		var sev string
		if err := rows.Scan(&ev.At, &ev.InstanceID, &ev.RuleID, &ev.Subject, &ev.State, &sev,
			&ev.Value, &ev.Threshold, &ev.Summary); err != nil {
			return nil, err
		}
		ev.Severity = Severity(sev)
		out = append(out, ev)
	}
	return out, rows.Err()
}
