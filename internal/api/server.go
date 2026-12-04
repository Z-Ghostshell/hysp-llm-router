package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/alerts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/kvstore"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/pricing"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	requestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_requests_total",
			Help: "Total HTTP requests by path and status class.",
		},
		[]string{"path", "status"},
	)
)

// Server is the HTTP front door.
type Server struct {
	cfg          *config.Config
	idx          *config.Index
	engine       *router.Engine
	log          *slog.Logger
	rtRegistry   *realtimeRegistry
	usage        *usage.Recorder
	debug        *usage.DebugRecorder
	acctStore    *accounts.Store
	keyStore     *accounts.KeyStore
	lastUsed     *accounts.LastUsedBatcher
	limiter      *accounts.Limiter
	pricing      *pricing.Store
	bootstrapKV  kvstore.Store
	voices       *voices.Store
	voicePreview kvstore.Store
	httpClient   *http.Client
	quotaStats   *quotastats.Sampler
	peers        *peersync.Manager
	alerts       *alerts.Evaluator
	videoTasks   *videotask.Tracker
}

// AttachQuotaStats wires the quota sampler behind /v1/admin/quotas*. It is a
// setter rather than a NewServer parameter because sampling is optional and the
// constructor already carries every required dependency.
func (s *Server) AttachQuotaStats(sampler *quotastats.Sampler) {
	if s == nil {
		return
	}
	s.quotaStats = sampler
}

// AttachPeerSync wires the cross-instance usage exchange: the endpoint peers
// push to and the status behind /v1/admin/peers. Optional for the same reason as
// the sampler — a single-instance deployment federates with nobody.
func (s *Server) AttachPeerSync(mgr *peersync.Manager) {
	if s == nil {
		return
	}
	s.peers = mgr
}

// AttachAlerts wires the built-in evaluator behind /v1/admin/alerts. Optional:
// it reads the sampler's snapshot, so it exists only where sampling does.
// AttachVideoTasks wires active MiniMax H3 task tracking. Nil disables it.
func (s *Server) AttachVideoTasks(t *videotask.Tracker) {
	if s == nil {
		return
	}
	s.videoTasks = t
}

func (s *Server) AttachAlerts(ev *alerts.Evaluator) {
	if s == nil {
		return
	}
	s.alerts = ev
}

// NewServer constructs the API server.
func NewServer(
	cfg *config.Config,
	idx *config.Index,
	eng *router.Engine,
	log *slog.Logger,
	usageRec *usage.Recorder,
	debugRec *usage.DebugRecorder,
	acctStore *accounts.Store,
	keyStore *accounts.KeyStore,
	lastUsed *accounts.LastUsedBatcher,
	limiter *accounts.Limiter,
	pricingStore *pricing.Store,
	voiceStore *voices.Store,
) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		cfg: cfg, idx: idx, engine: eng, log: log, rtRegistry: newRealtimeRegistry(),
		usage: usageRec, debug: debugRec, acctStore: acctStore, keyStore: keyStore, lastUsed: lastUsed, limiter: limiter,
		pricing: pricingStore, bootstrapKV: kvstore.NewMemory(),
		voices: voiceStore, voicePreview: kvstore.NewMemory(), httpClient: NewDefaultClient(),
	}
}

// DrainRealtime cancels all active WebSocket Realtime sessions.
// Call during shutdown before closing the HTTP listener.
func (s *Server) DrainRealtime() {
	s.rtRegistry.drainAll()
}

// Router returns the configured http.Handler (Go 1.22+ ServeMux patterns).
func (s *Server) Router() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", MetricsHandler())
	mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /v1/models", s.handleModels)
	// Some clients (e.g. ONLYOFFICE endpoint checks) probe with HEAD; GET-only routes return 405 for HEAD.
	mux.HandleFunc("HEAD /v1/models", s.handleModelsHead)
	mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("POST /v1/responses", s.handleResponses)
	mux.HandleFunc("POST /v1/videos", s.handleVideosCreate)
	mux.HandleFunc("GET /v1/videos/{video_id}/content", s.handleVideosContent)
	mux.HandleFunc("GET /v1/videos/{video_id}", s.handleVideosRetrieve)
	mux.HandleFunc("POST /images", s.handleImages)
	// Canonical OpenAI path (same handler as `/images`; for SDK defaults).
	mux.HandleFunc("POST /v1/images/generations", s.handleImages)
	mux.HandleFunc("POST /images/edits", s.handleImagesEdits)
	mux.HandleFunc("POST /v1/images/edits", s.handleImagesEdits)
	// OpenAI /v1/audio/* (speech, transcriptions, voices).
	mux.HandleFunc("POST /v1/audio/speech", s.handleAudio)
	mux.HandleFunc("POST /v1/audio/transcriptions", s.handleAudioTranscriptions)
	// GET /v1/audio/voices:
	//   - ?model=<logical> → YAML / adapter speech catalog (Ghost TTS, dashboards)
	//   - no model + voices store → cloned/custom voice registry
	//   - no model + no store → handleAudioVoices (400 missing model)
	mux.HandleFunc("GET /v1/audio/voices", s.handleAudioVoicesOrRegistry)
	if s.voices != nil {
		mux.HandleFunc("POST /v1/audio/voices", s.handleVoicesCreate)
		mux.HandleFunc("POST /v1/audio/voices:design", s.handleVoicesDesign)
		mux.HandleFunc("GET /v1/audio/voices/{id}", s.handleVoiceGet)
		mux.HandleFunc("PATCH /v1/audio/voices/{id}", s.handleVoicePatch)
		mux.HandleFunc("DELETE /v1/audio/voices/{id}", s.handleVoiceDelete)
		mux.HandleFunc("POST /v1/audio/voices/{id}/visibility", s.handleVoiceVisibility)
	}
	mux.HandleFunc("POST /v1/ocr", s.handleOCR)
	mux.HandleFunc("POST /v1/embeddings", s.handleEmbeddings)
	mux.HandleFunc("POST /v1/messages", s.handleMessages)
	mux.HandleFunc("GET /v1/realtime", s.handleRealtime)
	mux.HandleFunc("GET /v1/dashboard/meta", s.handleDashboardMeta)
	// Go 1.22 ServeMux wildcards must span a full path segment, so we use a subtree
	// prefix and parse {model}:{action} manually inside the handler.
	mux.HandleFunc("POST /v1beta/models/", s.handleGeminiNative)
	mux.HandleFunc("POST /v1/native/ltx/", s.handleLTXNative)
	mux.HandleFunc("POST /v2/video_generation", s.handleMiniMaxVideoCreate)
	mux.HandleFunc("GET /v2/query/video_generation/{task_id}", s.handleMiniMaxVideoQuery)
	mux.HandleFunc("DELETE /v2/video_generation/{task_id}", s.handleMiniMaxVideoDelete)
	mux.HandleFunc("GET /v2/files/{file_id}", s.handleMiniMaxVideoFile)
	if strings.TrimSpace(s.cfg.Router.AdminAPIKeyEnv) != "" {
		mux.HandleFunc("GET /v1/admin/overview", s.handleAdminOverview)
		mux.HandleFunc("GET /v1/admin/accounts", s.handleAdminListAccounts)
		mux.HandleFunc("POST /v1/admin/accounts", s.handleAdminCreateAccount)
		mux.HandleFunc("PATCH /v1/admin/accounts/{id}", s.handleAdminPatchAccountRoute)
		mux.HandleFunc("POST /v1/admin/accounts/{id}/rotate-admin-key", s.handleAdminRotateAdminKeyRoute)
		mux.HandleFunc("POST /v1/admin/accounts/{id}/portal-bootstrap", s.handleAdminMintPortalBootstrapRoute)
		mux.HandleFunc("DELETE /v1/admin/accounts/{id}", s.handleAdminDeleteAccountRoute)
	}
	mux.HandleFunc("GET /v1/account/me", s.handleAccountMe)
	mux.HandleFunc("POST /v1/account/portal-bootstrap/consume", s.handleAccountConsumePortalBootstrap)
	mux.HandleFunc("GET /v1/account/keys", s.handleAccountKeys)
	mux.HandleFunc("POST /v1/account/keys", s.handleAccountCreateKeyRoute)
	mux.HandleFunc("PATCH /v1/account/keys/{id}", s.handleAccountPatchKeyRoute)
	mux.HandleFunc("DELETE /v1/account/keys/{id}", s.handleAccountDeleteKeyRoute)
	mux.HandleFunc("GET /v1/account/usage", s.handleAccountUsage)
	mux.HandleFunc("GET /v1/account/usage/timeseries", s.handleAccountUsageTimeseries)
	// Account-scoped voice management (ak- key), used by the portal. Registered
	// alongside the sk- business voice routes when the registry is configured.
	if s.voices != nil {
		mux.HandleFunc("GET /v1/account/voices", s.handleAccountVoicesList)
		mux.HandleFunc("POST /v1/account/voices", s.handleAccountVoicesCreate)
		mux.HandleFunc("POST /v1/account/voices:design", s.handleAccountVoicesDesign)
		// Literal /system must be registered before /{id} so it is not captured as an id.
		mux.HandleFunc("GET /v1/account/voices/system", s.handleAccountSystemVoicesList)
		mux.HandleFunc("GET /v1/account/voices/{id}", s.handleAccountVoiceGet)
		mux.HandleFunc("PATCH /v1/account/voices/{id}", s.handleAccountVoicePatch)
		mux.HandleFunc("DELETE /v1/account/voices/{id}", s.handleAccountVoiceDelete)
	}
	// Usage admin API: always registered when usage_tracking may be enabled; auth only if admin_api_key_env is set.
	mux.HandleFunc("GET /v1/admin/keys", s.handleAdminListKeys)
	mux.HandleFunc("GET /v1/admin/usage/meta", s.handleUsageMeta)
	mux.HandleFunc("GET /v1/admin/usage/summary", s.handleUsageSummary)
	mux.HandleFunc("GET /v1/admin/usage/cost-estimate", s.handleUsageCostEstimate)
	mux.HandleFunc("GET /v1/admin/usage/cost-timeseries", s.handleUsageCostTimeseries)
	mux.HandleFunc("GET /v1/admin/usage/cost-breakdown", s.handleUsageCostBreakdown)
	mux.HandleFunc("GET /v1/admin/usage/timeseries", s.handleUsageTimeseries)
	mux.HandleFunc("GET /v1/admin/usage/video-tasks", s.handleVideoTasks)
	mux.HandleFunc("GET /v1/admin/usage/video-tasks/summary", s.handleVideoTaskSummary)
	mux.HandleFunc("GET /v1/admin/usage/records", s.handleUsageRecords)
	mux.HandleFunc("DELETE /v1/admin/usage/records", s.handleUsageDelete)
	mux.HandleFunc("GET /v1/admin/usage/export", s.handleUsageExport)
	mux.HandleFunc("GET /v1/admin/usage/pricing/collections", s.handlePricingCollections)
	mux.HandleFunc("PUT /v1/admin/usage/pricing/collections", s.handlePricingCollections)
	mux.HandleFunc("DELETE /v1/admin/usage/pricing/collections", s.handlePricingCollections)
	mux.HandleFunc("GET /v1/admin/usage/pricing/rates", s.handlePricingRates)
	mux.HandleFunc("PUT /v1/admin/usage/pricing/rates", s.handlePricingRates)
	mux.HandleFunc("PATCH /v1/admin/usage/pricing/rates", s.handlePricingRates)
	mux.HandleFunc("DELETE /v1/admin/usage/pricing/rates", s.handlePricingRates)
	mux.HandleFunc("GET /v1/admin/usage/pricing/bindings", s.handlePricingBindings)
	mux.HandleFunc("PUT /v1/admin/usage/pricing/bindings", s.handlePricingBindings)
	mux.HandleFunc("DELETE /v1/admin/usage/pricing/bindings", s.handlePricingBindings)
	mux.HandleFunc("POST /v1/admin/usage/pricing/seed", s.handlePricingSeed)
	mux.HandleFunc("GET /v1/admin/usage/pricing/export", s.handlePricingExport)
	mux.HandleFunc("POST /v1/admin/usage/pricing/import", s.handlePricingImport)
	mux.HandleFunc("GET /v1/admin/quotas", s.handleAdminQuotas)
	mux.HandleFunc("GET /v1/admin/quotas/meta", s.handleAdminQuotaMeta)
	mux.HandleFunc("GET /v1/admin/quotas/timeseries", s.handleAdminQuotaTimeseries)
	mux.HandleFunc("GET /v1/admin/routing", s.handleAdminRoutingList)
	mux.HandleFunc("PUT /v1/admin/routing/{model...}", s.handleAdminRoutingPut)
	mux.HandleFunc("DELETE /v1/admin/routing/{model...}", s.handleAdminRoutingDelete)
	mux.HandleFunc("GET /v1/admin/peers", s.handleAdminPeers)
	mux.HandleFunc("GET /v1/admin/alerts", s.handleAdminAlerts)
	if s.peers != nil && s.peers.Enabled() {
		// Authenticated by the peer key inside the handler, not the admin or
		// public key: peers are neither operators nor clients.
		mux.Handle("POST "+peersync.Path, s.peers.Handler())
	}
	mux.HandleFunc("GET /v1/admin/debug/meta", s.handleDebugMeta)
	mux.HandleFunc("GET /v1/admin/debug/records", s.handleDebugRecords)
	mux.HandleFunc("GET /v1/admin/debug/records/{id}", s.handleDebugRecordByID)
	h := http.Handler(mux)
	if co := corsOriginsEffective(s.cfg.Server.CORSOrigins); co != nil {
		h = withCORS(co, h)
	}
	return s.withObservability(h)
}

func (s *Server) withObservability(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := newRequestIDForLog()

		routeLog := &router.RouteLog{RequestID: reqID}
		r = r.WithContext(router.WithRouteLog(r.Context(), routeLog))
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()

		healthProbe := r.URL.Path == "/health"

		if s.log != nil {
			startArgs := []any{
				"req_id", reqID,
				"method", r.Method,
				"inbound_path", r.URL.Path,
			}
			if q := strings.TrimSpace(r.URL.RawQuery); q != "" {
				startArgs = append(startArgs, "query", q)
			}
			if ra := strings.TrimSpace(r.RemoteAddr); ra != "" {
				startArgs = append(startArgs, "remote_addr", ra)
			}
			if cl := strings.TrimSpace(r.Header.Get("Content-Length")); cl != "" {
				startArgs = append(startArgs, "content_length", cl)
			}
			if cid := coalesceNonEmpty(
				strings.TrimSpace(r.Header.Get("X-Request-ID")),
				strings.TrimSpace(r.Header.Get("X-Correlation-ID")),
				strings.TrimSpace(r.Header.Get("X-Cloud-Trace-Context")),
			); cid != "" {
				startArgs = append(startArgs, "client_trace", cid)
			}
			if healthProbe {
				s.log.Debug("http.request_started", startArgs...)
			} else {
				s.log.Info("http.request_started", startArgs...)
			}
		}

		next.ServeHTTP(sw, r)

		requestsTotal.WithLabelValues(r.URL.Path, statusClass(sw.status)).Inc()
		if s.log != nil {
			doneArgs := []any{
				"req_id", reqID,
				"method", r.Method,
				"inbound_path", r.URL.Path,
				"status", sw.status,
				"duration_ms", time.Since(start).Milliseconds(),
			}
			if routeLog.ProviderID != "" {
				doneArgs = append(doneArgs,
					"routed", true,
					"logical_model", routeLog.LogicalModel,
					"upstream_model", routeLog.UpstreamModel,
					"provider", routeLog.ProviderID,
					"provider_kind", routeLog.ProviderKind,
					"stream", routeLog.Stream,
				)
				if routeLog.AffinityKey != "" {
					doneArgs = append(doneArgs, "route_affinity", routeLog.AffinityKey)
				}
				if routeLog.Pinned {
					doneArgs = append(doneArgs, "route_pin", true)
				}
			} else {
				doneArgs = append(doneArgs, "routed", false)
			}
			if healthProbe {
				s.log.Debug("http.request_completed", doneArgs...)
			} else {
				s.log.Info("http.request_completed", doneArgs...)
			}
		}
	})
}

func newRequestIDForLog() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func coalesceNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func inboundReqID(r *http.Request) string {
	if rl := router.RouteLogFrom(r.Context()); rl != nil {
		return rl.RequestID
	}
	return ""
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap exposes the inner ResponseWriter so http.NewResponseController (Go 1.20+)
// and coder/websocket can discover http.Hijacker for WebSocket upgrades.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 200:
		return "2xx"
	default:
		return "other"
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
			return v
		}
	}
	return "dev"
}

// handleDashboardMeta exposes non-secret UI hints (unauthenticated). Used by the bundled dashboard
// to know when router.api_key_env is set so the client can prompt for the inbound key.
func (s *Server) handleDashboardMeta(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"router_inbound_key_required": strings.TrimSpace(s.cfg.Router.APIKeyEnv) != "" || s.cfg.AccountKeys.Enabled,
		"admin_api_key_required":      strings.TrimSpace(s.cfg.Router.AdminAPIKeyEnv) != "",
		"account_keys_enabled":        s.cfg.AccountKeys.Enabled,
	})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(s.cfg.Router.AdminAPIKeyEnv) == "" {
		http.NotFound(w, r)
		return
	}
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ids := make([]string, 0, len(s.idx.Models))
	for id := range s.idx.Models {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"auth":    "admin",
		"health":  "ok",
		"models":  ids,
		"version": buildVersion(),
		"gates":   s.engine.GateSnapshots(),
	})
}

func parseCapabilityQuery(r *http.Request) ([]string, error) {
	var out []string
	seen := make(map[string]struct{})
	for _, part := range r.URL.Query()["capability"] {
		for _, tok := range strings.Split(part, ",") {
			t := strings.ToLower(strings.TrimSpace(tok))
			if t == "" {
				continue
			}
			if t != router.CapabilityChat && t != router.CapabilityRealtime && t != router.CapabilityImage && t != router.CapabilityVideo && t != router.CapabilityAudio && t != router.CapabilityOCR && t != router.CapabilityEmbedding {
				return nil, fmt.Errorf("invalid capability %q (want chat, realtime, image, video, audio, ocr, or embedding)", strings.TrimSpace(tok))
			}
			if _, ok := seen[t]; ok {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out, nil
}

func modelMatchesAllCapabilities(idx *config.Index, logical string, required []string) bool {
	if len(required) == 0 {
		return true
	}
	have := make(map[string]struct{})
	for _, c := range router.ModelCapabilities(idx, logical) {
		have[c] = struct{}{}
	}
	for _, r := range required {
		if _, ok := have[r]; !ok {
			return false
		}
	}
	return true
}

// routingAccountProviders returns distinct provider ids from model routing (YAML routing.accounts), in first-seen order.
func routingAccountProviders(m config.Model) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, a := range m.Routing.Accounts {
		p := strings.TrimSpace(a.Provider)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// modelsListItem is the OpenAI-compatible list entry plus router capabilities for dashboard pickers.
type modelsListItem struct {
	ID                string                `json:"id"`
	Object            string                `json:"object"`
	OwnedBy           string                `json:"owned_by"`
	Capabilities      []string              `json:"capabilities"`
	InputModalities   []string              `json:"input_modalities,omitempty"`
	Accounts          []string              `json:"accounts"`
	InboundClientAPIs []inboundClientAPIRef `json:"inbound_client_apis"`
	SpeechStreaming   bool                  `json:"speech_streaming,omitempty"`
}

func (s *Server) writeModelsList(w http.ResponseWriter, r *http.Request, q string, requiredCaps []string) {
	allIDs := make([]string, 0, len(s.idx.Models)+len(s.idx.EmbeddingModels))
	for id := range s.idx.Models {
		allIDs = append(allIDs, id)
	}
	for id := range s.idx.EmbeddingModels {
		allIDs = append(allIDs, id)
	}
	sort.Strings(allIDs)

	var data []modelsListItem
	var accountAllowlist, keyAllowlist []string
	if id := accounts.IdentityFrom(r.Context()); id != nil {
		accountAllowlist = id.AccountAllowlist
		keyAllowlist = id.KeyAllowlist
	}
	for _, id := range allIDs {
		if q != "" && !strings.Contains(strings.ToLower(id), q) {
			continue
		}
		if !accounts.ModelAllowedAll(id, accountAllowlist, keyAllowlist) {
			continue
		}
		if !modelMatchesAllCapabilities(s.idx, id, requiredCaps) {
			continue
		}
		var m config.Model
		var apis []inboundClientAPIRef
		if mm, ok := s.idx.Models[id]; ok {
			m = mm
			apis = inboundClientAPIsForChatModel(s.idx, id, m)
		} else if mm, ok := s.idx.EmbeddingModels[id]; ok {
			m = mm
			apis = inboundClientAPIsForEmbeddingModel(s.idx, m)
		} else {
			continue
		}
		caps := router.ModelCapabilities(s.idx, id)
		item := modelsListItem{
			ID:                id,
			Object:            "model",
			OwnedBy:           "hysp-llm-router",
			Capabilities:      caps,
			InputModalities:   m.InputModalities,
			Accounts:          routingAccountProviders(m),
			InboundClientAPIs: apis,
		}
		if mm, ok := s.idx.Models[id]; ok {
			if config.ModelSpeechStreamingSupported(s.idx, id, mm) {
				item.SpeechStreaming = true
			}
		}
		data = append(data, item)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	requiredCaps, err := parseCapabilityQuery(r)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	s.writeModelsList(w, r, q, requiredCaps)
}

func (s *Server) handleModelsHead(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	release, ok := s.acquireLimits(w, r)
	if !ok {
		return
	}
	defer release()
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	fields, _ := router.ParseChatBody(body)
	if !s.checkModelAllowed(w, r, fields.Model) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteChat(ctx, body, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointChat, body, fields.Stream, err)
		s.log.Warn("route chat", "error", err)
		s.writeRouteError(w, err)
		return
	}
	s.copyChatWithUsage(w, r, resp, usage.EndpointChat, "/v1/chat/completions", fields.Model, fields.Stream, start, body)
}

func (s *Server) handleResponses(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	fields, _ := router.ParseResponsesBody(body)
	if !s.checkModelAllowed(w, r, fields.Model) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteResponses(ctx, body, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointResponses, body, fields.Stream, err)
		s.log.Warn("route responses", "error", err)
		s.writeRouteError(w, err)
		return
	}
	s.copyChatWithUsage(w, r, resp, usage.EndpointResponses, "/v1/responses", fields.Model, fields.Stream, start, body)
}

func (s *Server) handleImages(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteImages(ctx, body, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointImages, body, false, err)
		s.log.Warn("route images", "error", err)
		s.writeRouteError(w, err)
		return
	}
	units := usage.ExtractImageUnits(body)
	s.copyModalityWithUsage(w, r, resp, usage.EndpointImages, start, units, nil, body)
}

func (s *Server) handleImagesEdits(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	queryModel := strings.TrimSpace(r.URL.Query().Get("model"))
	resp, err := s.engine.RouteImagesEdits(ctx, body, r.Header.Get("Content-Type"), queryModel, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointImagesEdits, body, false, err)
		s.log.Warn("route images edits", "error", err)
		s.writeRouteError(w, err)
		return
	}
	units := usage.ExtractImageEditsUnits(body, r.Header.Get("Content-Type"))
	s.copyModalityWithUsage(w, r, resp, usage.EndpointImagesEdits, start, units, nil, body)
}

func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteAudioSpeech(ctx, body, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointAudioSpeech, body, false, err)
		s.log.Warn("route audio", "error", err)
		s.writeRouteError(w, err)
		return
	}
	units := usage.ExtractTTSSpeechUnits(body)
	s.copyModalityWithUsage(w, r, resp, usage.EndpointAudioSpeech, start, units, nil, body)
}

func (s *Server) handleAudioTranscriptions(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteAudioTranscription(ctx, body, r.Header.Get("Content-Type"), affinityKey)
	if err != nil {
		s.log.Warn("route audio transcriptions", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	efields, _ := router.ParseEmbeddingsBody(body)
	if !s.checkModelAllowed(w, r, efields.Model) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteEmbeddings(ctx, body, affinityKey)
	if err != nil {
		s.log.Warn("route embeddings", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	mfields, _ := router.ParseMessagesBody(body)
	if !s.checkModelAllowed(w, r, mfields.Model) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteMessages(ctx, body, affinityKey)
	if err != nil {
		s.submitDebugRouteError(r, usage.EndpointMessages, body, mfields.Stream, err)
		s.log.Warn("route messages", "error", err)
		s.writeRouteError(w, err)
		return
	}
	s.copyChatWithUsage(w, r, resp, usage.EndpointMessages, "/v1/messages", mfields.Model, mfields.Stream, start, body)
}

// handleGeminiNative dispatches POST /v1beta/models/{model}:generateContent,
// :streamGenerateContent, :predictLongRunning, and :fetchPredictOperation.
// Go's ServeMux wildcard syntax requires the wildcard to span a full path segment,
// so we register a subtree prefix and parse {model}:{action} manually.
func (s *Server) handleGeminiNative(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// suffix = "{model}:{action}", e.g. "gemini-3-flash-preview:generateContent"
	suffix := strings.TrimPrefix(r.URL.Path, "/v1beta/models/")
	colon := strings.LastIndex(suffix, ":")
	if colon < 0 {
		s.jsonError(w, http.StatusNotFound, "not found")
		return
	}
	model := suffix[:colon]
	action := suffix[colon+1:]
	if model == "" {
		s.jsonError(w, http.StatusBadRequest, "missing model in path")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))

	var stream bool
	var altSSE bool
	switch action {
	case "generateContent":
		stream = false
	case "streamGenerateContent":
		stream = true
		altSSE = strings.EqualFold(r.URL.Query().Get("alt"), "sse")
	case "predictLongRunning", "fetchPredictOperation":
		resp, err := s.engine.RouteVertexLRO(ctx, model, action, body, affinityKey)
		if err != nil {
			s.log.Warn("route vertex LRO", "model", model, "action", action, "error", err)
			s.writeRouteError(w, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		copyHeader(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	default:
		s.jsonError(w, http.StatusNotFound, "unknown Gemini action: "+action)
		return
	}

	resp, err := s.engine.RouteGemini(ctx, model, body, stream, altSSE, affinityKey)
	if err != nil {
		s.log.Warn("route gemini native", "model", model, "action", action, "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func copyHeader(dst, src http.Header) {
	for k, vv := range src {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

// authorizeAdmin checks the key from admin_api_key_env (separate from client API key).
func (s *Server) authorizeAdmin(r *http.Request) bool {
	return s.authorizeKey(r, s.cfg.Router.AdminAPIKeyEnv, false)
}

// authorizeKey returns true if envName is empty and allowIfUnset is true (open); false if
// envName is set but the env is empty; otherwise compares Bearer and x-api-key.
func (s *Server) authorizeKey(r *http.Request, envName string, allowIfUnset bool) bool {
	env := strings.TrimSpace(envName)
	if env == "" {
		return allowIfUnset
	}
	key := strings.TrimSpace(os.Getenv(env))
	if key == "" {
		return false
	}
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if strings.TrimSpace(auth[7:]) == key {
			return true
		}
	}
	if r.Header.Get("x-api-key") == key {
		return true
	}
	// Browser WebSocket cannot send Authorization; allow the same key in the query for upgrades.
	if strings.TrimSpace(r.URL.Query().Get("api_key")) == key {
		return true
	}
	return false
}

func (s *Server) jsonError(w http.ResponseWriter, status int, msg string) {
	errType := "invalid_request_error"
	switch status {
	case http.StatusServiceUnavailable:
		errType = "capacity_exceeded"
	case http.StatusGatewayTimeout:
		errType = "timeout"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"message": msg,
			"type":    errType,
		},
	})
}

// writeRouteError maps engine/gate errors to HTTP status. context.Canceled
// (client gone) writes nothing.
func (s *Server) writeRouteError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		s.jsonError(w, http.StatusGatewayTimeout, err.Error())
		return
	}
	if errors.Is(err, router.ErrCapacityExhausted) || errors.Is(err, router.ErrShuttingDown) {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	s.jsonError(w, http.StatusBadRequest, err.Error())
}

// MetricsHandler serves Prometheus metrics (optional separate listener).
func MetricsHandler() http.Handler {
	return promhttp.Handler()
}

// NewDefaultClient returns an HTTP client for upstream calls.
// Timeout is enforced via request context (see handlers), not Client.Timeout,
// so streaming responses are not cut off by a global client deadline.
func NewDefaultClient() *http.Client {
	return &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}
