package videotask

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

var errDisabled = errors.New("video task tracking disabled")

const (
	registerCap        = 1024
	insertBatch        = 200
	insertDelay        = 500 * time.Millisecond
	batchChunk         = 100
	singleCap          = 20
	singleConcurrency  = 2
	batchBlockFor      = 10 * time.Minute
	backoffCap         = 5 * time.Minute
	defaultPollEvery   = 30 * time.Second
	defaultMaxTrackAge = 24 * time.Hour
)

// UpstreamFetch performs one MiniMax request against the provider that created the task.
// A transport failure returns a non-nil error. status is the HTTP status, or 0 when err is set.
type UpstreamFetch func(ctx context.Context, logical, provider, method, suffix string, body []byte) (status int, resp []byte, err error)

// Options tunes the tracker. Zero values use the defaults.
type Options struct {
	Interval  time.Duration
	BatchSize int
	MaxAge    time.Duration
	Logger    *slog.Logger
}

// Tracker records creates and polls h3-api until each task finishes.
type Tracker struct {
	store    Store
	fetch    UpstreamFetch
	interval time.Duration
	batch    int
	maxAge   time.Duration
	log      *slog.Logger

	ch       chan Task
	cancelMu sync.Mutex
	pending  map[string]time.Time
	blocked  map[string]time.Time

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func New(parent context.Context, store Store, fetch UpstreamFetch, opt Options) *Tracker {
	if opt.Interval <= 0 {
		opt.Interval = defaultPollEvery
	}
	if opt.BatchSize <= 0 {
		opt.BatchSize = batchChunk
	}
	if opt.MaxAge <= 0 {
		opt.MaxAge = defaultMaxTrackAge
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(parent)
	t := &Tracker{
		store:    store,
		fetch:    fetch,
		interval: opt.Interval,
		batch:    opt.BatchSize,
		maxAge:   opt.MaxAge,
		log:      opt.Logger,
		ch:       make(chan Task, registerCap),
		pending:  map[string]time.Time{},
		blocked:  map[string]time.Time{},
		cancel:   cancel,
	}
	t.wg.Add(1)
	go t.run(ctx)
	return t
}

// Register enqueues a task for persistence. It does not block. A full buffer drops the task.
func (t *Tracker) Register(task Task) {
	if t == nil {
		return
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
	select {
	case t.ch <- task:
	default:
		tasksDropped.Inc()
	}
}

// MarkCancelled records a router DELETE. A cancel that wins the race with Register
// is applied when the row is inserted.
func (t *Tracker) MarkCancelled(providerID, taskID string) {
	if t == nil || taskID == "" {
		return
	}
	at := time.Now()
	t.cancelMu.Lock()
	defer t.cancelMu.Unlock()
	t.pending[cancelKey(providerID, taskID)] = at
	if providerID != "" {
		t.pending[cancelKey("", taskID)] = at
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	n, err := t.store.MarkCancelled(ctx, providerID, taskID, at)
	if err != nil {
		t.log.Warn("video task cancel", "task_id", taskID, "provider", providerID, "error", err)
		return
	}
	if n > 0 {
		delete(t.pending, cancelKey(providerID, taskID))
		delete(t.pending, cancelKey("", taskID))
	}
}

// Close stops polling and flushes queued registers.
func (t *Tracker) Close() {
	if t == nil {
		return
	}
	t.cancel()
	t.wg.Wait()
}

// List returns a page of tracked tasks.
func (t *Tracker) List(ctx context.Context, f ListFilter) (ListPage, error) {
	if t == nil || t.store == nil {
		return ListPage{}, errDisabled
	}
	return t.store.List(ctx, f)
}

// Summary aggregates durations and the live backlog.
func (t *Tracker) Summary(ctx context.Context, f ListFilter, groupBy string) (Summary, error) {
	if t == nil || t.store == nil {
		return Summary{}, errDisabled
	}
	return t.store.Summary(ctx, f, groupBy)
}

// Poll runs one claim-and-query cycle. Tests call it directly.
func (t *Tracker) Poll(ctx context.Context) {
	if t == nil {
		return
	}
	t.poll(ctx)
}

func (t *Tracker) run(ctx context.Context) {
	defer t.wg.Done()
	poll := time.NewTicker(t.interval)
	flushTick := time.NewTicker(insertDelay)
	defer poll.Stop()
	defer flushTick.Stop()
	var pending []Task
	flush := func() {
		if len(pending) == 0 {
			return
		}
		batch := pending
		pending = nil
		t.insert(ctx, batch)
	}
	for {
		select {
		case task := <-t.ch:
			pending = append(pending, task)
			if len(pending) >= insertBatch {
				flush()
			}
		case <-flushTick.C:
			flush()
		case <-poll.C:
			flush()
			t.poll(ctx)
		case <-ctx.Done():
			for {
				select {
				case task := <-t.ch:
					pending = append(pending, task)
				default:
					shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					t.insert(shutdown, pending)
					cancel()
					return
				}
			}
		}
	}
}

func (t *Tracker) insert(ctx context.Context, tasks []Task) {
	if len(tasks) == 0 {
		return
	}
	now := time.Now()
	t.cancelMu.Lock()
	defer t.cancelMu.Unlock()
	for key, at := range t.pending {
		if now.Sub(at) > t.maxAge {
			delete(t.pending, key)
		}
	}
	for i := range tasks {
		if at, ok := t.takePendingLocked(tasks[i]); ok {
			tasks[i] = CancelStamp(tasks[i], at)
		}
	}
	if err := t.store.InsertIgnore(ctx, tasks); err != nil {
		t.log.Warn("video task insert", "error", err, "batch_size", len(tasks))
	}
}

func (t *Tracker) takePendingLocked(task Task) (time.Time, bool) {
	if at, ok := t.pending[cancelKey(task.ProviderID, task.TaskID)]; ok {
		delete(t.pending, cancelKey(task.ProviderID, task.TaskID))
		delete(t.pending, cancelKey("", task.TaskID))
		return at, true
	}
	if at, ok := t.pending[cancelKey("", task.TaskID)]; ok {
		delete(t.pending, cancelKey("", task.TaskID))
		return at, true
	}
	return time.Time{}, false
}

func cancelKey(provider, taskID string) string {
	return provider + "\x00" + taskID
}

func (t *Tracker) poll(ctx context.Context) {
	now := time.Now()
	lease := now.Add(2 * t.interval)
	claimed, err := t.store.ClaimDue(ctx, now, t.batch, lease)
	if err != nil {
		t.log.Warn("video task claim", "error", err)
		return
	}
	var updates []Task
	groups := map[groupKey][]Task{}
	var order []groupKey
	for _, task := range claimed {
		if t.maxAge > 0 && now.Sub(task.CreatedAt) > t.maxAge {
			lost := MarkLost(task, now, "tracked past max age")
			observeTerminal(lost)
			updates = append(updates, lost)
			continue
		}
		key := groupKey{provider: task.ProviderID, logical: task.LogicalModel}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], task)
	}
	for _, key := range order {
		updates = append(updates, t.pollGroup(ctx, key, groups[key], now)...)
	}
	if err := t.store.Save(ctx, updates); err != nil {
		t.log.Warn("video task save", "error", err, "batch_size", len(updates))
	}
	if n, err := t.store.OpenCount(ctx); err == nil {
		tasksTracked.Set(float64(n))
	}
}

type groupKey struct {
	provider string
	logical  string
}

func (t *Tracker) pollGroup(ctx context.Context, key groupKey, tasks []Task, now time.Time) []Task {
	if until, ok := t.blocked[key.provider]; ok && now.Before(until) {
		return t.pollSingles(ctx, key, tasks, now)
	}
	var out []Task
	single := false
	for _, chunk := range chunks(tasks, batchChunk) {
		if single {
			out = append(out, t.pollSingles(ctx, key, chunk, now)...)
			continue
		}
		body, err := json.Marshal(map[string]any{"task_ids": taskIDs(chunk)})
		if err != nil {
			out = append(out, t.failChunk(chunk, now)...)
			continue
		}
		status, resp, err := t.fetch(ctx, key.logical, key.provider, http.MethodPost, "v1/tasks/query", body)
		if err != nil || status == 0 || status >= 500 {
			pollsTotal.WithLabelValues("batch", "error").Inc()
			out = append(out, t.failChunk(chunk, now)...)
			continue
		}
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			pollsTotal.WithLabelValues("batch", "unsupported").Inc()
			t.blocked[key.provider] = now.Add(batchBlockFor)
			single = true
			out = append(out, t.pollSingles(ctx, key, chunk, now)...)
			continue
		}
		if status != http.StatusOK {
			pollsTotal.WithLabelValues("batch", "error").Inc()
			out = append(out, t.failChunk(chunk, now)...)
			continue
		}
		view, err := ParseBatch(resp)
		if err != nil {
			pollsTotal.WithLabelValues("batch", "error").Inc()
			out = append(out, t.failChunk(chunk, now)...)
			continue
		}
		pollsTotal.WithLabelValues("batch", "ok").Inc()
		out = append(out, t.applyBatch(chunk, view, now)...)
	}
	return out
}

func (t *Tracker) applyBatch(tasks []Task, view BatchView, now time.Time) []Task {
	out := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		if view.Missing[task.TaskID] {
			lost := MarkLost(task, now, "task missing upstream")
			observeTerminal(lost)
			out = append(out, lost)
			continue
		}
		snap, ok := view.ByID[task.TaskID]
		if !ok {
			out = append(out, Backoff(task, now, t.interval, backoffCap))
			continue
		}
		updated, terminal := ApplySnap(task, snap, now, t.interval)
		if terminal {
			observeTerminal(updated)
		}
		out = append(out, updated)
	}
	return out
}

func (t *Tracker) failChunk(tasks []Task, now time.Time) []Task {
	out := make([]Task, len(tasks))
	for i, task := range tasks {
		out[i] = Backoff(task, now, t.interval, backoffCap)
	}
	return out
}

func (t *Tracker) pollSingles(ctx context.Context, key groupKey, tasks []Task, now time.Time) []Task {
	out := make([]Task, 0, len(tasks))
	if len(tasks) > singleCap {
		for _, task := range tasks[singleCap:] {
			out = append(out, DeferPoll(task, now, t.interval))
		}
		tasks = tasks[:singleCap]
	}
	sem := make(chan struct{}, singleConcurrency)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		sem <- struct{}{}
		go func(task Task) {
			defer wg.Done()
			defer func() { <-sem }()
			updated := t.pollOne(ctx, key, task, now)
			mu.Lock()
			out = append(out, updated)
			mu.Unlock()
		}(task)
	}
	wg.Wait()
	return out
}

func (t *Tracker) pollOne(ctx context.Context, key groupKey, task Task, now time.Time) Task {
	status, body, err := t.fetch(ctx, key.logical, key.provider, http.MethodGet, "v2/query/video_generation/"+task.TaskID, nil)
	if err != nil || status == 0 || status >= 500 || status == http.StatusTooManyRequests {
		pollsTotal.WithLabelValues("single", "error").Inc()
		return Backoff(task, now, t.interval, backoffCap)
	}
	if status == http.StatusNotFound {
		pollsTotal.WithLabelValues("single", "missing").Inc()
		lost := MarkLost(task, now, "task missing upstream")
		observeTerminal(lost)
		return lost
	}
	if status != http.StatusOK {
		pollsTotal.WithLabelValues("single", "error").Inc()
		return Backoff(task, now, t.interval, backoffCap)
	}
	snap, err := ParseQuery(body)
	if err != nil || snap.Status == "" {
		pollsTotal.WithLabelValues("single", "error").Inc()
		return Backoff(task, now, t.interval, backoffCap)
	}
	pollsTotal.WithLabelValues("single", "ok").Inc()
	updated, terminal := ApplySnap(task, snap, now, t.interval)
	if terminal {
		observeTerminal(updated)
	}
	return updated
}

func taskIDs(tasks []Task) []string {
	out := make([]string, len(tasks))
	for i, task := range tasks {
		out[i] = task.TaskID
	}
	return out
}

func chunks(tasks []Task, size int) [][]Task {
	if size <= 0 || len(tasks) == 0 {
		return nil
	}
	var out [][]Task
	for len(tasks) > 0 {
		n := size
		if n > len(tasks) {
			n = len(tasks)
		}
		out = append(out, tasks[:n])
		tasks = tasks[n:]
	}
	return out
}
