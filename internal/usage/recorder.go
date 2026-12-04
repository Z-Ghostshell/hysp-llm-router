package usage

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	chanCap  = 2048
	maxBatch = 200
	maxDelay = 500 * time.Millisecond
)

var usageDropped = promauto.NewCounter(
	prometheus.CounterOpts{
		Name: "hysp_llm_router_usage_dropped_total",
		Help: "Usage records dropped because the recorder channel was full.",
	},
)

const createTableSQL = `
CREATE TABLE IF NOT EXISTS llm_usage_records (
  id             BIGSERIAL PRIMARY KEY,
  request_id     TEXT NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL,
  endpoint       TEXT NOT NULL,
  modality       TEXT NOT NULL DEFAULT 'lm',
  provider_id    TEXT,
  provider_kind  TEXT,
  logical_model  TEXT,
  upstream_model TEXT,
  stream         BOOLEAN,
  status_code    INT,
  success        BOOLEAN,
  queue_wait_ms  INT,
  upstream_headers_ms INT,
  ttfb_ms        INT,
  decode_ms      INT,
  total_ms       INT,
  input_tokens   INT,
  output_tokens  INT,
  cache_read_tokens INT,
  cache_write_tokens INT,
  reasoning_tokens INT,
  total_tokens   INT,
  unit_kind      TEXT,
  units          BIGINT,
  unit_secondary BIGINT,
  parser_version INT NOT NULL,
  usage_json     JSONB,
  raw_response_body TEXT
);
CREATE INDEX IF NOT EXISTS idx_llm_usage_created ON llm_usage_records (created_at);
CREATE INDEX IF NOT EXISTS idx_llm_usage_provider_model ON llm_usage_records (provider_id, upstream_model);
`

const migrateTableSQL = `
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS modality TEXT NOT NULL DEFAULT 'lm';
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS unit_kind TEXT;
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS units BIGINT;
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS unit_secondary BIGINT;
CREATE INDEX IF NOT EXISTS idx_llm_usage_modality_created ON llm_usage_records (modality, created_at);
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS account_id TEXT;
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS api_key_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_llm_usage_account_created ON llm_usage_records (account_id, created_at);
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS image_input_tokens INT;
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS image_cached_tokens INT;
ALTER TABLE llm_usage_records ADD COLUMN IF NOT EXISTS image_output_tokens INT;
`

// Recorder asynchronously persists usage records to Postgres.
type Recorder struct {
	ch          chan *UsageRecord
	pool        *pgxpool.Pool
	rawBodyMode RawBodyMode
	ownsPool    bool

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates a Recorder with its own pool (legacy helper for tests).
func New(parent context.Context, dsn string, rawBodyMode RawBodyMode) (*Recorder, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, fmt.Errorf("usage tracking DSN is empty")
	}
	pool, err := pgxpool.New(parent, dsn)
	if err != nil {
		return nil, fmt.Errorf("usage pgxpool: %w", err)
	}
	if err := pingWithRetry(parent, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("usage postgres ping: %w", err)
	}
	return NewWithPool(parent, pool, rawBodyMode, true)
}

// NewWithPool creates a Recorder using an existing pgxpool.
func NewWithPool(parent context.Context, pool *pgxpool.Pool, rawBodyMode RawBodyMode, ownsPool bool) (*Recorder, error) {
	if pool == nil {
		return nil, fmt.Errorf("usage recorder: nil pool")
	}
	if _, err := pool.Exec(parent, createTableSQL); err != nil {
		if ownsPool {
			pool.Close()
		}
		return nil, fmt.Errorf("usage create table: %w", err)
	}
	if _, err := pool.Exec(parent, migrateTableSQL); err != nil {
		if ownsPool {
			pool.Close()
		}
		return nil, fmt.Errorf("usage migrate table: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	r := &Recorder{
		ch:          make(chan *UsageRecord, chanCap),
		pool:        pool,
		rawBodyMode: rawBodyMode,
		ownsPool:    ownsPool,
		cancel:      cancel,
	}
	r.wg.Add(1)
	go r.run(ctx)
	return r, nil
}

const connectRetryMax = 30 * time.Second

func pingWithRetry(ctx context.Context, pool *pgxpool.Pool) error {
	deadline := time.Now().Add(connectRetryMax)
	var lastErr error
	for {
		lastErr = pool.Ping(ctx)
		if lastErr == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Submit enqueues a record without blocking.
func (r *Recorder) Submit(rec *UsageRecord) {
	if r == nil || rec == nil {
		return
	}
	select {
	case r.ch <- rec:
	default:
		usageDropped.Inc()
	}
}

// Close stops the worker and flushes pending records.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
	if r.ownsPool && r.pool != nil {
		r.pool.Close()
	}
}

func (r *Recorder) run(ctx context.Context) {
	defer r.wg.Done()
	batch := make([]*UsageRecord, 0, maxBatch)
	ticker := time.NewTicker(maxDelay)
	defer ticker.Stop()

	flush := func(flushCtx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := r.insertBatch(flushCtx, batch); err != nil {
			slog.Warn("usage flush failed", "error", err, "batch_size", len(batch))
		}
		batch = batch[:0]
	}

	for {
		select {
		case rec := <-r.ch:
			batch = append(batch, rec)
			if len(batch) >= maxBatch {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		case <-ctx.Done():
			// Drain remaining channel entries then final flush with fresh timeout.
			for {
				select {
				case rec := <-r.ch:
					batch = append(batch, rec)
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

func (r *Recorder) insertBatch(ctx context.Context, batch []*UsageRecord) error {
	if len(batch) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO llm_usage_records (
  request_id, created_at, endpoint, modality, provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id,
  stream, status_code, success, queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens,
  image_input_tokens, image_cached_tokens, image_output_tokens,
  unit_kind, units, unit_secondary,
  parser_version, usage_json, raw_response_body
) VALUES `)
	const colsPerRow = 33
	args := make([]any, 0, len(batch)*colsPerRow)
	for i, rec := range batch {
		if i > 0 {
			sb.WriteByte(',')
		}
		base := i * colsPerRow
		fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9, base+10,
			base+11, base+12, base+13, base+14, base+15, base+16, base+17, base+18, base+19, base+20,
			base+21, base+22, base+23, base+24, base+25, base+26, base+27, base+28, base+29, base+30,
			base+31, base+32, base+33)
		var usage any
		if len(rec.UsageJSON) > 0 {
			usage = rec.UsageJSON
		}
		var raw any
		if len(rec.RawResponseBody) > 0 {
			raw = string(rec.RawResponseBody)
		}
		modality := rec.Modality
		if modality == "" {
			modality = ModalityForEndpoint(rec.Endpoint)
		}
		unitKind := rec.UnitKind
		if unitKind == "" {
			unitKind = UnitKindForEndpoint(rec.Endpoint)
		}
		args = append(args,
			rec.RequestID,
			rec.CreatedAt,
			string(rec.Endpoint),
			string(modality),
			nullStr(rec.ProviderID),
			nullStr(rec.ProviderKind),
			nullStr(rec.LogicalModel),
			nullStr(rec.UpstreamModel),
			nullStr(rec.AccountID),
			nullKeyID(rec.APIKeyID),
			rec.Stream,
			rec.StatusCode,
			rec.Success,
			rec.QueueWaitMs,
			rec.UpstreamHeadersMs,
			rec.TTFBMs,
			rec.DecodeMs,
			rec.TotalMs,
			rec.InputTokens,
			rec.OutputTokens,
			rec.CacheReadTokens,
			rec.CacheWriteTokens,
			rec.ReasoningTokens,
			rec.TotalTokens,
			rec.ImageInputTokens,
			rec.ImageCachedTokens,
			rec.ImageOutputTokens,
			nullStr(string(unitKind)),
			rec.Units,
			rec.UnitSecondary,
			rec.ParserVersion,
			usage,
			raw,
		)
	}
	_, err := r.pool.Exec(ctx, sb.String(), args...)
	return err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullKeyID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}
