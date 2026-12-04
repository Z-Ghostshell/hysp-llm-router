package videotask

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS llm_video_tasks (
  id                    BIGSERIAL PRIMARY KEY,
  request_id            TEXT NOT NULL DEFAULT '',
  task_id               TEXT NOT NULL,
  provider_id           TEXT NOT NULL DEFAULT '',
  provider_kind         TEXT NOT NULL DEFAULT '',
  logical_model         TEXT NOT NULL DEFAULT '',
  upstream_model        TEXT NOT NULL DEFAULT '',
  account_id            TEXT NOT NULL DEFAULT '',
  api_key_id            BIGINT,
  mode                  TEXT NOT NULL DEFAULT '',
  resolution            TEXT NOT NULL DEFAULT '',
  quality               TEXT NOT NULL DEFAULT '',
  duration_s            BIGINT NOT NULL DEFAULT 0,
  ratio                 TEXT NOT NULL DEFAULT '',
  prompt_chars          INT NOT NULL DEFAULT 0,
  ref_image_count       INT NOT NULL DEFAULT 0,
  ref_video_count       INT NOT NULL DEFAULT 0,
  ref_audio_count       INT NOT NULL DEFAULT 0,
  has_first_frame       BOOLEAN NOT NULL DEFAULT FALSE,
  has_last_frame        BOOLEAN NOT NULL DEFAULT FALSE,
  created_at            TIMESTAMPTZ NOT NULL,
  create_ms             BIGINT NOT NULL DEFAULT 0,
  create_retries        INT NOT NULL DEFAULT 0,
  router_queue_wait_ms  BIGINT NOT NULL DEFAULT 0,
  upstream_headers_ms   BIGINT NOT NULL DEFAULT 0,
  queue_ahead_at_submit INT,
  status                TEXT NOT NULL,
  upstream_enqueued_at  TIMESTAMPTZ,
  upstream_started_at   TIMESTAMPTZ,
  upstream_finished_at  TIMESTAMPTZ,
  observed_processing_at TIMESTAMPTZ,
  observed_terminal_at  TIMESTAMPTZ,
  queue_wait_ms         BIGINT,
  run_ms                BIGINT,
  e2e_ms                BIGINT,
  timing_source         TEXT NOT NULL DEFAULT '',
  file_id               TEXT NOT NULL DEFAULT '',
  video_width           INT,
  video_height          INT,
  output_frames         INT,
  output_seconds        DOUBLE PRECISION,
  gpu_exec_ms           BIGINT,
  prepare_ms            BIGINT,
  cold_start            BOOLEAN,
  peak_vram             JSONB,
  error_message         TEXT NOT NULL DEFAULT '',
  metrics_json          JSONB,
  next_poll_at          TIMESTAMPTZ,
  last_polled_at        TIMESTAMPTZ,
  poll_count            INT NOT NULL DEFAULT 0,
  poll_errors           INT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_video_tasks_provider_task ON llm_video_tasks (provider_id, task_id);
CREATE INDEX IF NOT EXISTS idx_llm_video_tasks_due ON llm_video_tasks (status, next_poll_at);
CREATE INDEX IF NOT EXISTS idx_llm_video_tasks_created ON llm_video_tasks (created_at);
`

const taskSelect = `id, request_id, task_id, provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id, mode, resolution, quality, duration_s, ratio, prompt_chars,
  ref_image_count, ref_video_count, ref_audio_count, has_first_frame, has_last_frame,
  created_at, create_ms, create_retries, router_queue_wait_ms, upstream_headers_ms, queue_ahead_at_submit,
  status, upstream_enqueued_at, upstream_started_at, upstream_finished_at, observed_processing_at, observed_terminal_at,
  queue_wait_ms, run_ms, e2e_ms, timing_source, file_id, video_width, video_height, output_frames, output_seconds,
  gpu_exec_ms, prepare_ms, cold_start, peak_vram, error_message, metrics_json, next_poll_at, last_polled_at,
  poll_count, poll_errors`

const insertSQL = `
INSERT INTO llm_video_tasks (
  request_id, task_id, provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id, mode, resolution, quality, duration_s, ratio, prompt_chars,
  ref_image_count, ref_video_count, ref_audio_count, has_first_frame, has_last_frame,
  created_at, create_ms, create_retries, router_queue_wait_ms, upstream_headers_ms, queue_ahead_at_submit,
  status, next_poll_at, poll_count, poll_errors
) VALUES (
  $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29
) ON CONFLICT (provider_id, task_id) DO NOTHING`

const saveSQL = `
UPDATE llm_video_tasks SET
  status = $2,
  upstream_enqueued_at = $3,
  upstream_started_at = $4,
  upstream_finished_at = $5,
  observed_processing_at = $6,
  observed_terminal_at = $7,
  queue_wait_ms = $8,
  run_ms = $9,
  e2e_ms = $10,
  timing_source = $11,
  file_id = $12,
  video_width = $13,
  video_height = $14,
  output_frames = $15,
  output_seconds = $16,
  gpu_exec_ms = $17,
  prepare_ms = $18,
  cold_start = $19,
  peak_vram = $20,
  error_message = $21,
  metrics_json = $22,
  next_poll_at = $23,
  last_polled_at = $24,
  poll_count = $25,
  poll_errors = $26
WHERE id = $1 AND status IN ('Queueing', 'Processing')`

// Postgres persists tasks in llm_video_tasks.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(ctx context.Context, pool *pgxpool.Pool) (*Postgres, error) {
	if pool == nil {
		return nil, fmt.Errorf("video task store: nil pool")
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		return nil, fmt.Errorf("video task schema: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) InsertIgnore(ctx context.Context, tasks []Task) error {
	if len(tasks) == 0 {
		return nil
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, task := range tasks {
		if strings.TrimSpace(task.TaskID) == "" {
			continue
		}
		if task.CreatedAt.IsZero() {
			task.CreatedAt = time.Now()
		}
		if task.Status == "" {
			task.Status = StatusQueueing
		}
		if task.NextPollAt.IsZero() {
			task.NextPollAt = task.CreatedAt
		}
		if _, err := tx.Exec(ctx, insertSQL, insertArgs(task)...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func insertArgs(task Task) []any {
	return []any{
		task.RequestID,
		task.TaskID,
		task.ProviderID,
		task.ProviderKind,
		task.LogicalModel,
		task.UpstreamModel,
		task.AccountID,
		nullKey(task.APIKeyID),
		task.Mode,
		task.Resolution,
		task.Quality,
		task.DurationS,
		task.Ratio,
		task.PromptChars,
		task.RefImageCount,
		task.RefVideoCount,
		task.RefAudioCount,
		task.HasFirstFrame,
		task.HasLastFrame,
		task.CreatedAt,
		task.CreateMs,
		task.CreateRetries,
		task.RouterQueueWaitMs,
		task.UpstreamHeadersMs,
		task.QueueAheadAtSubmit,
		task.Status,
		task.NextPollAt,
		task.PollCount,
		task.PollErrors,
	}
}

func (p *Postgres) ClaimDue(ctx context.Context, now time.Time, limit int, leaseUntil time.Time) ([]Task, error) {
	if limit <= 0 {
		return nil, nil
	}
	q := `
WITH due AS (
  SELECT id FROM llm_video_tasks
  WHERE status IN ('Queueing', 'Processing') AND next_poll_at <= $1
  ORDER BY next_poll_at
  LIMIT $2
  FOR UPDATE SKIP LOCKED
)
UPDATE llm_video_tasks AS t
SET next_poll_at = $3
FROM due
WHERE t.id = due.id
RETURNING ` + aliasSelect("t")
	rows, err := p.pool.Query(ctx, q, now, limit, leaseUntil)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectTasks(rows)
}

func (p *Postgres) Save(ctx context.Context, tasks []Task) error {
	if len(tasks) == 0 {
		return nil
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, task := range tasks {
		if _, err := tx.Exec(ctx, saveSQL, saveArgs(task)...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func saveArgs(task Task) []any {
	var next any
	if !task.NextPollAt.IsZero() {
		next = task.NextPollAt
	}
	return []any{
		task.ID,
		task.Status,
		task.UpstreamEnqueuedAt,
		task.UpstreamStartedAt,
		task.UpstreamFinishedAt,
		task.ObservedProcessingAt,
		task.ObservedTerminalAt,
		task.QueueWaitMs,
		task.RunMs,
		task.E2EMs,
		task.TimingSource,
		task.FileID,
		task.VideoWidth,
		task.VideoHeight,
		task.OutputFrames,
		task.OutputSeconds,
		task.GPUExecMs,
		task.PrepareMs,
		task.ColdStart,
		nullJSON(task.PeakVRAM),
		task.ErrorMessage,
		nullJSON(task.MetricsJSON),
		next,
		task.LastPolledAt,
		task.PollCount,
		task.PollErrors,
	}
}

func (p *Postgres) MarkCancelled(ctx context.Context, providerID, taskID string, at time.Time) (int64, error) {
	q := `
UPDATE llm_video_tasks SET
  status = 'Cancelled',
  observed_terminal_at = $1,
  timing_source = 'observed',
  queue_wait_ms = CASE
    WHEN observed_processing_at IS NOT NULL THEN GREATEST(0, (EXTRACT(EPOCH FROM (observed_processing_at - created_at)) * 1000)::bigint)
    ELSE queue_wait_ms END,
  run_ms = CASE
    WHEN observed_processing_at IS NOT NULL THEN GREATEST(0, (EXTRACT(EPOCH FROM ($1::timestamptz - observed_processing_at)) * 1000)::bigint)
    ELSE run_ms END,
  e2e_ms = create_ms + GREATEST(0, (EXTRACT(EPOCH FROM ($1::timestamptz - created_at)) * 1000)::bigint)
WHERE task_id = $2 AND status IN ('Queueing', 'Processing')`
	args := []any{at, taskID}
	if strings.TrimSpace(providerID) != "" {
		q += ` AND provider_id = $3`
		args = append(args, providerID)
	}
	tag, err := p.pool.Exec(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (p *Postgres) List(ctx context.Context, f ListFilter) (ListPage, error) {
	where, args := f.clause(true, true)
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM llm_video_tasks`+where, args...).Scan(&total); err != nil {
		return ListPage{}, err
	}
	args = append(args, limit, offset)
	n := len(args)
	q := `SELECT ` + taskSelect + ` FROM llm_video_tasks` + where + fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, n-1, n)
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return ListPage{}, err
	}
	defer rows.Close()
	tasks, err := collectTasks(rows)
	if err != nil {
		return ListPage{}, err
	}
	if tasks == nil {
		tasks = []Task{}
	}
	return ListPage{Tasks: tasks, Total: total}, nil
}

func (p *Postgres) Summary(ctx context.Context, f ListFilter, groupBy string) (Summary, error) {
	out := Summary{Counts: map[string]int64{}}
	where, args := f.clause(true, true)
	rows, err := p.pool.Query(ctx, `SELECT status, count(*) FROM llm_video_tasks`+where+` GROUP BY status`, args...)
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return Summary{}, err
		}
		out.Counts[status] = n
	}
	if err := rows.Err(); err != nil {
		return Summary{}, err
	}
	rows.Close()

	statsWhere, statsArgs := f.clause(true, true)
	if err := p.scanStats(ctx, &out.QueueWait, &out.Run, &out.E2E, &out.GPUExec, &out.ColdStartRate, statsWhere, statsArgs); err != nil {
		return Summary{}, err
	}

	liveWhere, liveArgs := f.clause(false, false)
	liveWhere = andStatus(liveWhere, "status IN ('Queueing', 'Processing')")
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM llm_video_tasks`+liveWhere, liveArgs...).Scan(&out.OpenCount); err != nil {
		return Summary{}, err
	}
	queueWhere := andStatus(f.mustClause(false, false), "status = 'Queueing'")
	var oldest *int64
	err = p.pool.QueryRow(ctx, `
SELECT (EXTRACT(EPOCH FROM (now() - COALESCE(upstream_enqueued_at, created_at))) * 1000)::bigint
FROM llm_video_tasks`+queueWhere+`
ORDER BY COALESCE(upstream_enqueued_at, created_at)
LIMIT 1`, f.liveArgs()...).Scan(&oldest)
	if err != nil && err != pgx.ErrNoRows {
		return Summary{}, err
	}
	out.OldestQueueWaitMs = oldest

	col, ok := groupColumn(groupBy)
	if !ok {
		return out, nil
	}
	groups, err := p.groupStats(ctx, col, where, args)
	if err != nil {
		return Summary{}, err
	}
	out.Groups = groups
	return out, nil
}

func (p *Postgres) OpenCount(ctx context.Context) (int64, error) {
	var n int64
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM llm_video_tasks WHERE status IN ('Queueing', 'Processing')`).Scan(&n)
	return n, err
}

func (p *Postgres) scanStats(ctx context.Context, queue, run, e2e, gpu *DurationStats, cold **float64, where string, args []any) error {
	const sel = `
SELECT
  avg(queue_wait_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY queue_wait_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY queue_wait_ms), max(queue_wait_ms)::float8, count(queue_wait_ms),
  avg(run_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY run_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY run_ms), max(run_ms)::float8, count(run_ms),
  avg(e2e_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY e2e_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY e2e_ms), max(e2e_ms)::float8, count(e2e_ms),
  avg(gpu_exec_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY gpu_exec_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY gpu_exec_ms), max(gpu_exec_ms)::float8, count(gpu_exec_ms),
  avg(CASE WHEN cold_start THEN 1.0 WHEN cold_start IS NOT NULL THEN 0.0 END)::float8
FROM llm_video_tasks`
	row := p.pool.QueryRow(ctx, sel+where, args...)
	return scanStatRow(row, queue, run, e2e, gpu, cold)
}

func (p *Postgres) groupStats(ctx context.Context, col, where string, args []any) ([]SummaryGroup, error) {
	q := fmt.Sprintf(`
SELECT %s,
  count(*) FILTER (WHERE status = 'Queueing'),
  count(*) FILTER (WHERE status = 'Processing'),
  count(*) FILTER (WHERE status = 'Success'),
  count(*) FILTER (WHERE status = 'Fail'),
  count(*) FILTER (WHERE status = 'Cancelled'),
  count(*) FILTER (WHERE status = 'Lost'),
  avg(queue_wait_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY queue_wait_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY queue_wait_ms), max(queue_wait_ms)::float8, count(queue_wait_ms),
  avg(run_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY run_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY run_ms), max(run_ms)::float8, count(run_ms),
  avg(e2e_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY e2e_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY e2e_ms), max(e2e_ms)::float8, count(e2e_ms),
  avg(gpu_exec_ms)::float8, percentile_cont(0.5) WITHIN GROUP (ORDER BY gpu_exec_ms),
  percentile_cont(0.95) WITHIN GROUP (ORDER BY gpu_exec_ms), max(gpu_exec_ms)::float8, count(gpu_exec_ms),
  avg(CASE WHEN cold_start THEN 1.0 WHEN cold_start IS NOT NULL THEN 0.0 END)::float8
FROM llm_video_tasks%s
GROUP BY %s
ORDER BY %s`, col, where, col, col)
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SummaryGroup
	for rows.Next() {
		var g SummaryGroup
		g.Counts = map[string]int64{}
		var queueing, processing, success, fail, cancelled, lost int64
		if err := rows.Scan(
			&g.Key,
			&queueing, &processing, &success, &fail, &cancelled, &lost,
			&g.QueueWait.Avg, &g.QueueWait.P50, &g.QueueWait.P95, &g.QueueWait.Max, &g.QueueWait.N,
			&g.Run.Avg, &g.Run.P50, &g.Run.P95, &g.Run.Max, &g.Run.N,
			&g.E2E.Avg, &g.E2E.P50, &g.E2E.P95, &g.E2E.Max, &g.E2E.N,
			&g.GPUExec.Avg, &g.GPUExec.P50, &g.GPUExec.P95, &g.GPUExec.Max, &g.GPUExec.N,
			&g.ColdStartRate,
		); err != nil {
			return nil, err
		}
		putCount(g.Counts, StatusQueueing, queueing)
		putCount(g.Counts, StatusProcessing, processing)
		putCount(g.Counts, StatusSuccess, success)
		putCount(g.Counts, StatusFail, fail)
		putCount(g.Counts, StatusCancelled, cancelled)
		putCount(g.Counts, StatusLost, lost)
		out = append(out, g)
	}
	return out, rows.Err()
}

func scanStatRow(row pgx.Row, queue, run, e2e, gpu *DurationStats, cold **float64) error {
	var rate *float64
	if err := row.Scan(
		&queue.Avg, &queue.P50, &queue.P95, &queue.Max, &queue.N,
		&run.Avg, &run.P50, &run.P95, &run.Max, &run.N,
		&e2e.Avg, &e2e.P50, &e2e.P95, &e2e.Max, &e2e.N,
		&gpu.Avg, &gpu.P50, &gpu.P95, &gpu.Max, &gpu.N,
		&rate,
	); err != nil {
		return err
	}
	*cold = rate
	return nil
}

func aliasSelect(alias string) string {
	parts := strings.Split(taskSelect, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, alias+"."+part)
	}
	return strings.Join(out, ", ")
}

func putCount(m map[string]int64, status string, n int64) {
	if n > 0 {
		m[status] = n
	}
}

func groupColumn(groupBy string) (string, bool) {
	switch groupBy {
	case "model":
		return "COALESCE(logical_model, '')", true
	case "mode":
		return "COALESCE(mode, '')", true
	case "resolution":
		return "COALESCE(resolution, '')", true
	case "quality":
		return "COALESCE(quality, '')", true
	default:
		return "", false
	}
}

func (f ListFilter) clause(includeTime, includeStatus bool) (string, []any) {
	var b strings.Builder
	args := []any{}
	add := func(expr string, val any) {
		args = append(args, val)
		if len(args) == 1 {
			b.WriteString(" WHERE ")
		} else {
			b.WriteString(" AND ")
		}
		fmt.Fprintf(&b, expr, len(args))
	}
	if includeTime && !f.From.IsZero() {
		add("created_at >= $%d", f.From)
	}
	if includeTime && !f.To.IsZero() {
		add("created_at < $%d", f.To)
	}
	if f.Model != "" {
		add("logical_model = $%d", f.Model)
	}
	if f.Provider != "" {
		add("provider_id = $%d", f.Provider)
	}
	if f.Mode != "" {
		add("mode = $%d", f.Mode)
	}
	if f.AccountID != "" {
		add("account_id = $%d", f.AccountID)
	}
	if includeStatus && f.Status != "" {
		add("status = $%d", f.Status)
	}
	return b.String(), args
}

func (f ListFilter) mustClause(includeTime, includeStatus bool) string {
	s, _ := f.clause(includeTime, includeStatus)
	return s
}

func (f ListFilter) liveArgs() []any {
	_, args := f.clause(false, false)
	return args
}

func andStatus(where, statusExpr string) string {
	if where == "" {
		return " WHERE " + statusExpr
	}
	return where + " AND " + statusExpr
}

func collectTasks(rows pgx.Rows) ([]Task, error) {
	var out []Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	var apiKey *int64
	var nextPoll *time.Time
	var peak, metrics []byte
	err := row.Scan(
		&t.ID, &t.RequestID, &t.TaskID, &t.ProviderID, &t.ProviderKind, &t.LogicalModel, &t.UpstreamModel,
		&t.AccountID, &apiKey, &t.Mode, &t.Resolution, &t.Quality, &t.DurationS, &t.Ratio, &t.PromptChars,
		&t.RefImageCount, &t.RefVideoCount, &t.RefAudioCount, &t.HasFirstFrame, &t.HasLastFrame,
		&t.CreatedAt, &t.CreateMs, &t.CreateRetries, &t.RouterQueueWaitMs, &t.UpstreamHeadersMs, &t.QueueAheadAtSubmit,
		&t.Status, &t.UpstreamEnqueuedAt, &t.UpstreamStartedAt, &t.UpstreamFinishedAt, &t.ObservedProcessingAt, &t.ObservedTerminalAt,
		&t.QueueWaitMs, &t.RunMs, &t.E2EMs, &t.TimingSource, &t.FileID, &t.VideoWidth, &t.VideoHeight, &t.OutputFrames, &t.OutputSeconds,
		&t.GPUExecMs, &t.PrepareMs, &t.ColdStart, &peak, &t.ErrorMessage, &metrics, &nextPoll, &t.LastPolledAt,
		&t.PollCount, &t.PollErrors,
	)
	if err != nil {
		return Task{}, err
	}
	if apiKey != nil {
		t.APIKeyID = *apiKey
	}
	if nextPoll != nil {
		t.NextPollAt = *nextPoll
	}
	if len(peak) > 0 {
		t.PeakVRAM = peak
	}
	if len(metrics) > 0 {
		t.MetricsJSON = metrics
	}
	return t, nil
}

func nullKey(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return raw
}
