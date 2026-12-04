package upstream

import (
	"strings"
	"testing"
)

func TestURLForLog_redactsKey(t *testing.T) {
	raw := "https://example.googleapis.com/foo?key=supersecret123&foo=bar"
	got := URLForLog(raw)
	if strings.Contains(got, "supersecret123") {
		t.Fatalf("URLForLog leaked secret key: %q", got)
	}
	if !strings.Contains(got, "***") && !strings.Contains(got, "%2A%2A%2A") {
		t.Fatalf("expected redacted marker (***), got %q", got)
	}
	if !strings.Contains(got, "foo=bar") {
		t.Fatalf("expected non-sensitive foo=bar retained, got %q", got)
	}
}
