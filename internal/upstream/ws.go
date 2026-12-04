package upstream

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// http11Client is an *http.Client that never negotiates HTTP/2.
// Some hosts return errors when a WebSocket upgrade arrives over HTTP/2 (ALPN "h2").
// Set provider http1_only: true when dialing those endpoints.
var http11Client = &http.Client{
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{
			NextProtos: []string{"http/1.1"},
		},
		ForceAttemptHTTP2:   false,
		TLSNextProto:        make(map[string]func(string, *tls.Conn) http.RoundTripper),
		DialContext:         (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 15 * time.Second,
	},
}

// DialRealtime opens a WebSocket connection to the upstream Realtime API.
// The caller owns the returned connection and must close it.
func DialRealtime(ctx context.Context, p config.ResolvedProvider, model string) (*websocket.Conn, error) {
	u, err := RealtimeWebSocketForProvider(p, model)
	if err != nil {
		return nil, fmt.Errorf("build realtime URL: %w", err)
	}

	opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
	switch p.Kind {
	case "openai":
		if strings.EqualFold(p.AuthHeader, "api-key") {
			opts.HTTPHeader.Set("api-key", p.APIKey)
		} else {
			opts.HTTPHeader.Set("Authorization", "Bearer "+p.APIKey)
		}
		if p.HTTP1Only {
			opts.HTTPClient = http11Client
		}
		opts.Subprotocols = []string{"realtime"}
	case "vertexai-native":
		// API key is on the WSS query string (same as other Vertex REST in this router).
		if p.APIKey == "" {
			return nil, fmt.Errorf("dial vertex live: missing API key for provider %q", p.ID)
		}
		// No Sec-WebSocket-Protocol; not OpenAI Realtime.
	default:
		return nil, fmt.Errorf("dial realtime: unsupported provider kind %q", p.Kind)
	}

	conn, _, err := websocket.Dial(ctx, u, opts)
	if err != nil {
		return nil, fmt.Errorf("dial upstream realtime %s: %w", u, err)
	}
	return conn, nil
}
