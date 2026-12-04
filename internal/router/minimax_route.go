package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

func modelHasMiniMaxRouting(idx *config.Index, m config.Model) bool {
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		if upstream.KindSupportsMiniMax(eff) {
			return true
		}
	}
	return false
}

func (e *Engine) UniqueMiniMaxModel() (string, error) {
	var candidates []string
	for mid, mm := range e.idx.Models {
		if config.ModelHasVideoCapability(mm) && modelHasMiniMaxRouting(e.idx, mm) {
			candidates = append(candidates, mid)
		}
	}
	sort.Strings(candidates)
	if len(candidates) != 1 {
		return "", fmt.Errorf("missing model (pass JSON model or ?model=); %d minimax video models configured", len(candidates))
	}
	return candidates[0], nil
}

func (e *Engine) PrepareMiniMaxBody(body []byte) (logical string, raw []byte, err error) {
	raw = append([]byte(nil), body...)
	var f struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", nil, fmt.Errorf("json: %w", err)
	}
	logical = strings.TrimSpace(f.Model)
	if logical != "" {
		return logical, raw, nil
	}
	logical, err = e.UniqueMiniMaxModel()
	if err != nil {
		return "", nil, err
	}
	raw, err = ReplaceModel(raw, logical)
	return logical, raw, err
}

// RouteMiniMax proxies MiniMax H3 v2 (POST create, GET query/file, DELETE cancel) to kind minimax.
func (e *Engine) RouteMiniMax(ctx context.Context, logical, method, suffix string, body []byte, affinityKey string) (*http.Response, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	if !config.ModelHasVideoCapability(m) {
		return nil, fmt.Errorf("model %q must have video capability for MiniMax v2", logical)
	}
	if !modelHasMiniMaxRouting(e.idx, m) {
		return nil, fmt.Errorf("model %q does not route to kind minimax", logical)
	}
	opts := routeOpts{
		allowFallbacks:  config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout: config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:     affinityKey,
	}
	return e.routeMiniMaxLogical(ctx, logical, method, suffix, body, nil, opts)
}

func (e *Engine) routeMiniMaxLogical(ctx context.Context, logical, method, suffix string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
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
		if !upstream.KindSupportsMiniMax(eff) {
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
		bodyFwd := rawBody
		if len(rawBody) > 0 {
			var err error
			bodyFwd, err = ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
			if err != nil {
				gate.Release()
				continue
			}
		}

		rawURL, ok := upstream.MiniMaxURL(rpFwd, suffix)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardMiniMax(ctx, e.client, rpFwd, method, rawURL, bodyFwd)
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
		if resp.StatusCode == http.StatusTooManyRequests {
			// h3-api queue-full 429 is expected busy, not an account to skip.
			if last != nil {
				upstream.DrainBody(last)
			}
			if resp.Header != nil {
				resp.Header.Set(HeaderRouteAffinity, acc.Provider)
			}
			resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
			recordRouteLog(ctx, logical, upstreamName, acc.Provider, eff, false, opts.affinityKey)
			return resp, nil
		}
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
		if resp.Header != nil {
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
			resp, err := e.routeMiniMaxLogical(ctx, fb, method, suffix, rawBody, skip, opts)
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
		resp, err := e.routeMiniMaxLogical(ctx, fb, method, suffix, rawBody, skip, opts)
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
		return nil, fmt.Errorf("cannot route MiniMax for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}

// ForwardMiniMaxProvider sends one MiniMax request to the provider that owns a task.
// It does not fall back to another account and does not trip the circuit breaker.
// The caller must close the response body, which releases the admission gate.
func (e *Engine) ForwardMiniMaxProvider(ctx context.Context, logical, providerID, method, suffix string, body []byte) (*http.Response, error) {
	if e == nil {
		return nil, fmt.Errorf("no engine")
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	providerID = strings.TrimSpace(providerID)
	accountIdx := -1
	for i, acc := range m.Routing.Accounts {
		if acc.Provider == providerID {
			accountIdx = i
			break
		}
	}
	if accountIdx < 0 {
		return nil, fmt.Errorf("provider %q is not a route for model %q", providerID, logical)
	}
	acc := m.Routing.Accounts[accountIdx]
	rp, ok := e.idx.Providers[acc.Provider]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	}
	eff := config.EffectiveKind(rp.Provider, acc)
	if !upstream.KindSupportsMiniMax(eff) {
		return nil, fmt.Errorf("provider %q is not kind minimax", providerID)
	}
	pool := e.pools[logical]
	if pool == nil {
		return nil, fmt.Errorf("no pool for model %q", logical)
	}
	gate := pool.Gate(ctx, accountIdx)
	if err := gate.Acquire(ctx); err != nil {
		return nil, err
	}
	rpFwd := config.ResolvedWithKind(rp, eff)
	rawURL, ok := upstream.MiniMaxURL(rpFwd, suffix)
	if !ok {
		gate.Release()
		return nil, fmt.Errorf("cannot build MiniMax URL for provider %q", providerID)
	}
	resp, err := upstream.ForwardMiniMax(ctx, e.client, rpFwd, method, rawURL, body)
	if err != nil {
		gate.Release()
		return nil, err
	}
	resp.Body = &gatedBody{ReadCloser: resp.Body, gate: gate}
	return resp, nil
}
