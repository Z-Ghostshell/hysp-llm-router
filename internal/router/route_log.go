package router

import (
	"context"
	"sync/atomic"
	"time"
)

type routeLogCtxKey struct{}

// RouteLog is populated on successful routing for access logs (see api.Server.withObservability).
type RouteLog struct {
	RequestID     string // per-inbound-request id set by HTTP middleware for log correlation
	LogicalModel  string // logical model id from config / request
	UpstreamModel string // model name sent to the vendor API
	ProviderID    string // YAML provider id (e.g. glm-prod, gemini-native-a)
	ProviderKind  string // openai, anthropic, google, google-native
	Stream        bool
	AffinityKey   string // opaque key from X-Route-Affinity when set
	Pinned        bool   // in-memory operator pin selected this account

	QueueWaitMs       int64 // accumulated gate wait across account retries (ms)
	UpstreamHeadersMs int64 // dispatch to upstream response headers (ms)

	PromptBytes     int64 // inbound body bytes used for TPM estimation
	MaxOutputTokens int   // max_tokens / max_completion_tokens / max_output_tokens when set
	EstimatedTokens int64 // TPM estimate used at admission
	gate            *Gate
	est             *tokenEstimator // this routing row's estimator; the gate may be shared
	tpmID           uint64
	reconciled      atomic.Bool

	ttfbMs        atomic.Int64 // dispatch to first upstream body byte (ms)
	firstByteNano atomic.Int64 // absolute time of first upstream body byte
}

// TTFBMs returns dispatch-to-first-byte latency in milliseconds (0 if not yet observed).
func (rl *RouteLog) TTFBMs() int64 {
	if rl == nil {
		return 0
	}
	return rl.ttfbMs.Load()
}

// FirstByteAt returns when the first upstream body byte was read, or zero if not yet observed.
func (rl *RouteLog) FirstByteAt() time.Time {
	if rl == nil {
		return time.Time{}
	}
	ns := rl.firstByteNano.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (rl *RouteLog) recordFirstByte(dispatch time.Time) {
	if rl == nil {
		return
	}
	now := time.Now()
	if rl.firstByteNano.CompareAndSwap(0, now.UnixNano()) {
		rl.ttfbMs.Store(now.Sub(dispatch).Milliseconds())
	}
}

// WithRouteLog attaches a RouteLog pointer to ctx; handlers pass ctx to the engine.
func WithRouteLog(ctx context.Context, rl *RouteLog) context.Context {
	return context.WithValue(ctx, routeLogCtxKey{}, rl)
}

// RouteLogFrom returns the RouteLog pointer from ctx, or nil.
func RouteLogFrom(ctx context.Context) *RouteLog {
	if v := ctx.Value(routeLogCtxKey{}); v != nil {
		return v.(*RouteLog)
	}
	return nil
}

func recordRouteLog(ctx context.Context, logical, upstream, providerID, kind string, stream bool, affinityKey string) {
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.LogicalModel = logical
		rl.UpstreamModel = upstream
		rl.ProviderID = providerID
		rl.ProviderKind = kind
		rl.Stream = stream
		rl.AffinityKey = affinityKey
	}
}

func recordUpstreamHeadersMs(ctx context.Context, ms int64) {
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.UpstreamHeadersMs = ms
	}
}

func attachAdmissionHints(ctx context.Context, rawBody []byte) {
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.PromptBytes = int64(len(rawBody))
		rl.MaxOutputTokens = ExtractMaxOutputTokens(rawBody)
	}
}

// ObserveTokens implements usage.TokenObserver. It is called from the usage tap
// after a response body is parsed. Safe to call more than once.
func (rl *RouteLog) ObserveTokens(input, output int, reported bool) {
	if rl == nil || !rl.reconciled.CompareAndSwap(false, true) {
		return
	}
	if rl.gate == nil {
		return
	}
	if reported && (input > 0 || output > 0) {
		rl.gate.adjustTPM(rl.tpmID, int64(input)+int64(output))
		rl.gate.observeEstimate(rl.est, rl.PromptBytes, input, output, true, rl.EstimatedTokens)
		return
	}
	rl.gate.observeEstimate(rl.est, rl.PromptBytes, input, output, false, rl.EstimatedTokens)
}

// routeMetaSnapshot captures routing for the last retryable upstream response (returned when all accounts exhausted retries).
type routeMetaSnapshot struct {
	Logical  string
	Upstream string
	Provider string
	Kind     string
	Stream   bool
	Affinity string
	Valid    bool
}

func (s *routeMetaSnapshot) set(logical, upstream, provider, kind string, stream bool, affinity string) {
	s.Logical = logical
	s.Upstream = upstream
	s.Provider = provider
	s.Kind = kind
	s.Stream = stream
	s.Affinity = affinity
	s.Valid = true
}

func (s *routeMetaSnapshot) apply(ctx context.Context) {
	if !s.Valid {
		return
	}
	recordRouteLog(ctx, s.Logical, s.Upstream, s.Provider, s.Kind, s.Stream, s.Affinity)
}
