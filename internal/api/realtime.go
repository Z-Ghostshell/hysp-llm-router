package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// ---------------------------------------------------------------------------
// Metrics
// ---------------------------------------------------------------------------

var (
	realtimeConnectionsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_realtime_connections_total",
			Help: "Total WebSocket Realtime connections by model, provider, and outcome.",
		},
		[]string{"model", "provider", "status"},
	)
	realtimeActiveConns = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_realtime_active_connections",
			Help: "Currently active Realtime WebSocket sessions.",
		},
		[]string{"model", "provider"},
	)
	realtimeBytesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_realtime_bytes_total",
			Help: "Total bytes relayed through Realtime WebSocket proxy.",
		},
		[]string{"model", "provider", "direction"},
	)
	realtimeSessionDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hysp_llm_router_realtime_session_duration_seconds",
			Help:    "Duration of Realtime WebSocket sessions.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1800},
		},
		[]string{"model"},
	)
)

// ---------------------------------------------------------------------------
// Connection registry (for graceful shutdown)
// ---------------------------------------------------------------------------

type realtimeConn struct {
	cancel context.CancelFunc
}

type realtimeRegistry struct {
	mu    sync.Mutex
	conns map[*realtimeConn]struct{}
}

func newRealtimeRegistry() *realtimeRegistry {
	return &realtimeRegistry{conns: make(map[*realtimeConn]struct{})}
}

func (r *realtimeRegistry) add(c *realtimeConn) {
	r.mu.Lock()
	r.conns[c] = struct{}{}
	r.mu.Unlock()
}

func (r *realtimeRegistry) remove(c *realtimeConn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

// drainAll cancels all active sessions and waits up to timeout for them to finish.
func (r *realtimeRegistry) drainAll() {
	r.mu.Lock()
	for c := range r.conns {
		c.cancel()
	}
	r.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

func realtimeAcceptOptions(providerKind string) *websocket.AcceptOptions {
	if providerKind == "vertexai-native" {
		// Vertex Live: clients do not use OpenAI's "realtime" subprotocol.
		return &websocket.AcceptOptions{}
	}
	return &websocket.AcceptOptions{Subprotocols: []string{"realtime"}}
}

func (s *Server) handleRealtime(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" {
		s.jsonError(w, http.StatusBadRequest, "missing ?model= query parameter")
		return
	}

	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))

	// Route: pick upstream account.
	routeCtx, routeCancel := context.WithTimeout(r.Context(), s.cfg.Defaults.RealtimeDialTimeout)
	defer routeCancel()

	route, err := s.engine.RouteRealtime(routeCtx, model, affinityKey)
	if err != nil {
		s.log.Warn("realtime route", "model", model, "error", err)
		realtimeConnectionsTotal.WithLabelValues(model, "", "rejected").Inc()
		s.writeRouteError(w, err)
		return
	}
	providerID := route.Provider.ID

	// Accept inbound WebSocket before dialing upstream so we can send a
	// clean Close frame if upstream dial fails.
	// OpenAI Realtime clients use subprotocol "realtime". Vertex Live clients
	// typically negotiate no subprotocol (transparent Bidi JSON).
	clientConn, err := websocket.Accept(w, r, realtimeAcceptOptions(route.Provider.Kind))
	if err != nil {
		s.log.Warn("realtime accept", "model", model, "error", err)
		route.Gate.Release()
		realtimeConnectionsTotal.WithLabelValues(model, providerID, "failed").Inc()
		return
	}

	// Dial upstream.
	dialCtx, dialCancel := context.WithTimeout(context.Background(), s.cfg.Defaults.RealtimeDialTimeout)
	defer dialCancel()

	upstreamConn, err := upstream.DialRealtime(dialCtx, route.Provider, route.UpstreamName)
	if err != nil {
		s.log.Warn("realtime upstream dial", "model", model, "provider", providerID, "error", err)
		route.Gate.Release()
		realtimeConnectionsTotal.WithLabelValues(model, providerID, "failed").Inc()
		_ = clientConn.Close(websocket.StatusTryAgainLater, "upstream unavailable")
		return
	}

	// Session context: bounded by max duration.
	sessionCtx, sessionCancel := context.WithTimeout(context.Background(), s.cfg.Defaults.RealtimeMaxDuration)

	// Register for graceful shutdown.
	rc := &realtimeConn{cancel: sessionCancel}
	s.rtRegistry.add(rc)

	realtimeConnectionsTotal.WithLabelValues(model, providerID, "connected").Inc()
	realtimeActiveConns.WithLabelValues(model, providerID).Inc()

	clientConn.SetReadLimit(s.cfg.Defaults.RealtimeMaxMsgSize)
	upstreamConn.SetReadLimit(s.cfg.Defaults.RealtimeMaxMsgSize)

	start := time.Now()
	s.log.Info("realtime.connected",
		"model", model,
		"upstream_model", route.UpstreamName,
		"provider", providerID,
	)

	// Run the proxy in the background -- the HTTP handler returns immediately
	// after the WebSocket upgrade.
	go func() {
		defer sessionCancel()
		defer s.rtRegistry.remove(rc)
		defer route.Gate.Release()
		defer realtimeActiveConns.WithLabelValues(model, providerID).Dec()
		defer func() {
			dur := time.Since(start).Seconds()
			realtimeSessionDuration.WithLabelValues(model).Observe(dur)
		}()

		stats := proxyWS(sessionCtx, clientConn, upstreamConn, s.cfg.Defaults.RealtimeIdleTimeout)

		realtimeBytesTotal.WithLabelValues(model, providerID, "client_to_upstream").Add(float64(stats.bytesUp))
		realtimeBytesTotal.WithLabelValues(model, providerID, "upstream_to_client").Add(float64(stats.bytesDown))

		s.log.Info("realtime.disconnected",
			"model", model,
			"upstream_model", route.UpstreamName,
			"provider", providerID,
			"duration_s", int(time.Since(start).Seconds()),
			"frames_up", stats.framesUp,
			"frames_down", stats.framesDown,
			"bytes_up", stats.bytesUp,
			"bytes_down", stats.bytesDown,
			"close_source", stats.closeSource,
		)
	}()
}

// ---------------------------------------------------------------------------
// Bidirectional WebSocket proxy
// ---------------------------------------------------------------------------

type proxyStats struct {
	framesUp    int64
	framesDown  int64
	bytesUp     int64
	bytesDown   int64
	closeSource string // "client", "upstream", or "idle"
}

func proxyWS(ctx context.Context, client, up *websocket.Conn, idleTimeout time.Duration) proxyStats {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var stats proxyStats
	var closeSourceOnce sync.Once
	setCloseSource := func(src string) {
		closeSourceOnce.Do(func() { stats.closeSource = src })
	}

	// Idle timer: reset on every frame from either direction.
	idle := time.NewTimer(idleTimeout)
	defer idle.Stop()
	resetIdle := func() {
		if !idle.Stop() {
			select {
			case <-idle.C:
			default:
			}
		}
		idle.Reset(idleTimeout)
	}

	// Goroutine: idle timeout monitor.
	go func() {
		select {
		case <-idle.C:
			setCloseSource("idle")
			cancel()
		case <-ctx.Done():
		}
	}()

	// Keepalive pings in both directions.
	go keepalive(ctx, client, 30*time.Second)
	go keepalive(ctx, up, 30*time.Second)

	var wg sync.WaitGroup
	wg.Add(2)

	// client -> upstream
	go func() {
		defer wg.Done()
		relay(ctx, client, up, &stats.framesUp, &stats.bytesUp, resetIdle)
		setCloseSource("client")
		cancel()
	}()

	// upstream -> client
	go func() {
		defer wg.Done()
		relay(ctx, up, client, &stats.framesDown, &stats.bytesDown, resetIdle)
		setCloseSource("upstream")
		cancel()
	}()

	wg.Wait()

	// Close both connections. Forward close status when available.
	_ = client.Close(websocket.StatusNormalClosure, "session ended")
	_ = up.Close(websocket.StatusNormalClosure, "session ended")

	return stats
}

// relay copies frames from src to dst until ctx is cancelled or an error occurs.
func relay(ctx context.Context, src, dst *websocket.Conn, frames, bytes *int64, onFrame func()) {
	for {
		typ, r, err := src.Reader(ctx)
		if err != nil {
			maybeForwardClose(err, dst)
			return
		}
		w, err := dst.Writer(ctx, typ)
		if err != nil {
			return
		}
		n, err := io.Copy(w, r)
		if err != nil {
			return
		}
		if err := w.Close(); err != nil {
			return
		}
		atomic.AddInt64(frames, 1)
		atomic.AddInt64(bytes, n)
		onFrame()
	}
}

// maybeForwardClose extracts a WebSocket close status from err and sends it to the peer.
func maybeForwardClose(err error, peer *websocket.Conn) {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		_ = peer.Close(ce.Code, ce.Reason)
	}
}

// keepalive sends periodic pings until ctx is cancelled.
func keepalive(ctx context.Context, conn *websocket.Conn, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, 10*time.Second)
			if err := conn.Ping(pingCtx); err != nil {
				pingCancel()
				return
			}
			pingCancel()
		}
	}
}
