package router

import (
	"context"
	"log/slog"
)

func upstreamLogPrefixArgs(ctx context.Context, logical, provider, upstreamModel, providerKind string) []any {
	args := []any{
		"model", logical,
		"provider", provider,
		"upstream_model", upstreamModel,
		"provider_kind", providerKind,
	}
	if rl := RouteLogFrom(ctx); rl != nil && rl.RequestID != "" {
		args = append([]any{"req_id", rl.RequestID}, args...)
	}
	return args
}

// logUpstreamDispatch emits immediately before client.Do to the vendor.
func logUpstreamDispatch(ctx context.Context, logical, provider, upstreamModel, providerKind string, stream bool, poolIndex int, upstreamURLForLog string) {
	args := upstreamLogPrefixArgs(ctx, logical, provider, upstreamModel, providerKind)
	args = append(args,
		"stream", stream,
		"pool_index", poolIndex,
		"upstream_request_url", upstreamURLForLog,
	)
	if rl := RouteLogFrom(ctx); rl != nil && rl.Pinned {
		args = append(args, "route_pin", true)
	}
	slog.Info("route.upstream_dispatch", args...)
}

// logUpstreamResponseHeaders emits when upstream HTTP headers are received (before body streaming).
// Non-stream 2xx responses log at Debug; stream=true or non-2xx at Info.
func logUpstreamResponseHeaders(ctx context.Context, logical, provider, upstreamModel, providerKind string, status int, stream bool, upstreamHeadersMs int64, poolIndex int, upstreamURLForLog string) {
	args := upstreamLogPrefixArgs(ctx, logical, provider, upstreamModel, providerKind)
	args = append(args,
		"status", status,
		"stream", stream,
		"upstream_headers_ms", upstreamHeadersMs,
		"pool_index", poolIndex,
		"upstream_request_url", upstreamURLForLog,
	)
	if !stream && status >= 200 && status < 300 {
		slog.Debug("route.upstream_response_headers", args...)
	} else {
		slog.Info("route.upstream_response_headers", args...)
	}
}

// logUpstreamRetry logs a retry-worthy upstream HTTP response status.
// extras are optional alternating key/value pairs for slog (e.g. "action", "predictLongRunning").
func logUpstreamRetry(ctx context.Context, logical, provider, upstreamModel, providerKind string, statusCode int, upstreamHeadersMs int64, poolIndex int, upstreamURLForLog string, extras ...any) {
	args := upstreamLogPrefixArgs(ctx, logical, provider, upstreamModel, providerKind)
	args = append(args,
		"status_code", statusCode,
		"upstream_headers_ms", upstreamHeadersMs,
		"pool_index", poolIndex,
		"upstream_request_url", upstreamURLForLog,
	)
	args = append(args, extras...)
	slog.Warn("route.upstream_retry", args...)
}

// logFirstByteTimeout logs streaming first-byte timeout after upstream returned 200 headers.
// extras are optional alternating key/value pairs for slog.
func logFirstByteTimeout(ctx context.Context, logical, provider, upstreamModel, providerKind string, fallbackTimeout string, upstreamHeadersMs int64, poolIndex int, extras ...any) {
	args := upstreamLogPrefixArgs(ctx, logical, provider, upstreamModel, providerKind)
	args = append(args,
		"fallback_timeout", fallbackTimeout,
		"upstream_headers_ms", upstreamHeadersMs,
		"pool_index", poolIndex,
	)
	args = append(args, extras...)
	slog.Warn("route.first_byte_timeout", args...)
}

// logUpstreamForwardError logs a client.Do / Forward* failure before any HTTP response headers.
// attempt is 1-based (use 1 when the route path does not retry transport errors).
func logUpstreamForwardError(ctx context.Context, logical, provider, upstreamModel, providerKind string, elapsedMs int64, attempt, poolIndex int, err error, upstreamURLForLog string, extras ...any) {
	args := upstreamLogPrefixArgs(ctx, logical, provider, upstreamModel, providerKind)
	args = append(args,
		"elapsed_ms", elapsedMs,
		"attempt", attempt,
		"pool_index", poolIndex,
		"upstream_request_url", upstreamURLForLog,
		"error", err.Error(),
	)
	args = append(args, extras...)
	slog.Warn("route.upstream_forward_error", args...)
}
