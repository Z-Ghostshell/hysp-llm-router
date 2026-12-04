package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
)

func TestWebhookDeliversTransitions(t *testing.T) {
	got := make(chan Event, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var ev Event
		if err := json.Unmarshal(body, &ev); err != nil {
			t.Errorf("decode: %v", err)
		}
		got <- ev
	}))
	defer ts.Close()

	hook := NewWebhook(context.Background(), ts.URL, quietLogger())
	defer hook.Close()

	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 99 }),
	}}}
	e := New(q, nil, Options{InstanceID: "dev", Logger: quietLogger(), Notify: hook.Notify})
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	e.Evaluate(t0.Add(5 * time.Minute))

	select {
	case ev := <-got:
		if ev.RuleID != RuleQuotaUtilization || ev.State != stateFiring || ev.InstanceID != "dev" {
			t.Fatalf("delivered %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification arrived")
	}
}

func TestWebhookFailureDoesNotAffectEvaluation(t *testing.T) {
	// The whole point of the webhook being optional: a dead endpoint costs its
	// own deliveries and nothing else.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	ts.Close()

	hook := NewWebhook(context.Background(), ts.URL, quietLogger())
	defer hook.Close()

	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 99 }),
	}}}
	e := New(q, nil, Options{InstanceID: "dev", Logger: quietLogger(), Notify: hook.Notify})
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(5 * time.Minute)); firing(evs, RuleQuotaUtilization) == nil {
		t.Fatalf("evaluation must not depend on the webhook: %+v", evs)
	}
	if got := len(e.State().Firing); got != 1 {
		t.Fatalf("firing = %d", got)
	}
}

func TestNoWebhookConfiguredIsSafeToWire(t *testing.T) {
	var hook *Webhook
	if h := NewWebhook(context.Background(), "", quietLogger()); h != nil {
		t.Fatal("a blank url should produce no webhook")
	}
	// Notify is wired unconditionally in main, so it has to tolerate the nil.
	hook.Notify(Event{RuleID: "x"})
	hook.Close()
}
