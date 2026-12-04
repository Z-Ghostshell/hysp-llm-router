package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/alerts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/api"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/database"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/pricing"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voicerecon"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	configPath := flag.String("config", os.Getenv("HYSP_LLM_ROUTER_CONFIG"), "path to YAML config")
	flag.Parse()
	if strings.TrimSpace(*configPath) == "" {
		slog.Error("missing -config or HYSP_LLM_ROUTER_CONFIG")
		os.Exit(2)
	}

	cfg, idx, err := config.Load(*configPath)
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	logQuotaGroups(idx.Quotas)

	// Identifies this instance in persisted rows and to peers.
	hostname, _ := os.Hostname()

	client := api.NewDefaultClient()
	eng := router.NewEngine(cfg, idx, client)

	ctx := context.Background()
	var pool *pgxpool.Pool
	if cfg.NeedsDatabase() {
		dsn := cfg.DatabaseDSN()
		if dsn == "" {
			slog.Error("database enabled but DSN env is empty", "dsn_env", cfg.Database.DSNEnv)
			os.Exit(1)
		}
		pool, err = database.ConnectPool(ctx, dsn)
		if err != nil {
			slog.Error("database pool", "error", err)
			os.Exit(1)
		}
		defer pool.Close()
	}

	var usageRec *usage.Recorder
	if cfg.UsageTracking.Enabled {
		rawMode, err := usage.ParseRawBodyMode(cfg.UsageTracking.RawBodyMode)
		if err != nil {
			slog.Error("usage tracking config", "error", err)
			os.Exit(1)
		}
		if pool == nil {
			slog.Error("usage tracking enabled but database pool is nil")
			os.Exit(1)
		}
		usageRec, err = usage.NewWithPool(ctx, pool, rawMode, false)
		if err != nil {
			slog.Error("usage recorder", "error", err)
			os.Exit(1)
		}
		defer usageRec.Close()
	}

	var debugRec *usage.DebugRecorder
	if cfg.UsageTracking.DebugCapture.Enabled {
		if pool == nil {
			slog.Error("debug capture enabled but database pool is nil")
			os.Exit(1)
		}
		debugRec, err = usage.NewDebugRecorderWithPool(
			ctx,
			pool,
			cfg.UsageTracking.DebugCapture.MaxBodyBytes,
			cfg.UsageTracking.DebugCapture.Retention,
			false,
		)
		if err != nil {
			slog.Error("debug recorder", "error", err)
			os.Exit(1)
		}
		defer debugRec.Close()
	}

	var acctStore *accounts.Store
	var keyStore *accounts.KeyStore
	var lastUsed *accounts.LastUsedBatcher
	var limiter *accounts.Limiter
	if cfg.AccountKeys.Enabled {
		if pool == nil {
			slog.Error("account_keys enabled but database pool is nil")
			os.Exit(1)
		}
		acctStore, err = accounts.NewStore(ctx, pool)
		if err != nil {
			slog.Error("accounts store", "error", err)
			os.Exit(1)
		}
		keyStore = accounts.NewKeyStore(acctStore)
		lastUsed = accounts.NewLastUsedBatcher(acctStore)
		limiter = accounts.NewLimiter(acctStore)
		limiterCtx, limiterCancel := context.WithCancel(ctx)
		defer limiterCancel()
		limiter.StartQuotaRefresh(limiterCtx)
	}

	var pricingStore *pricing.Store
	if pool != nil {
		pricingStore, err = pricing.NewStore(ctx, pool)
		if err != nil {
			slog.Error("pricing store", "error", err)
			os.Exit(1)
		}
	}

	// Voice registry: enabled when a database pool is available. Provider
	// workspaces (clone targets) are configured separately; an empty set simply
	// means clone/design return 503 until configured.
	var voiceStore *voices.Store
	if pool != nil {
		voiceStore, err = voices.NewStore(ctx, pool)
		if err != nil {
			slog.Error("voices store", "error", err)
			os.Exit(1)
		}
	}

	// Async clone reconciler: flips training → active/failed for vendors with
	// async training (ElevenLabs PVC, Fish) by polling the vendor.
	if voiceStore != nil {
		reconCtx, reconCancel := context.WithCancel(ctx)
		defer reconCancel()
		recon := voicerecon.New(voiceStore, idx, api.NewDefaultClient(), slog.Default(), 0)
		go recon.Run(reconCtx)
	}

	// Quota sampling: in-process telemetry for the shared upstream quotas.
	// Persistence is optional — with no pool the sampler still serves the live
	// snapshot, it just keeps no history.
	var quotaSampler *quotastats.Sampler
	if cfg.Observability.QuotaSampling.SamplingEnabled() {
		sampling := cfg.Observability.QuotaSampling
		var quotaRec *quotastats.Recorder
		if pool != nil {
			quotaRec, err = quotastats.NewRecorderWithPool(ctx, pool, sampling.EffectiveRetention())
			if err != nil {
				slog.Error("quota sample recorder", "error", err)
				os.Exit(1)
			}
			defer quotaRec.Close()
		} else {
			slog.Warn("quota sampling has no database; serving live snapshot only", "hint", "set database.dsn_env to keep history")
		}
		quotaSampler = quotastats.NewSampler(eng, quotaRec, quotastats.Options{
			InstanceID: cfg.InstanceID(hostname),
			Interval:   sampling.EffectiveInterval(),
			SkipIdle:   sampling.SkipIdleEnabled(),
		})
		samplerCtx, samplerCancel := context.WithCancel(ctx)
		defer samplerCancel()
		go quotaSampler.Run(samplerCtx)
	}

	// Cross-instance usage exchange: several routers share these upstream
	// accounts, so each one's windows have to include what the others spent.
	// With no enabled peer the manager is inert and the router limits exactly as
	// it did before.
	peerMgr := peersync.New(eng, peersync.Options{
		InstanceID: cfg.InstanceID(hostname),
		Peers:      cfg.Cluster.Peers,
		Broadcast:  cfg.Cluster.Broadcast,
		PeerKey:    cfg.PeerKey(),
		PeerKeys:   cfg.PeerKeys(),
		Logger:     slog.Default(),
	})
	if peerMgr.Enabled() {
		peerCtx, peerCancel := context.WithCancel(ctx)
		defer peerCancel()
		go peerMgr.Run(peerCtx)
	}

	// Built-in alerting over the same snapshots. It replaces an external rules
	// engine, so it must not be able to take the router down: a missing database
	// or webhook only costs history or delivery.
	var alertEval *alerts.Evaluator
	if quotaSampler != nil && cfg.Observability.Alerts.AlertsEnabled() {
		ac := cfg.Observability.Alerts
		var alertStore *alerts.Store
		if pool != nil {
			alertStore, err = alerts.NewStoreWithPool(ctx, pool, ac.EffectiveRetention())
			if err != nil {
				slog.Error("alert event store", "error", err)
				os.Exit(1)
			}
			defer alertStore.Close()
		}
		hook := alerts.NewWebhook(ctx, cfg.AlertWebhookURL(), slog.Default())
		defer hook.Close()
		if env := strings.TrimSpace(ac.WebhookURLEnv); env != "" && hook == nil {
			slog.Warn("alert webhook configured but its env is empty; alerts stay in the log and the database", "env", env)
		}
		alertEval = alerts.New(quotaSampler, peerMgr, alerts.Options{
			InstanceID: cfg.InstanceID(hostname),
			Interval:   ac.EffectiveInterval(),
			Thresholds: alerts.Thresholds{
				QuotaUtilization: ac.Thresholds.QuotaUtilization,
				QueueETA:         ac.Thresholds.QueueETA,
				PeerStaleness:    ac.Thresholds.PeerStaleness,
			},
			Store:  alertStore,
			Notify: hook.Notify,
			Logger: slog.Default(),
		})
		alertCtx, alertCancel := context.WithCancel(ctx)
		defer alertCancel()
		go alertEval.Run(alertCtx)
	}

	var videoTasks *videotask.Tracker
	if cfg.UsageTracking.Enabled && cfg.UsageTracking.VideoTasks.On() {
		if pool == nil {
			slog.Error("video task tracking enabled but database pool is nil")
			os.Exit(1)
		}
		videoStore, err := videotask.NewPostgres(ctx, pool)
		if err != nil {
			slog.Error("video task store", "error", err)
			os.Exit(1)
		}
		vt := cfg.UsageTracking.VideoTasks
		videoTasks = videotask.New(ctx, videoStore, func(callCtx context.Context, logical, provider, method, suffix string, body []byte) (int, []byte, error) {
			resp, err := eng.ForwardMiniMaxProvider(callCtx, logical, provider, method, suffix, body)
			if err != nil {
				return 0, nil, err
			}
			defer func() { _ = resp.Body.Close() }()
			respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			if err != nil {
				return resp.StatusCode, nil, err
			}
			return resp.StatusCode, respBody, nil
		}, videotask.Options{
			Interval:  vt.PollInterval,
			BatchSize: vt.BatchSize,
			MaxAge:    vt.MaxTrackAge,
			Logger:    slog.Default(),
		})
		defer videoTasks.Close()
	}

	srv := api.NewServer(cfg, idx, eng, slog.Default(), usageRec, debugRec, acctStore, keyStore, lastUsed, limiter, pricingStore, voiceStore)
	srv.AttachQuotaStats(quotaSampler)
	srv.AttachVideoTasks(videoTasks)
	srv.AttachPeerSync(peerMgr)
	srv.AttachAlerts(alertEval)

	httpMain := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("listening", "addr", cfg.Server.Listen)
		if err := httpMain.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "error", err)
			os.Exit(1)
		}
	}()

	if ml := strings.TrimSpace(cfg.Server.MetricsListen); ml != "" {
		metricsSrv := &http.Server{
			Addr:              ml,
			Handler:           api.MetricsHandler(),
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			slog.Info("metrics listening", "addr", ml)
			if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics server", "error", err)
				os.Exit(1)
			}
		}()
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()

	slog.Info("shutting down")
	srv.DrainRealtime()
	eng.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpMain.Shutdown(shutdownCtx)
}

// logQuotaGroups prints the quota grouping at startup. Merging two boundaries
// that are actually independent halves the available capacity without any
// error, so the grouping has to be reviewable by a human reading the logs.
func logQuotaGroups(groups []config.QuotaGroup) {
	shared := 0
	for _, g := range groups {
		if len(g.Members) > 1 {
			shared++
		}
	}
	slog.Info("quota groups", "total", len(groups), "shared", shared)
	for _, g := range groups {
		members := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			row := m.Section + "[" + m.ModelID + "]/" + m.Provider
			if m.Kind != "" {
				row += "/" + m.Kind
			}
			members = append(members, row)
		}
		slog.Info("quota group",
			"quota_key", g.Key,
			"explicit", g.Explicit,
			"defined", g.Defined,
			"max_rpm", g.MaxRPM,
			"max_tpm", g.MaxTPM,
			"max_concurrency", g.MaxConcurrency,
			"queue_capacity", g.QueueCapacity,
			"members", strings.Join(members, ", "),
		)
	}
}
