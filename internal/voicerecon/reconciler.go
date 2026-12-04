// Package voicerecon runs a background loop that reconciles the lifecycle status
// of asynchronously-trained voices (ElevenLabs PVC, Fish) by polling the vendor
// and flipping training → active/failed in the registry.
package voicerecon

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"
)

// Reconciler polls training voices and updates their status.
type Reconciler struct {
	store    *voices.Store
	idx      *config.Index
	client   *http.Client
	log      *slog.Logger
	interval time.Duration
	batch    int
	pollTO   time.Duration
}

// New builds a reconciler. interval<=0 defaults to 30s.
func New(store *voices.Store, idx *config.Index, client *http.Client, log *slog.Logger, interval time.Duration) *Reconciler {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if client == nil {
		client = http.DefaultClient
	}
	if log == nil {
		log = slog.Default()
	}
	return &Reconciler{
		store:    store,
		idx:      idx,
		client:   client,
		log:      log,
		interval: interval,
		batch:    50,
		pollTO:   20 * time.Second,
	}
}

// Run loops until ctx is cancelled, reconciling once per interval.
func (r *Reconciler) Run(ctx context.Context) {
	if r.store == nil {
		return
	}
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.reconcileOnce(ctx)
		}
	}
}

func (r *Reconciler) reconcileOnce(ctx context.Context) {
	training, err := r.store.ListByStatus(ctx, voices.StatusTraining, r.batch)
	if err != nil {
		r.log.Warn("voice reconcile list", "error", err)
		return
	}
	for _, v := range training {
		if ctx.Err() != nil {
			return
		}
		r.reconcileVoice(ctx, v)
	}
}

func (r *Reconciler) reconcileVoice(ctx context.Context, v voices.Voice) {
	vp, ok := upstream.VoiceProviderFor(v.Vendor)
	if !ok {
		return
	}
	ws, ok := r.idx.ProviderWorkspaces[v.ProviderWorkspaceID]
	if !ok {
		return
	}
	pollCtx, cancel := context.WithTimeout(ctx, r.pollTO)
	defer cancel()
	status, err := vp.PollStatus(pollCtx, r.client, ws.AsProvider(), ws.ResolvedWorkspaceID(), v.VendorVoiceID)
	if err != nil {
		r.log.Debug("voice reconcile poll", "voice_id", v.ID, "vendor", v.Vendor, "error", err)
		return
	}
	next := string(status)
	if next == string(upstream.VoiceStatusTraining) || next == v.Status {
		return // still training or unchanged
	}
	if err := r.store.SetStatus(ctx, v.ID, next); err != nil {
		r.log.Warn("voice reconcile update", "voice_id", v.ID, "error", err)
		return
	}
	r.log.Info("voice reconciled", "voice_id", v.ID, "vendor", v.Vendor, "status", next)
}
