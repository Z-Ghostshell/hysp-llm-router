package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

func modelHasMistralOCRRouting(idx *config.Index, m config.Model) bool {
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		if upstream.KindSupportsMistralOCR(rp, eff) {
			return true
		}
	}
	return false
}

// RouteOCR proxies POST /v1/ocr (Azure Mistral Document AI OCR JSON API).
func (e *Engine) RouteOCR(ctx context.Context, body []byte, affinityKey string) (*http.Response, error) {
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
		return nil, fmt.Errorf("model %q is not supported for OCR", modelAuto)
	}
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}
	if !config.ModelHasOCRCapability(m) {
		return nil, fmt.Errorf("model %q must have ocr capability", logical)
	}
	if !modelHasMistralOCRRouting(e.idx, m) {
		return nil, fmt.Errorf("model %q does not route to a Mistral OCR provider", logical)
	}
	opts := routeOpts{
		allowFallbacks:  config.EffectiveAllowFallbacks(m, fields.AllowFallbacks),
		fallbackTimeout: config.EffectiveFallbackTimeout(e.cfg, m, 0, false),
		affinityKey:     affinityKey,
	}
	return e.routeOCRLogical(ctx, logical, raw, nil, opts)
}

func (e *Engine) routeOCRLogical(ctx context.Context, logical string, rawBody []byte, skip map[string]bool, opts routeOpts) (*http.Response, error) {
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
		if !upstream.KindSupportsMistralOCR(rp, eff) {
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
			if firstForwardErr == nil {
				firstForwardErr = err
			}
			continue
		}

		rawURL, ok := upstream.MistralOCRURL(rpFwd)
		if !ok {
			gate.Release()
			continue
		}
		upURL := upstream.URLForLog(rawURL)
		logUpstreamDispatch(ctx, logical, acc.Provider, upstreamName, eff, false, ii, upURL)
		upstreamStart := time.Now()
		resp, err := upstream.ForwardMistralOCR(ctx, e.client, rpFwd, rawURL, bodyFwd)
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
			resp, err := e.routeOCRLogical(ctx, fb, rawBody, skip, opts)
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
		resp, err := e.routeOCRLogical(ctx, fb, rawBody, skip, opts)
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
		return nil, fmt.Errorf("cannot route OCR for model %q: %w", logical, firstForwardErr)
	}
	return nil, fmt.Errorf("exhausted upstream targets for model %q", logical)
}
