package router

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// Engine executes routing and upstream calls.
type Engine struct {
	cfg            *config.Config
	idx            *config.Index
	pools          map[string]*Pool
	embeddingPools map[string]*Pool
	gates          *gateRegistry
	client         *http.Client
	pins           sync.Map // logical model id → RoutePin; process-local, discarded on restart
}

// NewEngine builds pools per logical model. Gates are owned by the engine, one
// per quota key, so rows in different pools that draw on the same upstream
// limit share a window.
func NewEngine(cfg *config.Config, idx *config.Index, client *http.Client) *Engine {
	reg := newGateRegistry()
	deps := poolDeps{cfg: cfg, idx: idx, reg: reg, peers: peerIDs(cfg)}
	pools := make(map[string]*Pool)
	for mid, m := range idx.Models {
		pools[mid] = NewPool(m.Routing.Strategy, config.SectionModels, mid, m.Routing.Accounts, deps)
	}
	embPools := make(map[string]*Pool)
	for mid, m := range idx.EmbeddingModels {
		embPools[mid] = NewPool(m.Routing.Strategy, config.SectionEmbeddingModels, mid, m.Routing.Accounts, deps)
	}
	return &Engine{cfg: cfg, idx: idx, pools: pools, embeddingPools: embPools, gates: reg, client: client}
}

// peerIDs lists the enabled peers, which is what gates accumulate outbound
// usage for. A disabled peer gets no accumulator: nothing would ever drain it.
func peerIDs(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var out []string
	for _, p := range cfg.Cluster.EnabledPeers() {
		out = append(out, p.ID)
	}
	return out
}

// Close stops all admission-gate dispatchers.
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.gates.close()
}

// Gates returns every gate by quota key. The cross-instance broadcaster uses it
// to drain and apply usage deltas per quota.
func (e *Engine) Gates() map[string]*Gate {
	if e == nil || e.gates == nil {
		return nil
	}
	out := make(map[string]*Gate, len(e.gates.gates))
	for k, g := range e.gates.gates {
		out[k] = g
	}
	return out
}

// GateSnapshots returns one row per distinct admission gate, sorted by quota
// key. A gate shared by several routing rows appears once, with every row it
// serves listed in Members — summing per-row would double count the window it
// is protecting.
func (e *Engine) GateSnapshots() []GateSnapshot {
	if e == nil {
		return nil
	}
	var rows []gateRow
	for _, p := range e.pools {
		rows = append(rows, p.gateRows()...)
	}
	for _, p := range e.embeddingPools {
		rows = append(rows, p.gateRows()...)
	}
	byGate := make(map[*Gate]*GateSnapshot, len(rows))
	order := make([]*Gate, 0, len(rows))
	for _, row := range rows {
		snap, ok := byGate[row.gate]
		if !ok {
			snap = &GateSnapshot{
				QuotaKey: row.gate.QuotaKey(),
				Model:    row.member.Model,
				Provider: row.member.Provider,
				Stats:    row.gate.Stats(),
			}
			byGate[row.gate] = snap
			order = append(order, row.gate)
		}
		snap.Members = append(snap.Members, row.member)
	}
	out := make([]GateSnapshot, 0, len(order))
	for _, g := range order {
		snap := byGate[g]
		sort.Slice(snap.Members, func(i, j int) bool {
			if snap.Members[i].Model != snap.Members[j].Model {
				return snap.Members[i].Model < snap.Members[j].Model
			}
			return snap.Members[i].Provider < snap.Members[j].Provider
		})
		out = append(out, *snap)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].QuotaKey != out[j].QuotaKey {
			return out[i].QuotaKey < out[j].QuotaKey
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// HTTPClient returns the HTTP client used for upstream requests (never nil).
func (e *Engine) HTTPClient() *http.Client {
	if e == nil || e.client == nil {
		return http.DefaultClient
	}
	return e.client
}

type routeOpts struct {
	allowFallbacks       bool
	fallbackTimeout      time.Duration
	affinityKey          string
	affinityByProviderID bool // X-Route-Affinity is a YAML provider id (Vertex LRO / xAI video)
}

// RouteChat handles OpenAI chat completions (including Gemini via google kind).
func (e *Engine) RouteChat(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseChatBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		logical, err = ResolveAuto(e.idx.Catalog, fields.Sort)
		if err != nil {
			return nil, err
		}
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	reqFT, reqFTSet := ParseFallbackDuration(fields.FallbackTimeout)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, reqFT, reqFTSet)
	allow := config.EffectiveAllowFallbacks(m, fields.AllowFallbacks)
	return e.routeChatLogical(ctx, logical, raw, fields.Stream, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeChatLogical(ctx context.Context, logical string, rawBody []byte, stream bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	attachAdmissionHints(ctx, rawBody)
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsChatCompletions(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		// Admission gate: acquire a slot before forwarding.
		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue // try next account
			}
			// ctx cancelled/timed out
			return nil, err
		}
		allFull = false

		// Check ctx is still alive after waiting in the queue.
		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		// Resolve upstream model name: account-level > model-level > logical id.
		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}
		if stream && (eff == "openai" || eff == "xai") {
			body = EnsureChatStreamUsage(body)
		}
		if eff == "openai" && m.HasRequestFixup("normalize_chat_custom_tools") {
			body = NormalizeChatTools(body)
		}

		rawURL, ok := upstream.ChatCompletionURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardChatCompletion(ctx, e.client, rpFwd, rawURL, body)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		// Log as soon as upstream HTTP headers arrive (before body streaming). If this line is late,
		// the delay is TLS/connect/TTFB to the vendor, not io.Copy to ONLYOFFICE.
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if stream && opts.fallbackTimeout > 0 {
			resp, err = WrapStreamingBodyAfterOK(resp, opts.fallbackTimeout)
			if err != nil {
				gate.Release()
				if resp != nil {
					upstream.DrainBody(resp)
				}
				if errors.Is(err, ErrFirstByteTimeout) {
					logFirstByteTimeout(ctx, logical, acc.Provider, upstreamName, eff, opts.fallbackTimeout.String(), headersMs, ii)
					continue
				}
				continue
			}
		}
		// Slot is held for the duration of the response body read; released on Close.
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordUpstreamHeadersMs(ctx, headersMs)
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		// All accounts rejected via full queues; try model-level fallbacks or report capacity error.
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeChatLogical(ctx, fb, rawBody, stream, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeChatLogical(ctx, fb, rawBody, stream, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/chat/completions for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteResponses handles OpenAI /v1/responses passthrough (openai-kind providers only).
func (e *Engine) RouteResponses(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseResponsesBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		logical, err = ResolveAuto(e.idx.Catalog, fields.Sort)
		if err != nil {
			return nil, err
		}
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	reqFT, reqFTSet := ParseFallbackDuration(fields.FallbackTimeout)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, reqFT, reqFTSet)
	allow := config.EffectiveAllowFallbacks(m, fields.AllowFallbacks)
	return e.routeResponsesLogical(ctx, logical, raw, fields.Stream, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeResponsesLogical(ctx context.Context, logical string, rawBody []byte, stream bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	attachAdmissionHints(ctx, rawBody)
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsOpenAIResponses(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, ok := upstream.ResponsesURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardResponses(ctx, e.client, rpFwd, rawURL, body)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if stream && opts.fallbackTimeout > 0 {
			resp, err = WrapStreamingBodyAfterOK(resp, opts.fallbackTimeout)
			if err != nil {
				gate.Release()
				if resp != nil {
					upstream.DrainBody(resp)
				}
				if errors.Is(err, ErrFirstByteTimeout) {
					logFirstByteTimeout(ctx, logical, acc.Provider, upstreamName, eff, opts.fallbackTimeout.String(), headersMs, ii)
					continue
				}
				continue
			}
		}
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordUpstreamHeadersMs(ctx, headersMs)
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeResponsesLogical(ctx, fb, rawBody, stream, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeResponsesLogical(ctx, fb, rawBody, stream, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/responses for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteImages handles OpenAI /images passthrough (image generations; openai-kind providers only).
func (e *Engine) RouteImages(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseImagesBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		logical, err = ResolveAuto(e.idx.Catalog, fields.Sort)
		if err != nil {
			return nil, err
		}
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	reqFT, reqFTSet := ParseFallbackDuration(fields.FallbackTimeout)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, reqFT, reqFTSet)
	allow := config.EffectiveAllowFallbacks(m, fields.AllowFallbacks)
	return e.routeImagesLogical(ctx, logical, raw, fields.Stream, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeImagesLogical(ctx context.Context, logical string, rawBody []byte, stream bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsOpenAIImages(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, ok := upstream.ImagesGenerationsURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardImagesGenerations(ctx, e.client, rpFwd, rawURL, body)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if stream && opts.fallbackTimeout > 0 {
			resp, err = WrapStreamingBodyAfterOK(resp, opts.fallbackTimeout)
			if err != nil {
				gate.Release()
				if resp != nil {
					upstream.DrainBody(resp)
				}
				if errors.Is(err, ErrFirstByteTimeout) {
					logFirstByteTimeout(ctx, logical, acc.Provider, upstreamName, eff, opts.fallbackTimeout.String(), headersMs, ii)
					continue
				}
				continue
			}
		}
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeImagesLogical(ctx, fb, rawBody, stream, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeImagesLogical(ctx, fb, rawBody, stream, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /images for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteImagesEdits proxies OpenAI **multipart** `POST /v1/images/edits` (mask-based edits).
// Clients must send `multipart/form-data` with the same fields as OpenAI; logical model is taken
// from the `model` form field or from `?model=<logical>` when the form omits it (e.g. deployment-only Azure samples).
func (e *Engine) RouteImagesEdits(ctx context.Context, rawBody []byte, contentType string, queryModel string, affinityKey string) (*http.Response, error) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		return nil, fmt.Errorf("missing Content-Type for images edits")
	}
	media, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.HasPrefix(strings.ToLower(media), "multipart/") {
		return nil, fmt.Errorf("images edits require multipart Content-Type (typically multipart/form-data)")
	}
	logical := strings.TrimSpace(queryModel)
	if logical == "" {
		logical, err = MultipartFormFieldValue(rawBody, ct, "model")
		if err != nil {
			return nil, fmt.Errorf("images edits: %w", err)
		}
		logical = strings.TrimSpace(logical)
	}
	if logical == "" {
		return nil, fmt.Errorf("missing model (form field \"model\" or URL query ?model=<logical id>)")
	}
	if strings.EqualFold(logical, modelAuto) {
		return nil, fmt.Errorf("\"auto\" is not supported for images edits")
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	ft := config.EffectiveFallbackTimeout(e.cfg, m, 0, false)
	allow := config.EffectiveAllowFallbacks(m, nil)
	return e.routeImagesEditsLogical(ctx, logical, append([]byte(nil), rawBody...), ct, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeImagesEditsLogical(ctx context.Context, logical string, rawBody []byte, contentType string, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	const stream = false
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsOpenAIImages(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}

		bodyCopy := append([]byte(nil), rawBody...)
		ctOut := contentType
		rewBody, rewCT, rewErr := RewriteMultipartFormField(bodyCopy, ctOut, "model", upstreamName)
		if rewErr != nil {
			gate.Release()
			if firstForwardErr == nil {
				firstForwardErr = rewErr
			}
			continue
		}
		bodyCopy, ctOut = rewBody, rewCT

		rawURL, ok := upstream.ImagesEditsURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardImagesEdits(ctx, e.client, rpFwd, rawURL, bodyCopy, ctOut)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeImagesEditsLogical(ctx, fb, rawBody, contentType, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeImagesEditsLogical(ctx, fb, rawBody, contentType, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/images/edits for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteAudioSpeech handles OpenAI TTS passthrough (POST /v1/audio/speech; openai-kind only).
func (e *Engine) RouteAudioSpeech(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseAudioSpeechBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		logical, err = ResolveAuto(e.idx.Catalog, fields.Sort)
		if err != nil {
			return nil, err
		}
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	reqFT, reqFTSet := ParseFallbackDuration(fields.FallbackTimeout)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, reqFT, reqFTSet)
	allow := config.EffectiveAllowFallbacks(m, fields.AllowFallbacks)
	return e.routeAudioSpeechLogical(ctx, logical, raw, fields.Stream, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeAudioSpeechLogical(ctx context.Context, logical string, rawBody []byte, stream bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsOpenAIAudioSpeech(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, ok := upstream.AudioSpeechURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardAudioSpeech(ctx, e.client, rpFwd, rawURL, body, upstream.SpeechRouteOptions{
			SpeechParams: m.SpeechParams,
		})
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if stream && opts.fallbackTimeout > 0 {
			resp, err = WrapStreamingBodyAfterOK(resp, opts.fallbackTimeout)
			if err != nil {
				gate.Release()
				if resp != nil {
					upstream.DrainBody(resp)
				}
				if errors.Is(err, ErrFirstByteTimeout) {
					logFirstByteTimeout(ctx, logical, acc.Provider, upstreamName, eff, opts.fallbackTimeout.String(), headersMs, ii)
					continue
				}
				continue
			}
		}
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeAudioSpeechLogical(ctx, fb, rawBody, stream, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeAudioSpeechLogical(ctx, fb, rawBody, stream, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route TTS (/v1/audio/speech) for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteAudioTranscription handles OpenAI /v1/audio/transcriptions passthrough (multipart/form-data; openai-kind providers only).
func (e *Engine) RouteAudioTranscription(ctx context.Context, body []byte, contentType string, affinityKey string) (*http.Response, error) {
	logical, err := ExtractMultipartAudioModel(body, contentType)
	if err != nil {
		return nil, err
	}
	logical = strings.TrimSpace(logical)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		return nil, fmt.Errorf("model %q is not supported for multipart audio transcriptions", modelAuto)
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	allow := config.EffectiveAllowFallbacks(m, nil)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, 0, false)
	return e.routeAudioTranscriptionLogical(ctx, logical, body, contentType, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeAudioTranscriptionLogical(ctx context.Context, logical string, rawBody []byte, contentType string, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsOpenAIAudioTranscriptions(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		newBody, newCT, err := RewriteMultipartAudioModel(rawBody, contentType, upstreamName)
		if err != nil {
			gate.Release()
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}

		rawURL, ok := upstream.AudioTranscriptionURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardAudioTranscription(ctx, e.client, rpFwd, rawURL, newBody, newCT)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, false, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeAudioTranscriptionLogical(ctx, fb, rawBody, contentType, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeAudioTranscriptionLogical(ctx, fb, rawBody, contentType, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/audio/transcriptions for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteGemini handles native Gemini generateContent / streamGenerateContent proxying.
// logical is the model name extracted from the URL path.
// The request body is forwarded unchanged; only the API key and endpoint are replaced.
// stream=false → :generateContent, stream=true → :streamGenerateContent.
// altSSE mirrors ?alt=sse from the inbound request (used by GIS StreamChat).
func (e *Engine) RouteGemini(ctx context.Context, logical string, body []byte, stream bool, altSSE bool, affinityKey string) (*http.Response, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	opts := routeOpts{
		allowFallbacks:  config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout: config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:     affinityKey,
	}
	return e.routeGeminiLogical(ctx, logical, body, stream, altSSE, nil, opts)
}

func (e *Engine) routeGeminiLogical(ctx context.Context, logical string, rawBody []byte, stream bool, altSSE bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsGeminiGenerateContent(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		// Admission gate: acquire a slot before forwarding.
		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue // try next account
			}
			return nil, err
		}
		allFull = false

		// Check ctx is still alive after waiting in the queue.
		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		// Resolve upstream model name: account-level > model-level > logical id.
		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}

		rawURL, ok := upstream.GeminiOutboundURL(rpFwd, upstreamName, stream, altSSE)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)
		upstreamStart := time.Now()
		var resp *http.Response
		var err error
		if stream {
			resp, err = upstream.ForwardGeminiStreamGenerateContent(ctx, e.client, rawURL, rawBody)
		} else {
			resp, err = upstream.ForwardGeminiGenerateContent(ctx, e.client, rawURL, rawBody)
		}
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		// Slot is held for the duration of the response body read; released on Close.
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeGeminiLogical(ctx, fb, rawBody, stream, altSSE, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeGeminiLogical(ctx, fb, rawBody, stream, altSSE, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route gemini for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteVertexLRO handles Veo predictLongRunning and fetchPredictOperation proxying.
// action is "predictLongRunning" or "fetchPredictOperation".
// affinityKey (from X-Route-Affinity) pins fetchPredictOperation to the same account as the start call.
func (e *Engine) RouteVertexLRO(ctx context.Context, logical string, action string, body []byte, affinityKey string) (*http.Response, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	opts := routeOpts{
		allowFallbacks:       config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout:      config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:          affinityKey,
		affinityByProviderID: true,
	}
	return e.routeVertexLROLogical(ctx, logical, action, body, nil, opts)
}

func (e *Engine) routeVertexLROLogical(ctx context.Context, logical string, action string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	if action != "predictLongRunning" && action != "fetchPredictOperation" {
		return nil, fmt.Errorf("unknown vertex LRO action %q", action)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsVertexPredictLRO(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}

		rawURL, ok := upstream.VertexLROURL(rpFwd, upstreamName, action)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		var resp *http.Response
		var err error
		switch action {
		case "predictLongRunning":
			resp, err = upstream.ForwardVertexPredictLongRunning(ctx, e.client, rawURL, rawBody)
		case "fetchPredictOperation":
			resp, err = upstream.ForwardVertexFetchPredictOperation(ctx, e.client, rawURL, rawBody)
		}
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL, "action", action)
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, false, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL, "action", action)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if action == "predictLongRunning" && resp.Header != nil {
			resp.Header.Set(HeaderRouteAffinity, acc.Provider)
		}
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeVertexLROLogical(ctx, fb, action, rawBody, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeVertexLROLogical(ctx, fb, action, rawBody, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteMessages handles Anthropic /v1/messages.
func (e *Engine) RouteMessages(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseMessagesBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	if strings.EqualFold(logical, modelAuto) {
		logical, err = ResolveAuto(e.idx.Catalog, nil)
		if err != nil {
			return nil, err
		}
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	reqFT, reqFTSet := ParseFallbackDuration(fields.FallbackTimeout)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, reqFT, reqFTSet)
	allow := config.EffectiveAllowFallbacks(m, fields.AllowFallbacks)
	return e.routeMessagesLogical(ctx, logical, raw, fields.Stream, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeMessagesLogical(ctx context.Context, logical string, rawBody []byte, stream bool, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	attachAdmissionHints(ctx, rawBody)
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	var firstForwardProvider string
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsAnthropicMessages(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		// Admission gate: acquire a slot before forwarding.
		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue // try next account
			}
			return nil, err
		}
		allFull = false

		// Check ctx is still alive after waiting in the queue.
		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		// Resolve upstream model name: account-level > model-level > logical id.
		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, ok := upstream.MessagesURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, stream, ii, upURL)

		const maxForwardAttempts = 2
		var resp *http.Response
		var upstreamStart time.Time
		for attempt := 1; attempt <= maxForwardAttempts; attempt++ {
			upstreamStart = time.Now()
			resp, err = upstream.ForwardMessages(ctx, e.client, rpFwd, rawURL, body)
			if err == nil {
				break
			}
			elapsedMs := time.Since(upstreamStart).Milliseconds()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, elapsedMs, attempt, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
				firstForwardProvider = acc.Provider
			}
			if attempt < maxForwardAttempts && upstream.IsRetryableTransportError(err) && ctx.Err() == nil {
				continue
			}
			gate.Release()
			break
		}
		if err != nil {
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, stream, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		if stream && opts.fallbackTimeout > 0 {
			resp, err = WrapStreamingBodyAfterOK(resp, opts.fallbackTimeout)
			if err != nil {
				gate.Release()
				if resp != nil {
					upstream.DrainBody(resp)
				}
				if errors.Is(err, ErrFirstByteTimeout) {
					logFirstByteTimeout(ctx, logical, acc.Provider, upstreamName, eff, opts.fallbackTimeout.String(), headersMs, ii)
					continue
				}
				slog.Warn("route.stream_wrap_error",
					"model", logical,
					"provider", acc.Provider,
					"upstream_model", upstreamName,
					"provider_kind", eff,
					"pool_index", ii,
					"error", err.Error(),
				)
				continue
			}
		}
		// Slot is held for the duration of the response body read; released on Close.
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordUpstreamHeadersMs(ctx, headersMs)
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, stream, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeMessagesLogical(ctx, fb, rawBody, stream, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeMessagesLogical(ctx, fb, rawBody, stream, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/messages for model %q (provider %s): %w", logical, firstForwardProvider, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteEmbeddings handles OpenAI /v1/embeddings for models declared under embedding_models.
func (e *Engine) RouteEmbeddings(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
	fields, err := ParseEmbeddingsBody(body)
	if err != nil {
		return nil, err
	}
	raw := append([]byte(nil), body...)
	logical := strings.TrimSpace(fields.Model)
	if logical == "" {
		return nil, fmt.Errorf("missing model field")
	}
	m, ok := e.idx.EmbeddingModels[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	allow := config.EffectiveAllowFallbacks(m, nil)
	ft := config.EffectiveFallbackTimeout(e.cfg, m, 0, false)
	return e.routeEmbeddingsLogical(ctx, logical, raw, nil, routeOpts{
		allowFallbacks:  allow,
		fallbackTimeout: ft,
		affinityKey:     affinityKey,
	})
}

func (e *Engine) routeEmbeddingsLogical(ctx context.Context, logical string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.EmbeddingModels[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.embeddingPools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	var firstForwardErr error
	allFull := true
	var breakerSkips int
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsEmbeddings(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		upstreamName := logical
		if m.UpstreamModel != "" {
			upstreamName = m.UpstreamModel
		}
		if acc.UpstreamModel != "" {
			upstreamName = acc.UpstreamModel
		}
		body, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, _ := upstream.EmbeddingsURL(rpFwd)
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, vertexURL, err := upstream.ForwardEmbeddings(ctx, e.client, rpFwd, rawURL, body)
		if vertexURL != "" {
			upURL = vertexURL
		}
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, upstreamName, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, false, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, upstreamName, eff, resp.StatusCode, headersMs, ii, upURL)
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeEmbeddingsLogical(ctx, fb, rawBody, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeEmbeddingsLogical(ctx, fb, rawBody, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route /v1/embeddings for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteXAIVideoGenerations POSTs an xAI-shaped JSON body to the first available xAI account for the logical model.
func (e *Engine) RouteXAIVideoGenerations(ctx context.Context, logical string, body []byte, affinityKey string) (*http.Response, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	if !config.ModelHasVideoCapability(m) {
		return nil, fmt.Errorf("model %q does not have video capability", logical)
	}
	opts := routeOpts{
		allowFallbacks:       config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout:      config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:          affinityKey,
		affinityByProviderID: true,
	}
	return e.routeXAIVideoGenerationsLogical(ctx, logical, body, nil, opts)
}

func (e *Engine) routeXAIVideoGenerationsLogical(ctx context.Context, logical string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	allFull := true
	var breakerSkips int
	var firstForwardErr error
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsXAIVideo(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		rawURL, ok := upstream.XAIVideoGenURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, m.UpstreamModel, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardXAIVideoGenerations(ctx, e.client, rpFwd, rawURL, rawBody)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, m.UpstreamModel, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, m.UpstreamModel, eff, resp.StatusCode, false, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, m.UpstreamModel, eff, resp.StatusCode, headersMs, ii, upURL, "action", "xai_video_gen")
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, m.UpstreamModel, acc.Provider, eff, false, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, m.UpstreamModel, acc.Provider, eff, false, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeXAIVideoGenerationsLogical(ctx, fb, rawBody, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeXAIVideoGenerationsLogical(ctx, fb, rawBody, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route xAI video generation for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// RouteXAIVideoRetrieve GETs /v1/videos/{requestID} on an xAI account.
func (e *Engine) RouteXAIVideoRetrieve(ctx context.Context, logical string, requestID string, affinityKey string) (*http.Response, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	if !config.ModelHasVideoCapability(m) {
		return nil, fmt.Errorf("model %q does not have video capability", logical)
	}
	opts := routeOpts{
		allowFallbacks:       config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout:      config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:          affinityKey,
		affinityByProviderID: true,
	}
	return e.routeXAIVideoRetrieveLogical(ctx, logical, requestID, nil, opts)
}

func (e *Engine) routeXAIVideoRetrieveLogical(ctx context.Context, logical string, requestID string, skip map[string]bool, opts routeOpts) (*http.Response, error) {
	if skip == nil {
		skip = map[string]bool{}
	}
	if skip[logical] {
		return nil, fmt.Errorf("model cycle detected at %q", logical)
	}
	skip[logical] = true
	defer delete(skip, logical)

	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, opts)

	var last *http.Response
	var lastSnap routeMetaSnapshot
	allFull := true
	var breakerSkips int
	var firstForwardErr error
	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.KindSupportsXAIVideo(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		brk := pool.Breaker(ii)
		if brk.IsOpen() {
			breakerSkips++
			slog.Debug("route.breaker_skip", "model", logical, "provider", acc.Provider)
			continue
		}

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if errors.Is(err, ErrQueueFull) {
				continue
			}
			return nil, err
		}
		allFull = false

		if ctx.Err() != nil {
			gate.Release()
			return nil, ctx.Err()
		}

		rawURL, ok := upstream.XAIVideoGetURL(rpFwd, requestID)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, m.UpstreamModel, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardXAIVideoRetrieve(ctx, e.client, rpFwd, rawURL)
		if err != nil {
			gate.Release()
			logUpstreamForwardError(ctx, logical, acc.Provider, m.UpstreamModel, eff, time.Since(upstreamStart).Milliseconds(), 1, ii, err, upURL)
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}
		headersMs := time.Since(upstreamStart).Milliseconds()
		logUpstreamResponseHeaders(ctx, logical, acc.Provider, m.UpstreamModel, eff, resp.StatusCode, false, headersMs, ii, upURL)
		if upstream.ShouldRetryUpstream(resp.StatusCode) {
			if resp.StatusCode == http.StatusTooManyRequests {
				brk.Trip(upstream.ParseRetryAfter(resp))
			}
			gate.Release()
			logUpstreamRetry(ctx, logical, acc.Provider, m.UpstreamModel, eff, resp.StatusCode, headersMs, ii, upURL, "action", "xai_video_get")
			if last != nil {
				upstream.DrainBody(last)
			}
			last = resp
			lastSnap.set(logical, m.UpstreamModel, acc.Provider, eff, false, opts.affinityKey)
			continue
		}
		if last != nil {
			upstream.DrainBody(last)
		}
		wrapFirstByteBody(resp, ctx, upstreamStart)
		resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
		recordRouteLog(ctx, logical, m.UpstreamModel, acc.Provider, eff, false, opts.affinityKey)
		return resp, nil
	}

	if last == nil && len(indices) > 0 && breakerSkips == len(indices) {
		return allAccountsBreakerOpenResponse(logical), nil
	}

	if allFull && last == nil {
		for _, fb := range m.Fallback {
			if !opts.allowFallbacks {
				break
			}
			resp, err := e.routeXAIVideoRetrieveLogical(ctx, fb, requestID, skip, opts)
			if err != nil {
				continue
			}
			if resp != nil {
				if upstream.ShouldRetryUpstream(resp.StatusCode) {
					upstream.DrainBody(resp)
					continue
				}
				return resp, nil
			}
		}
		slog.Warn("route.capacity_exhausted", "model", logical)
		return nil, ErrCapacityExhausted
	}

	for _, fb := range m.Fallback {
		if !opts.allowFallbacks {
			break
		}
		resp, err := e.routeXAIVideoRetrieveLogical(ctx, fb, requestID, skip, opts)
		if err != nil {
			continue
		}
		if resp != nil {
			if upstream.ShouldRetryUpstream(resp.StatusCode) {
				upstream.DrainBody(resp)
				continue
			}
			return resp, nil
		}
	}

	if last != nil {
		lastSnap.apply(ctx)
		return last, nil
	}
	if firstForwardErr != nil {
		return nil, fmt.Errorf("cannot route xAI video retrieve for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// allAccountsBreakerOpenResponse is returned when every account for the model is in 429 cooldown and no request was sent upstream.
func allAccountsBreakerOpenResponse(logical string) *http.Response {
	body := fmt.Sprintf(
		`{"error":{"code":429,"message":"all upstream accounts in rate-limit cooldown","status":"RESOURCE_EXHAUSTED","model":%q}}`+"\n",
		logical,
	)
	return &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Status:     http.StatusText(http.StatusTooManyRequests),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{"Content-Type": []string{"application/json; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
