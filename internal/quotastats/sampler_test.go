package quotastats

import (
	"context"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

type fakeSource struct {
	gates []router.GateSnapshot
}

func (f *fakeSource) GateSnapshots() []router.GateSnapshot { return f.gates }

func gate(quotaKey string, stats router.GateStats, members ...router.GateMember) router.GateSnapshot {
	snap := router.GateSnapshot{QuotaKey: quotaKey, Stats: stats, Members: members}
	if len(members) > 0 {
		snap.Model = members[0].Model
		snap.Provider = members[0].Provider
	}
	return snap
}

func TestCollectGroupsMembersWithoutSummingWindows(t *testing.T) {
	got := collect([]router.GateSnapshot{
		gate("vertex-d/gemini", router.GateStats{RPMInWindow: 7, TPMInWindow: 900, MaxRPM: 100, MaxTPM: 2000},
			router.GateMember{Section: "models", Model: "gemini-flash", Provider: "vertex-d", Kind: "vertexai", BreakerTrips: 2},
			router.GateMember{Section: "models", Model: "gemini-flash", Provider: "vertex-d", Kind: "vertexai-native", BreakerOpen: true, BreakerTrips: 3},
		),
		gate("azure/gpt", router.GateStats{RPMInWindow: 1, MaxRPM: 10},
			router.GateMember{Section: "models", Model: "gpt", Provider: "azure"},
		),
	})
	if len(got) != 2 {
		t.Fatalf("expected 2 quotas, got %d", len(got))
	}
	if got[0].QuotaKey != "azure/gpt" || got[1].QuotaKey != "vertex-d/gemini" {
		t.Fatalf("expected quotas sorted by key, got %q, %q", got[0].QuotaKey, got[1].QuotaKey)
	}
	v := got[1]
	if len(v.Members) != 2 {
		t.Fatalf("expected both routing rows as members, got %d", len(v.Members))
	}
	if v.RPMInWindow != 7 || v.TPMInWindow != 900 {
		t.Fatalf("window values must not be summed across members: rpm=%d tpm=%d", v.RPMInWindow, v.TPMInWindow)
	}
	if v.BreakerTripsTotal != 5 {
		t.Fatalf("breaker trips are per member and should sum: got %d", v.BreakerTripsTotal)
	}
	if !v.BreakerOpen {
		t.Fatal("expected breaker_open when any member is open")
	}
	if got, want := v.RPMUtilization(), 0.07; got < want-0.001 || got > want+0.001 {
		t.Fatalf("rpm utilization: got %v want %v", got, want)
	}
	if u := v.Utilization(); u != v.TPMUtilization() {
		t.Fatalf("utilization should track the tighter of the two: got %v", u)
	}
}

func TestCollectKeepsThePeerSplit(t *testing.T) {
	got := collect([]router.GateSnapshot{
		gate("azure/deepseek", router.GateStats{
			MaxRPM: 100, EffectiveMaxRPM: 95,
			RPMInWindow: 30, LocalRPMInWindow: 10, PeerRPMInWindow: 20,
			MaxTPM: 2000, EffectiveMaxTPM: 1900,
			TPMInWindow: 800, LocalTPMInWindow: 300, PeerTPMInWindow: 500,
			Peers: map[string]router.PeerUsage{
				"bc-prod": {RPM: 12, TPM: 300},
				"vr-prod": {RPM: 8, TPM: 200},
			},
		}, router.GateMember{Section: "models", Model: "deepseek", Provider: "azure"}),
	})
	q := got[0]
	if q.LocalRPMInWindow != 10 || q.PeerRPMInWindow != 20 {
		t.Fatalf("rpm split local=%d peer=%d want 10/20", q.LocalRPMInWindow, q.PeerRPMInWindow)
	}
	if q.LocalTPMInWindow != 300 || q.PeerTPMInWindow != 500 {
		t.Fatalf("tpm split local=%d peer=%d want 300/500", q.LocalTPMInWindow, q.PeerTPMInWindow)
	}
	if q.Peers["bc-prod"].RPM != 12 || q.Peers["vr-prod"].TPM != 200 {
		t.Fatalf("per-peer usage: %+v", q.Peers)
	}
	// The reported ceiling is the one admission enforces, which the exchange
	// pulls below the vendor allowance.
	if q.EffectiveMaxRPM != 95 || q.EffectiveMaxTPM != 1900 {
		t.Fatalf("effective limits rpm=%d tpm=%d want 95/1900", q.EffectiveMaxRPM, q.EffectiveMaxTPM)
	}
	// Utilization stays against the configured limit so the number does not jump
	// when the clamp moves.
	if u := q.RPMUtilization(); u < 0.29 || u > 0.31 {
		t.Fatalf("rpm utilization=%v want ~0.3 (30 of the configured 100)", u)
	}
}

func TestPeerUsageAloneBreaksIdleness(t *testing.T) {
	src := &fakeSource{gates: []router.GateSnapshot{
		gate("azure/gpt", router.GateStats{MaxRPM: 10}, router.GateMember{Model: "gpt", Provider: "azure"}),
	}}
	rec := &Recorder{ch: make(chan *Sample, 8)}
	s := NewSampler(src, rec, Options{InstanceID: "dev", Interval: time.Minute, SkipIdle: true})
	now := time.Unix(1700000000, 0)
	s.sample(now)
	<-rec.ch

	// This instance sent nothing, but a peer reported spending the quota. That
	// is exactly the row an operator needs in order to explain a throttle here.
	src.gates[0].Stats.RPMInWindow = 6
	src.gates[0].Stats.PeerRPMInWindow = 6
	src.gates[0].Stats.Peers = map[string]router.PeerUsage{"bc-prod": {RPM: 6}}
	s.sample(now.Add(time.Minute))
	select {
	case got := <-rec.ch:
		if got.PeerRPMInWindow != 6 || got.LocalRPMInWindow != 0 {
			t.Fatalf("persisted split local=%d peer=%d want 0/6", got.LocalRPMInWindow, got.PeerRPMInWindow)
		}
	default:
		t.Fatal("a quota busy only with peer traffic must still be recorded")
	}
}

func TestUtilizationIsZeroWhenUnlimited(t *testing.T) {
	q := QuotaState{RPMInWindow: 500, TPMInWindow: 1000}
	if q.RPMUtilization() != 0 || q.TPMUtilization() != 0 || q.Utilization() != 0 {
		t.Fatalf("an unlimited quota has no utilization: %+v", q)
	}
}

func TestSnapshotWorksWithoutRecorder(t *testing.T) {
	src := &fakeSource{gates: []router.GateSnapshot{
		gate("azure/gpt", router.GateStats{RPMInWindow: 3, MaxRPM: 10}, router.GateMember{Model: "gpt", Provider: "azure"}),
	}}
	s := NewSampler(src, nil, Options{InstanceID: "dev", Interval: time.Minute})
	s.sample(time.Unix(1700000000, 0))
	snap := s.Snapshot()
	if snap.Persisted {
		t.Fatal("expected persisted=false without a recorder")
	}
	if snap.InstanceID != "dev" {
		t.Fatalf("instance id: got %q", snap.InstanceID)
	}
	if len(snap.Quotas) != 1 || snap.Quotas[0].RPMInWindow != 3 {
		t.Fatalf("expected live snapshot from memory, got %+v", snap.Quotas)
	}
}

func TestSkipIdleWritesFirstSampleThenOnlyOnMovement(t *testing.T) {
	src := &fakeSource{gates: []router.GateSnapshot{
		gate("azure/gpt", router.GateStats{MaxRPM: 10}, router.GateMember{Model: "gpt", Provider: "azure"}),
	}}
	rec := &Recorder{ch: make(chan *Sample, 8)}
	s := NewSampler(src, rec, Options{InstanceID: "dev", Interval: time.Minute, SkipIdle: true})

	now := time.Unix(1700000000, 0)
	s.sample(now)
	if len(rec.ch) != 1 {
		t.Fatalf("first pass should always write one row, got %d", len(rec.ch))
	}
	s.sample(now.Add(time.Minute))
	if len(rec.ch) != 1 {
		t.Fatalf("idle quota should be skipped, got %d rows", len(rec.ch))
	}

	// A rejection with an otherwise empty window must still produce a row.
	src.gates[0].Stats.RejectedTotal = 4
	s.sample(now.Add(2 * time.Minute))
	if len(rec.ch) != 2 {
		t.Fatalf("counter movement should break idleness, got %d rows", len(rec.ch))
	}

	// Traffic in the window is enough on its own.
	src.gates[0].Stats.RPMInWindow = 1
	s.sample(now.Add(3 * time.Minute))
	if len(rec.ch) != 3 {
		t.Fatalf("in-window traffic should never be skipped, got %d rows", len(rec.ch))
	}
}

func TestSkipIdleDisabledWritesEveryPass(t *testing.T) {
	src := &fakeSource{gates: []router.GateSnapshot{
		gate("azure/gpt", router.GateStats{MaxRPM: 10}, router.GateMember{Model: "gpt", Provider: "azure"}),
	}}
	rec := &Recorder{ch: make(chan *Sample, 8)}
	s := NewSampler(src, rec, Options{Interval: time.Minute, SkipIdle: false})
	now := time.Unix(1700000000, 0)
	s.sample(now)
	s.sample(now.Add(time.Minute))
	if len(rec.ch) != 2 {
		t.Fatalf("expected a row per pass with skip_idle off, got %d", len(rec.ch))
	}
}

func TestSubmitDropsInsteadOfBlocking(t *testing.T) {
	rec := &Recorder{ch: make(chan *Sample, 1)}
	rec.Submit(&Sample{QuotaKey: "a"})
	rec.Submit(&Sample{QuotaKey: "b"})
	rec.Submit(&Sample{QuotaKey: "c"})
	if got := rec.Dropped(); got != 2 {
		t.Fatalf("expected 2 dropped samples, got %d", got)
	}
	if len(rec.ch) != 1 {
		t.Fatalf("channel should hold exactly its capacity, got %d", len(rec.ch))
	}
}

func TestParseBucketPicksResolutionFromRange(t *testing.T) {
	base := time.Unix(1700000000, 0).UTC()
	cases := []struct {
		name string
		in   string
		to   time.Time
		want string
	}{
		{"short range defaults to minute", "", base.Add(time.Hour), "minute"},
		{"multi-day range defaults to hour", "", base.Add(48 * time.Hour), "hour"},
		{"wide range defaults to day", "", base.Add(30 * 24 * time.Hour), "day"},
		{"explicit alias", "1h", base.Add(time.Hour), "hour"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseBucket(tc.in, base, tc.to)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
	if _, err := ParseBucket("5s", base, base.Add(time.Hour)); err == nil {
		t.Fatal("expected an error for an unsupported bucket")
	}
}

func TestQueryTimeseriesWithoutPoolIsDisabled(t *testing.T) {
	var rec *Recorder
	ctx := context.Background()
	if _, err := rec.QueryTimeseries(ctx, TimeseriesFilters{}, "minute"); err != ErrSamplingDisabled {
		t.Fatalf("expected ErrSamplingDisabled, got %v", err)
	}
	meta, err := rec.QueryMeta(ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Enabled {
		t.Fatal("expected meta.enabled=false with no database")
	}
}
