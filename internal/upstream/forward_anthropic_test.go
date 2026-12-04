package upstream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestForwardMessages_anthropicAuth(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		authHeader string
		wantHeader string
		wantValue  string
	}{
		{name: "bearer", authHeader: "bearer", wantHeader: "Authorization", wantValue: "Bearer test-key"},
		{name: "x-api-key default", authHeader: "x-api-key", wantHeader: "X-Api-Key", wantValue: "test-key"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotHeader, gotValue string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotHeader = tc.wantHeader
				if tc.wantHeader == "Authorization" {
					gotValue = r.Header.Get("Authorization")
				} else {
					gotValue = r.Header.Get("x-api-key")
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"type":"message","content":[{"type":"text","text":"ok"}]}`))
			}))
			defer srv.Close()

			p := config.ResolvedProvider{
				Provider: config.Provider{Kind: "anthropic", AuthHeader: tc.authHeader},
				APIKey:   "test-key",
			}
			resp, err := ForwardMessages(context.Background(), srv.Client(), p, srv.URL, []byte(`{"model":"claude-haiku-4-5","max_tokens":8,"messages":[]}`))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			if gotValue != tc.wantValue {
				t.Fatalf("auth %s: got %q want %q", gotHeader, gotValue, tc.wantValue)
			}
		})
	}
}

func TestAnthropicMessagesURL_azureFoundry(t *testing.T) {
	base := "https://example.openai.azure.com/anthropic"
	want := base + "/v1/messages"
	if g := AnthropicMessagesURL(base); g != want {
		t.Fatalf("got %q want %q", g, want)
	}
}
