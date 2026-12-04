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

// AllowedLTXNativeSegments are valid path segments after /v1/native/ltx/.
var AllowedLTXNativeSegments = map[string]struct{}{
	"text-to-video":  {},
	"image-to-video": {},
	"audio-to-video": {},
	"extend":         {},
	"retake":         {},
}

func modelHasLTXRouting(idx *config.Index, m config.Model) bool {
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		if upstream.KindSupportsLTX(eff) {
			return true
		}
	}
	return false
}

func (e *Engine) prepareLTXBody(body []byte) (logical string, raw []byte, err error) {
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
	if mm, ok := e.idx.Models["ltx-2-fast"]; ok && config.ModelHasVideoCapability(mm) && modelHasLTXRouting(e.idx, mm) {
		raw, err = ReplaceModel(raw, "ltx-2-fast")
		return "ltx-2-fast", raw, err
	}
	var candidates []string
	for mid, mm := range e.idx.Models {
		if modelHasLTXRouting(e.idx, mm) {
			candidates = append(candidates, mid)
		}
	}
	sort.Strings(candidates)
	if len(candidates) != 1 {
		return "", nil, fmt.Errorf("missing model in JSON body")
	}
	raw, err = ReplaceModel(raw, candidates[0])
	return candidates[0], raw, err
}

// RouteLTX proxies POST JSON to Lightricks LTX for segment (e.g. text-to-video).
func (e *Engine) RouteLTX(ctx context.Context, segment string, body []byte, affinityKey string) (*http.Response, error) {
	logical, raw, err := e.prepareLTXBody(body)
	if err != nil {
		return nil, err
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	if !config.ModelHasVideoCapability(m) {
		return nil, fmt.Errorf("model %q must have video capability for LTX native", logical)
	}
	if !modelHasLTXRouting(e.idx, m) {
		return nil, fmt.Errorf("model %q does not route to kind ltx", logical)
	}
	opts := routeOpts{
		allowFallbacks:  config.EffectiveAllowFallbacks(m, nil),
		fallbackTimeout: config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:     affinityKey,
	}
	return e.routeLTXLogical(ctx, logical, segment, raw, nil, opts)
}

func (e *Engine) routeLTXLogical(ctx context.Context, logical string, segment string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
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
		if !upstream.KindSupportsLTX(eff) {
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
		bodyFwd, err := ReplaceModel(append([]byte(nil), rawBody...), upstreamName)
		if err != nil {
			gate.Release()
			continue
		}

		rawURL, ok := upstream.LTXURL(rpFwd, segment)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardLTX(ctx, e.client, rpFwd, rawURL, bodyFwd)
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
			resp, err := e.routeLTXLogical(ctx, fb, segment, rawBody, skip, opts)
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
		resp, err := e.routeLTXLogical(ctx, fb, segment, rawBody, skip, opts)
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
		return nil, fmt.Errorf("cannot route LTX for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}
