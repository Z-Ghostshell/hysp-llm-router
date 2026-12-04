package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCorsOriginsEffective(t *testing.T) {
	t.Parallel()
	if got := corsOriginsEffective(nil); len(got) != 1 || got[0] != "*" {
		t.Fatalf("nil: got %#v want [\"*\"]", got)
	}
	empty := []string{}
	if got := corsOriginsEffective(empty); got != nil {
		t.Fatalf("empty slice: got %#v want nil", got)
	}
	if got := corsOriginsEffective([]string{"https://a.example"}); len(got) != 1 || got[0] != "https://a.example" {
		t.Fatalf("explicit: got %#v", got)
	}
}

func TestWithCORS_OPTIONS_preflight(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := withCORS([]string{"*"}, mux)

	req := httptest.NewRequest(http.MethodOptions, "/v1/models", nil)
	req.Header.Set("Origin", "https://app.example")
	req.Header.Set("Access-Control-Request-Method", "GET")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status: %d want %d", rr.Code, http.StatusOK)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin: %q want * (allow-all)", got)
	}
	if got := rr.Header().Get("Access-Control-Allow-Headers"); got != "*" {
		t.Fatalf("Access-Control-Allow-Headers: %q want * (allow-all)", got)
	}
}

func TestMergeAllowHeaders(t *testing.T) {
	t.Parallel()
	got := mergeAllowHeaders("Authorization, Content-Type", "x-custom, authorization")
	if !strings.Contains(got, "Authorization") || !strings.Contains(got, "x-custom") {
		t.Fatalf("merge: %q", got)
	}
}

func TestWithCORS_whitelist(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := withCORS([]string{"https://ok.example"}, mux)

	req := httptest.NewRequest(http.MethodOptions, "/v1/models", nil)
	req.Header.Set("Origin", "https://ok.example")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Header().Get("Access-Control-Allow-Origin") != "https://ok.example" {
		t.Fatalf("expected echo origin")
	}

	req2 := httptest.NewRequest(http.MethodOptions, "/v1/models", nil)
	req2.Header.Set("Origin", "https://evil.example")
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin should not get ACAO")
	}
}
