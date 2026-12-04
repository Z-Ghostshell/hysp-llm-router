package api

import (
	"io"
	"net/http"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
)

// The account voice routes only mount when the voices registry (a Postgres-backed
// store) is configured. The api test harness runs without a database, so here we
// assert the gating: without the store the routes are absent (404), and the
// ownership/visibility scoping the routes rely on is covered by the pure-logic
// tests in voices_test.go. Full route flow requires a live database, matching the
// convention for every other account/usage route in this package.

func TestAccountVoices_routesAbsentWithoutStore(t *testing.T) {
	ts := accountAPITestServer(t) // NewServer(..., voiceStore=nil)
	t.Cleanup(ts.Close)

	plain, _, _, _, err := accounts.GenerateKey(accounts.KeyKindAdmin)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/v1/account/voices"},
		{http.MethodPost, "/v1/account/voices"},
		{http.MethodPost, "/v1/account/voices:design"},
		{http.MethodGet, "/v1/account/voices/system"},
		{http.MethodGet, "/v1/account/voices/abc"},
		{http.MethodPatch, "/v1/account/voices/abc"},
		{http.MethodDelete, "/v1/account/voices/abc"},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req, err := http.NewRequest(c.method, ts.URL+c.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+plain)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			// Route not registered → Go's ServeMux returns 404.
			if res.StatusCode != http.StatusNotFound {
				b, _ := io.ReadAll(res.Body)
				t.Fatalf("status = %d, want 404 (route absent without store); body = %q", res.StatusCode, b)
			}
		})
	}
}
