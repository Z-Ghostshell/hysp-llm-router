package usage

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
	debugChanCap         = 32
	debugMaxQueuedBytes  = 256 << 20 // 256 MiB soft cap for in-flight records
	debugMaxBatch        = 4
	debugFlushDelay      = 500 * time.Millisecond
	debugRetentionPeriod = time.Hour

	// DefaultDebugMaxBodyBytes is the per-side body cap when config omits max_body_bytes.
	DefaultDebugMaxBodyBytes = 20 << 20 // 20 MiB
	// DefaultDebugRetention is the default row retention when config omits retention.
	DefaultDebugRetention = 72 * time.Hour
)

var debugDropped = promauto.NewCounter(
	prometheus.CounterOpts{
		Name: "hysp_llm_router_debug_dropped_total",
		Help: "Debug records dropped because the recorder channel or byte budget was full.",
	},
)

const createDebugTableSQL = `
CREATE TABLE IF NOT EXISTS llm_debug_records (
  id              BIGSERIAL PRIMARY KEY,
  request_id      TEXT NOT NULL,
  created_at      TIMESTAMPTZ NOT NULL,
  endpoint        TEXT NOT NULL,
  provider_id     TEXT,
  provider_kind   TEXT,
  logical_model   TEXT,
  upstream_model  TEXT,
  account_id      TEXT,
  api_key_id      BIGINT,
  stream          BOOLEAN,
  status_code     INT,
  error           TEXT,
  request_body    BYTEA,
  response_body   BYTEA,
  request_truncated  BOOLEAN NOT NULL DEFAULT FALSE,
  response_truncated BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS idx_llm_debug_created ON llm_debug_records (created_at);
CREATE INDEX IF NOT EXISTS idx_llm_debug_request_id ON llm_debug_records (request_id);
`

// DebugRecord is one failed request persisted for troubleshooting.
type DebugRecord struct {
	RequestID         string
	CreatedAt         time.Time
	Endpoint          Endpoint
	ProviderID        string
	ProviderKind      string
	LogicalModel      string
	UpstreamModel     string
	AccountID         string
	APIKeyID          int64
	Stream            bool
	StatusCode        int
	Error             string
	RequestBody       []byte
	ResponseBody      []byte
	RequestTruncated  bool
	ResponseTruncated bool
}

// queuedByteSize returns the estimated memory footprint for channel budgeting.
func (rec *DebugRecord) queuedByteSize() int64 {
	if rec == nil {
		return 0
	}
	return int64(len(rec.RequestBody) + len(rec.ResponseBody))
}

// DebugSink carries request context for failure-time debug capture in taps.
type DebugSink struct {
	Recorder     *DebugRecorder
	RequestBody  []byte
	MaxBodyBytes int64
}

// DebugRecorder asynchronously persists debug records to Postgres.
type DebugRecorder struct {
	ch           chan *DebugRecord
	pool         *pgxpool.Pool
	maxBodyBytes int64
	retention    time.Duration
	ownsPool     bool
	queuedBytes  atomic.Int64

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewDebugRecorderWithPool creates a DebugRecorder using an existing pgxpool.
func NewDebugRecorderWithPool(parent context.Context, pool *pgxpool.Pool, maxBodyBytes int64, retention time.Duration, ownsPool bool) (*DebugRecorder, error) {
	if pool == nil {
		return nil, fmt.Errorf("debug recorder: nil pool")
	}
	if maxBodyBytes <= 0 {
		maxBodyBytes = DefaultDebugMaxBodyBytes
	}
	if retention <= 0 {
		retention = DefaultDebugRetention
	}
	if _, err := pool.Exec(parent, createDebugTableSQL); err != nil {
		if ownsPool {
			pool.Close()
		}
		return nil, fmt.Errorf("debug create table: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	r := &DebugRecorder{
		ch:           make(chan *DebugRecord, debugChanCap),
		pool:         pool,
		maxBodyBytes: maxBodyBytes,
		retention:    retention,
		ownsPool:     ownsPool,
		cancel:       cancel,
	}
	r.wg.Add(1)
	go r.run(ctx)
	return r, nil
}

// MaxBodyBytes returns the configured per-side body cap.
func (r *DebugRecorder) MaxBodyBytes() int64 {
	if r == nil {
		return DefaultDebugMaxBodyBytes
	}
	if r.maxBodyBytes <= 0 {
		return DefaultDebugMaxBodyBytes
	}
	return r.maxBodyBytes
}

// Submit enqueues a debug record without blocking.
func (r *DebugRecorder) Submit(rec *DebugRecord) {
	if r == nil || rec == nil {
		return
	}
	size := rec.queuedByteSize()
	if size > 0 && r.queuedBytes.Load()+size > debugMaxQueuedBytes {
		debugDropped.Inc()
		return
	}
	select {
	case r.ch <- rec:
		if size > 0 {
			r.queuedBytes.Add(size)
		}
	default:
		debugDropped.Inc()
	}
}

// Close stops the worker and flushes pending records.
func (r *DebugRecorder) Close() {
	if r == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
	if r.ownsPool && r.pool != nil {
		r.pool.Close()
	}
}

func (r *DebugRecorder) run(ctx context.Context) {
	defer r.wg.Done()
	batch := make([]*DebugRecord, 0, debugMaxBatch)
	ticker := time.NewTicker(debugFlushDelay)
	retentionTicker := time.NewTicker(debugRetentionPeriod)
	defer ticker.Stop()
	defer retentionTicker.Stop()

	flush := func(flushCtx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := r.insertBatch(flushCtx, batch); err != nil {
			slog.Warn("debug flush failed", "error", err, "batch_size", len(batch))
		}
		var freed int64
		for _, rec := range batch {
			freed += rec.queuedByteSize()
		}
		if freed > 0 {
			r.queuedBytes.Add(-freed)
		}
		batch = batch[:0]
	}

	purge := func(purgeCtx context.Context) {
		if r.retention <= 0 {
			return
		}
		cutoff := time.Now().Add(-r.retention)
		if _, err := r.pool.Exec(purgeCtx, `DELETE FROM llm_debug_records WHERE created_at < $1`, cutoff); err != nil {
			slog.Warn("debug retention purge failed", "error", err)
		}
	}

	for {
		select {
		case rec := <-r.ch:
			batch = append(batch, rec)
			if len(batch) >= debugMaxBatch {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		case <-retentionTicker.C:
			purge(ctx)
		case <-ctx.Done():
			for {
				select {
				case rec := <-r.ch:
					batch = append(batch, rec)
				default:
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					flush(shutdownCtx)
					purge(shutdownCtx)
					cancel()
					return
				}
			}
		}
	}
}

func (r *DebugRecorder) insertBatch(ctx context.Context, batch []*DebugRecord) error {
	if len(batch) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO llm_debug_records (
  request_id, created_at, endpoint, provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id, stream, status_code, error,
  request_body, response_body, request_truncated, response_truncated
) VALUES `)
	args := make([]any, 0, len(batch)*16)
	for i, rec := range batch {
		if i > 0 {
			sb.WriteByte(',')
		}
		base := i * 16
		fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9, base+10,
			base+11, base+12, base+13, base+14, base+15, base+16)
		var reqBody any
		if len(rec.RequestBody) > 0 {
			reqBody = rec.RequestBody
		}
		var respBody any
		if len(rec.ResponseBody) > 0 {
			respBody = rec.ResponseBody
		}
		args = append(args,
			rec.RequestID,
			rec.CreatedAt,
			string(rec.Endpoint),
			nullStr(rec.ProviderID),
			nullStr(rec.ProviderKind),
			nullStr(rec.LogicalModel),
			nullStr(rec.UpstreamModel),
			nullStr(rec.AccountID),
			nullKeyID(rec.APIKeyID),
			rec.Stream,
			rec.StatusCode,
			nullStr(rec.Error),
			reqBody,
			respBody,
			rec.RequestTruncated,
			rec.ResponseTruncated,
		)
	}
	_, err := r.pool.Exec(ctx, sb.String(), args...)
	return err
}

func capDebugBody(body []byte, maxBytes int64) (data []byte, truncated bool) {
	if len(body) == 0 {
		return nil, false
	}
	if maxBytes <= 0 {
		maxBytes = DefaultDebugMaxBodyBytes
	}
	if int64(len(body)) <= maxBytes {
		return body, false
	}
	return body[:maxBytes], true
}

// BuildDebugRecord constructs a debug record from routing metadata and raw bodies.
func BuildDebugRecord(base UsageRecord, reqBody, respBody []byte, maxBodyBytes int64, errMsg string) *DebugRecord {
	req, reqTrunc := capDebugBody(reqBody, maxBodyBytes)
	resp, respTrunc := capDebugBody(respBody, maxBodyBytes)
	createdAt := base.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	return &DebugRecord{
		RequestID:         base.RequestID,
		CreatedAt:         createdAt,
		Endpoint:          base.Endpoint,
		ProviderID:        base.ProviderID,
		ProviderKind:      base.ProviderKind,
		LogicalModel:      base.LogicalModel,
		UpstreamModel:     base.UpstreamModel,
		AccountID:         base.AccountID,
		APIKeyID:          base.APIKeyID,
		Stream:            base.Stream,
		StatusCode:        base.StatusCode,
		Error:             errMsg,
		RequestBody:       req,
		ResponseBody:      resp,
		RequestTruncated:  reqTrunc,
		ResponseTruncated: respTrunc,
	}
}

// SubmitDebugFailure builds and enqueues a debug record for a failed request.
func SubmitDebugFailure(recorder *DebugRecorder, base UsageRecord, reqBody, respBody []byte, errMsg string) {
	if recorder == nil {
		return
	}
	maxBytes := recorder.MaxBodyBytes()
	recorder.Submit(BuildDebugRecord(base, reqBody, respBody, maxBytes, errMsg))
}
