package api

import (
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"testing"
)

func TestBytesPerSecInt(t *testing.T) {
	t.Parallel()
	if got := bytesPerSecInt(123.456); got != 123 {
		t.Fatalf("got %v want 123", got)
	}
	if got := bytesPerSecInt(123.5); got != 124 {
		t.Fatalf("got %v want 124", got)
	}
	if got := bytesPerSecInt(math.NaN()); got != 0 {
		t.Fatalf("nan: got %v", got)
	}
}

func TestFormatBytesPerSec(t *testing.T) {
	t.Parallel()
	cases := []struct {
		bps  float64
		want string
	}{
		{0, "0.00 B/s"},
		{100, "100.00 B/s"},
		{1023.99, "1023.99 B/s"},
		{1024, "1.00 KiB/s"},
		{1536, "1.50 KiB/s"},
		{1024 * 1024, "1.00 MiB/s"},
		{1024 * 1024 * 1024, "1.00 GiB/s"},
		{-1, "0.00 B/s"},
	}
	for _, tc := range cases {
		if got := formatBytesPerSec(tc.bps); got != tc.want {
			t.Errorf("formatBytesPerSec(%v) = %q want %q", tc.bps, got, tc.want)
		}
	}
}

func TestMaybeWrapStreamProgress_nonSSE(t *testing.T) {
	t.Parallel()
	r := io.NopCloser(strings.NewReader("x"))
	resp := &http.Response{
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
	out := maybeWrapStreamProgress(r, slog.Default(), "/v1/chat/completions", "m", resp, "")
	if out != r {
		t.Fatalf("expected same reader for non-SSE")
	}
}

func TestMaybeWrapStreamProgress_SSE(t *testing.T) {
	t.Parallel()
	r := io.NopCloser(strings.NewReader("data: x\n\n"))
	resp := &http.Response{
		Header: http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	out := maybeWrapStreamProgress(r, slog.Default(), "/v1/chat/completions", "m", resp, "")
	if out == r {
		t.Fatalf("expected wrapped reader for SSE")
	}
	_ = out.Close()
}
