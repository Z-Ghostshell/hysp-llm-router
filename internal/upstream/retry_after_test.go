package upstream

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfterSeconds(t *testing.T) {
	r := &http.Response{Header: http.Header{"Retry-After": []string{"5"}}}
	if d := ParseRetryAfter(r); d != 5*time.Second {
		t.Fatalf("got %v want 5s", d)
	}
}

func TestParseRetryAfterEmpty(t *testing.T) {
	r := &http.Response{Header: http.Header{}}
	if d := ParseRetryAfter(r); d != 0 {
		t.Fatalf("got %v want 0", d)
	}
}

func TestParseRetryAfterHTTPDate(t *testing.T) {
	// One minute in the future, RFC1123
	future := time.Now().UTC().Add(90 * time.Second)
	r := &http.Response{Header: http.Header{"Retry-After": []string{future.Format(time.RFC1123)}}}
	d := ParseRetryAfter(r)
	if d < 80*time.Second || d > 100*time.Second {
		t.Fatalf("expected ~90s, got %v", d)
	}
}
