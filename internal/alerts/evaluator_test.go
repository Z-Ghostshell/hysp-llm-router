package alerts

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
)

type fakeQuotas struct{ snap quotastats.Snapshot }

func (f *fakeQuotas) Snapshot() quotastats.Snapshot { return f.snap }

type fakePeers struct{ status peersync.FleetStatus }

func (f *fakePeers) Status() peersync.FleetStatus { return f.status }

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// testEvaluator wires an evaluator over fixtures the test can mutate between
// passes, which is how the state machine gets exercised without a clock.
func testEvaluator(t *testing.T, q *fakeQuotas, p PeerSource) *Evaluator {
	t.Helper()
	return New(q, p, Options{
		InstanceID: "dev",
		Logger:     quietLogger(),
	})
}

func quota(key string, mut func(*quotastats.QuotaState)) quotastats.QuotaState {
	q := quotastats.QuotaState{QuotaKey: key}
	if mut != nil {
		mut(&q)
	}
	return q
}

func firing(evs []Event, ruleID string) *Event {
	for i := range evs {
		if evs[i].RuleID == ruleID && evs[i].State == stateFiring {
			return &evs[i]
		}
	}
	return nil
}

func resolved(evs []Event, ruleID string) *Event {
	for i := range evs {
		if evs[i].RuleID == ruleID && evs[i].State == stateResolved {
			return &evs[i]
		}
	}
	return nil
}

func TestGaugeRuleWaitsOutItsDebounceBeforeFiring(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) {
			s.MaxRPM, s.RPMInWindow = 100, 95
		}),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)

	if evs := e.Evaluate(t0); len(evs) != 0 {
		t.Fatalf("a single pass over threshold must not fire yet: %+v", evs)
	}
	if got := len(e.State().Firing); got != 0 {
		t.Fatalf("firing=%d before the debounce window", got)
	}
	// Still inside the 5m window.
	if evs := e.Evaluate(t0.Add(4 * time.Minute)); len(evs) != 0 {
		t.Fatalf("fired early: %+v", evs)
	}
	evs := e.Evaluate(t0.Add(5 * time.Minute))
	ev := firing(evs, RuleQuotaUtilization)
	if ev == nil {
		t.Fatalf("expected the utilization rule to fire, got %+v", evs)
	}
	if ev.Subject != "azure/gpt" || ev.Value < 0.94 || ev.Value > 0.96 {
		t.Fatalf("event = %+v", ev)
	}
	if ev.Severity != SeverityWarning {
		t.Fatalf("severity = %q", ev.Severity)
	}
	// Firing is reported once, not on every subsequent pass.
	if evs := e.Evaluate(t0.Add(6 * time.Minute)); len(evs) != 0 {
		t.Fatalf("a firing alert must not re-announce itself: %+v", evs)
	}
	if got := e.State().Firing; len(got) != 1 || got[0].RuleID != RuleQuotaUtilization {
		t.Fatalf("state = %+v", got)
	}
}

func TestGaugeRuleResolvesAsSoonAsTheValueComesBack(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 95 }),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	e.Evaluate(t0.Add(5 * time.Minute))

	q.snap.Quotas[0].RPMInWindow = 10
	evs := e.Evaluate(t0.Add(6 * time.Minute))
	if resolved(evs, RuleQuotaUtilization) == nil {
		t.Fatalf("expected a resolve, got %+v", evs)
	}
	if got := len(e.State().Firing); got != 0 {
		t.Fatalf("firing=%d after the value came back", got)
	}
}

func TestGaugeRuleThatBouncesBelowStartsItsDebounceOver(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 95 }),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	e.Evaluate(t0.Add(4 * time.Minute))

	// A dip clears the pending state: only a sustained breach is worth waking
	// somebody for.
	q.snap.Quotas[0].RPMInWindow = 10
	e.Evaluate(t0.Add(4*time.Minute + time.Second))
	q.snap.Quotas[0].RPMInWindow = 95
	if evs := e.Evaluate(t0.Add(5 * time.Minute)); len(evs) != 0 {
		t.Fatalf("the debounce must restart after a dip: %+v", evs)
	}
	if evs := e.Evaluate(t0.Add(10 * time.Minute)); firing(evs, RuleQuotaUtilization) == nil {
		t.Fatalf("expected a fire once the new window elapsed: %+v", evs)
	}
}

func TestThresholdsAreConfigurable(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 60 }),
	}}}
	e := New(q, nil, Options{
		InstanceID: "dev",
		Logger:     quietLogger(),
		Thresholds: Thresholds{QuotaUtilization: 0.5},
	})
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(5 * time.Minute)); firing(evs, RuleQuotaUtilization) == nil {
		t.Fatalf("60%% should breach a 50%% threshold: %+v", evs)
	}
}

func TestUnlimitedQuotaNeverBreachesUtilization(t *testing.T) {
	// An unlimited quota still counts usage, and dividing by a zero limit would
	// make every one of them look permanently saturated.
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.RPMInWindow = 1_000_000 }),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(time.Hour)); len(evs) != 0 {
		t.Fatalf("no limit means nothing to be near: %+v", evs)
	}
}

func TestCounterRuleFiresOnFirstMovementAndResolvesAfterQuiet(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.BreakerTripsTotal = 4 }),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)

	// The first pass only learns the baseline: trips that happened before this
	// process started are not news.
	if evs := e.Evaluate(t0); len(evs) != 0 {
		t.Fatalf("a standing total must not fire: %+v", evs)
	}
	q.snap.Quotas[0].BreakerTripsTotal = 5
	evs := e.Evaluate(t0.Add(30 * time.Second))
	ev := firing(evs, RuleUpstreamThrottle)
	if ev == nil {
		t.Fatalf("a breaker trip should fire at once, got %+v", evs)
	}
	if ev.Value != 1 {
		t.Fatalf("value = %v, want the delta", ev.Value)
	}
	// Quiet, but not yet quiet long enough.
	if evs := e.Evaluate(t0.Add(5 * time.Minute)); len(evs) != 0 {
		t.Fatalf("resolved too early: %+v", evs)
	}
	if evs := e.Evaluate(t0.Add(11 * time.Minute)); resolved(evs, RuleUpstreamThrottle) == nil {
		t.Fatalf("expected a resolve after the quiet window: %+v", evs)
	}
}

func TestSamplerBackpressureIsItsOwnAlert(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{InstanceID: "dev"}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	q.snap.Dropped = 12
	evs := e.Evaluate(t0.Add(30 * time.Second))
	ev := firing(evs, RuleSamplesDropped)
	if ev == nil {
		t.Fatalf("expected the dropped-samples rule, got %+v", evs)
	}
	if ev.Subject != "dev" {
		t.Fatalf("subject = %q, want the instance", ev.Subject)
	}
}

func TestQueueETARuleUsesItsOwnThreshold(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) {
			s.ETASeconds, s.Waiting = 90, 30
		}),
	}}}
	e := testEvaluator(t, q, nil)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	evs := e.Evaluate(t0.Add(5 * time.Minute))
	if ev := firing(evs, RuleQueueETA); ev == nil || ev.Value != 90 {
		t.Fatalf("expected the queue ETA rule at 90s, got %+v", evs)
	}
}

func TestPeerRulesAreQuietWhileNothingIsFederated(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: false, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: false},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(time.Hour)); len(evs) != 0 {
		t.Fatalf("a peer nobody turned on is not a fault: %+v", evs)
	}
}

func TestPeerThatWentSilentIsCriticalAndDistinctFromNeverAnswering(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 60, LastError: "context deadline exceeded"},
		{ID: "vr-prod", Enabled: true, Reachable: false, ConsecutiveFail: 9, LastError: "no route to host"},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	evs := e.Evaluate(t0.Add(5 * time.Minute))

	stale := firing(evs, RulePeerStale)
	if stale == nil || stale.Subject != "bc-prod" {
		t.Fatalf("expected bc-prod stale, got %+v", evs)
	}
	if stale.Severity != SeverityCritical {
		t.Fatalf("a silent peer means silent oversell; severity = %q", stale.Severity)
	}
	down := firing(evs, RulePeerUnreachable)
	if down == nil || down.Subject != "vr-prod" {
		t.Fatalf("expected vr-prod unreachable, got %+v", evs)
	}
	// A peer that has never answered must not also be reported as "went stale":
	// the two have different fixes.
	for _, ev := range evs {
		if ev.RuleID == RulePeerStale && ev.Subject == "vr-prod" {
			t.Fatal("an unreachable peer must not also raise the stale rule")
		}
	}
}

func TestSilentPeerDoesNotAlsoRaiseTheNoContributionRule(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.LocalRPMInWindow = 40 }),
	}}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 60},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	evs := e.Evaluate(t0.Add(15 * time.Minute))
	if firing(evs, RulePeerStale) == nil {
		t.Fatalf("expected the stale rule: %+v", evs)
	}
	if firing(evs, RulePeerNoTraffic) != nil {
		t.Fatal("one broken exchange should raise one alert, not two")
	}
}

func TestPeerContributingNothingWhileWeAreBusyIsSuspicious(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.LocalRPMInWindow = 40 }),
	}}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 1},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(10 * time.Minute)); firing(evs, RulePeerNoTraffic) == nil {
		t.Fatalf("expected the no-contribution rule: %+v", evs)
	}

	// Once it reports anything, the suspicion is gone.
	q.snap.Quotas[0].Peers = map[string]quotastats.PeerUsage{"bc-prod": {RPM: 3}}
	if evs := e.Evaluate(t0.Add(11 * time.Minute)); resolved(evs, RulePeerNoTraffic) == nil {
		t.Fatalf("expected a resolve once the peer reported: %+v", evs)
	}
}

func TestAnIdleFleetIsNotAnAlert(t *testing.T) {
	// Nobody is serving anything, so a peer reporting nothing is the truth, not
	// a fault. This is the false positive that would make the rule useless.
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{quota("azure/gpt", nil)}}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 1},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	if evs := e.Evaluate(t0.Add(time.Hour)); len(evs) != 0 {
		t.Fatalf("an idle fleet must stay quiet: %+v", evs)
	}
}

func TestMismatchedQuotaKeysBetweenInstancesAreReported(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{}}
	status := peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 1, UnknownQuotas: 3},
	}}
	p := &fakePeers{status: status}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	p.status.Peers[0].UnknownQuotas = 9
	evs := e.Evaluate(t0.Add(30 * time.Second))
	ev := firing(evs, RulePeerUnknownQuota)
	if ev == nil || ev.Subject != "bc-prod" || ev.Value != 6 {
		t.Fatalf("expected 6 newly dropped keys for bc-prod, got %+v", evs)
	}
}

func TestStateOrdersCriticalFirstThenOldest(t *testing.T) {
	q := &fakeQuotas{snap: quotastats.Snapshot{Quotas: []quotastats.QuotaState{
		quota("azure/gpt", func(s *quotastats.QuotaState) { s.MaxRPM, s.RPMInWindow = 100, 99 }),
	}}}
	p := &fakePeers{status: peersync.FleetStatus{Enabled: true, Peers: []peersync.PeerStatus{
		{ID: "bc-prod", Enabled: true, Reachable: true, SilentSeconds: 60},
	}}}
	e := testEvaluator(t, q, p)
	t0 := time.Unix(1700000000, 0)
	e.Evaluate(t0)
	e.Evaluate(t0.Add(10 * time.Minute))
	e.Evaluate(t0.Add(12 * time.Minute))

	got := e.State().Firing
	if len(got) < 2 {
		t.Fatalf("expected both rules firing, got %+v", got)
	}
	if got[0].RuleID != RulePeerStale {
		t.Fatalf("the critical alert must lead: %+v", got)
	}
	// Ages are relative to the last pass, so they pair with evaluated_at.
	if got[0].ActiveForSec != 120 {
		t.Fatalf("active_for = %v, want 120s since it started firing", got[0].ActiveForSec)
	}
}

func TestEvaluateWithoutASourceIsANoop(t *testing.T) {
	var e *Evaluator
	if evs := e.Evaluate(time.Now()); evs != nil {
		t.Fatalf("a nil evaluator must be inert: %+v", evs)
	}
	st := e.State()
	if st.Enabled || len(st.Firing) != 0 {
		t.Fatalf("state = %+v", st)
	}
}

func TestCatalogIsSelfConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Catalog() {
		if seen[r.ID] {
			t.Fatalf("duplicate rule id %q", r.ID)
		}
		seen[r.ID] = true
		if r.Severity != SeverityCritical && r.Severity != SeverityWarning {
			t.Fatalf("%s: severity %q", r.ID, r.Severity)
		}
		if r.Description == "" {
			t.Fatalf("%s: a rule nobody can explain is a rule nobody will act on", r.ID)
		}
		switch r.SubjectKind {
		case SubjectQuota, SubjectPeer, SubjectInstance:
		default:
			t.Fatalf("%s: subject kind %q", r.ID, r.SubjectKind)
		}
		if r.For <= 0 {
			t.Fatalf("%s: every rule needs a debounce or quiet window", r.ID)
		}
	}
}
