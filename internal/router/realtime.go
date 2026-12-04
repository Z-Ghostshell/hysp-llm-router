package router

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// RealtimeRoute is the result of routing a Realtime WebSocket session to an upstream account.
type RealtimeRoute struct {
	Provider     config.ResolvedProvider
	UpstreamName string
	Gate         *Gate
	AccountIdx   int
}

// RouteRealtime selects a single upstream account for a WebSocket Realtime session.
// Routing is performed once at connection time (no mid-session fallback).
// The caller MUST call route.Gate.Release() when the session ends.
func (e *Engine) RouteRealtime(ctx context.Context, logical, affinityKey string) (*RealtimeRoute, error) {
	m, ok := e.idx.Models[logical]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", logical)
	}

	pool := e.pools[logical]
	indices := e.accountIndices(ctx, logical, pool, m.Routing.Accounts, routeOpts{
		allowFallbacks: true,
		affinityKey:    affinityKey,
	})

	for _, ii := range indices {
		acc := m.Routing.Accounts[ii]
		rp := e.idx.Providers[acc.Provider]
		eff := config.EffectiveKind(rp.Provider, acc)
		if !upstream.SupportsRealtime(eff) {
			continue
		}
		rpFwd := config.ResolvedWithKind(rp, eff)

		gate := pool.Gate(ctx, ii)
		if err := gate.Acquire(ctx); err != nil {
			if err == ErrQueueFull {
				continue
			}
			return nil, err
		}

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

		return &RealtimeRoute{
			Provider:     rpFwd,
			UpstreamName: upstreamName,
			Gate:         gate,
			AccountIdx:   ii,
		}, nil
	}

	return nil, ErrCapacityExhausted
}
