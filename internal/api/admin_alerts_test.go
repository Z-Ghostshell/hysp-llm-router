package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/alerts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
)

type stubQuotas struct{ snap quotastats.Snapshot }

func (s stubQuotas) Snapshot() quotastats.Snapshot { return s.snap }

type alertsResponse struct {
	Enabled          bool   `json:"enabled"`
	InstanceID       string `json:"instance_id"`
	Interval         string `json:"interval"`
	HistoryAvailable bool   `json:"history_available"`
	Firing           []struct {
		RuleID   string  `json:"rule_id"`
		Severity string  `json:"severity"`
		Subject  string  `json:"subject"`
		Summary  string  `json:"summary"`
		Value    float64 `json:"value"`
	} `json:"firing"`
	History []alerts.Event `json:"history"`
	Rules   []struct {
		ID          string  `json:"id"`
		Severity    string  `json:"severity"`
		ForSeconds  float64 `json:"for_seconds"`
		Description string  `json:"description"`
	} `json:"rules"`
}

func getAlerts(t *testing.T, ts *httptest.Server, query string) alertsResponse {
	t.Helper()
	res, err := http.Get(ts.URL + "/v1/admin/alerts" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d body = %q", res.StatusCode, b)
	}
	var out alertsResponse
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// alertTestServer builds a router with an evaluator over a fixed snapshot, then
// runs enough passes to get the alerts past their debounce windows.
func alertTestServer(t *testing.T, snap quotastats.Snapshot, fleet peersync.FleetStatus) *httptest.Server {
	t.Helper()
	srv := quotaTestBackend(t, true)
	ev := alerts.New(stubQuotas{snap: snap}, stubPeers{status: fleet}, alerts.Options{
		InstanceID: "test-instance",
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t0 := time.Unix(1700000000, 0)
	ev.Evaluate(t0)
	ev.Evaluate(t0.Add(15 * time.Minute))
	srv.AttachAlerts(ev)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts
}

type stubPeers struct{ status peersync.FleetStatus }

func (s stubPeers) Status() peersync.FleetStatus { return s.status }

func TestAdminAlerts_reportsWhatIsFiringWithTheCatalog(t *testing.T) {
	ts := alertTestServer(t, quotastats.Snapshot{
		InstanceID: "test-instance",
		Quotas: []quotastats.QuotaState{{
			QuotaKey: "azure/gpt", MaxRPM: 100, RPMInWindow: 98,
			LocalRPMInWindow: 20, PeerRPMInWindow: 78,
		}},
	}, peersync.FleetStatus{})

	out := getAlerts(t, ts, "")
	if !out.Enabled || out.InstanceID != "test-instance" {
		t.Fatalf("response = %+v", out)
	}
	if len(out.Firing) != 1 || out.Firing[0].RuleID != alerts.RuleQuotaUtilization {
		t.Fatalf("firing = %+v", out.Firing)
	}
	// The summary has to say where the traffic came from: on a shared quota the
	// first question is whether this instance caused it.
	if got := out.Firing[0].Summary; !strings.Contains(got, "other instances") {
		t.Fatalf("summary = %q", got)
	}
	if len(out.Rules) == 0 {
		t.Fatal("the catalog should be served so a UI can explain an alert")
	}
	for _, r := range out.Rules {
		if r.Description == "" || r.ForSeconds <= 0 {
			t.Fatalf("rule = %+v", r)
		}
	}
}

func TestAdminAlerts_saysHistoryIsUnavailableWithoutADatabase(t *testing.T) {
	ts := alertTestServer(t, quotastats.Snapshot{InstanceID: "test-instance"}, peersync.FleetStatus{})
	out := getAlerts(t, ts, "")
	if out.HistoryAvailable {
		t.Fatal("no database means no history")
	}
	if out.History == nil {
		t.Fatal("history should be an empty list, not null, so clients need no special case")
	}
}

func TestAdminAlerts_answersWhenEvaluationIsOff(t *testing.T) {
	ts := quotaTestServer(t, false)
	out := getAlerts(t, ts, "")
	// "Nothing is being watched" is itself the answer most often being checked,
	// so this is a 200 with enabled: false rather than an error.
	if out.Enabled {
		t.Fatalf("response = %+v", out)
	}
	if len(out.Firing) != 0 {
		t.Fatalf("firing = %+v", out.Firing)
	}
	if out.InstanceID != "test-instance" {
		t.Fatalf("instance_id = %q, want the configured id even with no evaluator", out.InstanceID)
	}
}

func TestAdminAlerts_rejectsABadLimit(t *testing.T) {
	ts := alertTestServer(t, quotastats.Snapshot{InstanceID: "test-instance"}, peersync.FleetStatus{})
	res, err := http.Get(ts.URL + "/v1/admin/alerts?limit=nope")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.StatusCode)
	}
}

func TestAdminAlerts_criticalPeerAlertLeads(t *testing.T) {
	ts := alertTestServer(t, quotastats.Snapshot{
		InstanceID: "test-instance",
		Quotas: []quotastats.QuotaState{{
			QuotaKey: "azure/gpt", MaxRPM: 100, RPMInWindow: 98, LocalRPMInWindow: 98,
		}},
	}, peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 300, LastError: "i/o timeout"},
	}})

	out := getAlerts(t, ts, "")
	if len(out.Firing) < 2 {
		t.Fatalf("expected both a quota and a peer alert: %+v", out.Firing)
	}
	if out.Firing[0].RuleID != alerts.RulePeerStale || out.Firing[0].Severity != "critical" {
		t.Fatalf("the critical peer alert must come first: %+v", out.Firing)
	}
}
