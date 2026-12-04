package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestWriteRouteError(t *testing.T) {
	s := &Server{}
	cases := []struct {
		name   string
		err    error
		status int
		empty  bool
	}{
		{name: "canceled", err: context.Canceled, empty: true},
		{name: "deadline", err: context.DeadlineExceeded, status: http.StatusGatewayTimeout},
		{name: "capacity", err: router.ErrCapacityExhausted, status: http.StatusServiceUnavailable},
		{name: "shutdown", err: router.ErrShuttingDown, status: http.StatusServiceUnavailable},
		{name: "other", err: io.EOF, status: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.writeRouteError(rec, tc.err)
			if tc.empty {
				if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
					t.Fatalf("canceled should write nothing, code=%d body=%q", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != tc.status {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.status, rec.Body.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
		})
	}
}
