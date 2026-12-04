package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Webhook posts transitions to an external endpoint (Slack-compatible services,
// an internal bot, whatever the operator has). It is deliberately not a
// dependency: alerts are already in the log and in Postgres, so a webhook that
// is down or slow costs nothing but its own deliveries.
type Webhook struct {
	url    string
	client *http.Client
	log    *slog.Logger

	ch      chan Event
	dropped atomic.Int64
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

const (
	webhookChanCap = 128
	webhookTimeout = 5 * time.Second
)

// NewWebhook starts a delivery worker. A blank url returns nil, which callers
// pass straight to Options.Notify as "no webhook".
func NewWebhook(parent context.Context, url string, log *slog.Logger) *Webhook {
	if url == "" {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(parent)
	w := &Webhook{
		url:    url,
		client: &http.Client{Timeout: webhookTimeout},
		log:    log,
		ch:     make(chan Event, webhookChanCap),
		cancel: cancel,
	}
	w.wg.Add(1)
	go w.run(ctx)
	return w
}

// Notify queues a transition for delivery. Safe on a nil Webhook, so it can be
// wired unconditionally.
func (w *Webhook) Notify(ev Event) {
	if w == nil {
		return
	}
	select {
	case w.ch <- ev:
	default:
		w.dropped.Add(1)
		w.log.Warn("alert webhook queue full; dropping notification",
			"rule", ev.RuleID, "subject", ev.Subject, "dropped_total", w.dropped.Load())
	}
}

// Close stops the delivery worker.
func (w *Webhook) Close() {
	if w == nil {
		return
	}
	w.cancel()
	w.wg.Wait()
}

func (w *Webhook) run(ctx context.Context) {
	defer w.wg.Done()
	for {
		select {
		case ev := <-w.ch:
			w.post(ctx, ev)
		case <-ctx.Done():
			return
		}
	}
}

func (w *Webhook) post(ctx context.Context, ev Event) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, w.url, bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("alert webhook delivery failed", "error", err, "rule", ev.RuleID)
		}
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		w.log.Warn("alert webhook rejected the notification",
			"status", resp.StatusCode, "rule", ev.RuleID, "subject", ev.Subject)
	}
}
