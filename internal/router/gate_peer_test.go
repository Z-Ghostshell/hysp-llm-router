package router

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestGateAccumulatesOneDeltaPerPeer(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100, MaxTPM: 10_000, Peers: []string{"bc-prod", "vr-prod"}})
	ctx := WithRouteLog(context.Background(), &RouteLog{EstimatedTokens: 40})
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	for _, peer := range []string{"bc-prod", "vr-prod"} {
		d := g.DrainOutbound(peer)
		if d.RPM != 1 || d.TPM != 40 {
			t.Fatalf("%s: %+v want rpm 1 tpm 40 (every peer is owed the same usage)", peer, d)
		}
	}
	// Draining is per peer and empties only that peer's ledger.
	if d := g.DrainOutbound("bc-prod"); !d.Empty() {
		t.Fatalf("second drain returned %+v, want nothing", d)
	}
}

func TestGateAccumulatesForUnlimitedQuotaToo(t *testing.T) {
	g := testGate(t, GateConfig{Peers: []string{"bc-prod"}})
	if !g.unlimited() {
		t.Fatal("expected an unlimited gate")
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatal(err)
		}
	}
	d := g.DrainOutbound("bc-prod")
	if d.RPM != 3 || d.TPM != 0 {
		t.Fatalf("%+v want rpm 3: an unlimited quota is still worth reporting", d)
	}
}

func TestGateReportsTokenCorrectionToPeers(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100, MaxTPM: 10_000, Peers: []string{"bc-prod"}})
	rl := &RouteLog{EstimatedTokens: 500}
	ctx := WithRouteLog(context.Background(), rl)
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if d := g.DrainOutbound("bc-prod"); d.TPM != 500 {
		t.Fatalf("estimate delta=%d want 500", d.TPM)
	}
	// The response reported 120 tokens, so the peer was told 380 too many.
	g.adjustTPM(rl.tpmID, 120)
	if d := g.DrainOutbound("bc-prod"); d.TPM != -380 {
		t.Fatalf("correction delta=%d want -380", d.TPM)
	}
}

func TestGateReturnOutboundKeepsUsageAfterAFailedExchange(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100, Peers: []string{"bc-prod"}})
	ctx := WithRouteLog(context.Background(), &RouteLog{EstimatedTokens: 1})
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	held := g.DrainOutbound("bc-prod")
	// The exchange failed; meanwhile another request went out.
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.ReturnOutbound("bc-prod", held)
	if d := g.DrainOutbound("bc-prod"); d.RPM != 2 {
		t.Fatalf("rpm=%d want 2: the failed delta and the new one go out together", d.RPM)
	}
}

func TestGateDropsADeltaOlderThanTheWindow(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1000, 0)}
	g := testGate(t, GateConfig{
		MaxRPM:    100,
		RPMWindow: time.Minute,
		Peers:     []string{"bc-prod"},
		Now:       clock.now,
	})
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The peer was unreachable for more than a window. Those requests have aged
	// out of every instance's view, so reporting them now would pin its window
	// shut for something nobody is spending.
	clock.advance(2 * time.Minute)
	if d := g.DrainOutbound("bc-prod"); !d.Empty() {
		t.Fatalf("drained %+v, want nothing", d)
	}
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := g.DrainOutbound("bc-prod"); d.RPM != 1 {
		t.Fatalf("rpm=%d want 1: accounting resumes from the next request", d.RPM)
	}
}

func TestGateExpiryCountsFromTheOldestPendingRequest(t *testing.T) {
	clock := &fakeClock{base: time.Unix(1000, 0)}
	g := testGate(t, GateConfig{
		MaxRPM:    100,
		RPMWindow: time.Minute,
		Peers:     []string{"bc-prod"},
		Now:       clock.now,
	})
	ctx := context.Background()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	held := g.DrainOutbound("bc-prod")
	clock.advance(2 * time.Minute)
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	// Returning the old delta must not make it look fresh just because a newer
	// request joined it.
	g.ReturnOutbound("bc-prod", held)
	if d := g.DrainOutbound("bc-prod"); !d.Empty() {
		t.Fatalf("drained %+v, want nothing", d)
	}
}

func TestGateWithoutPeersKeepsNoLedger(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100})
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := g.DrainOutbound("bc-prod"); !d.Empty() {
		t.Fatalf("%+v: a gate with no peers should accumulate nothing", d)
	}
}

func TestGatePeerDeltaConsumesLocalCapacity(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 2, RPMWindow: time.Minute, Peers: []string{"bc-prod"}})
	g.ApplyPeerDelta("bc-prod", 2, 0)
	if got := g.Stats().RPMInWindow; got != 2 {
		t.Fatalf("rpm in window=%d want 2", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := g.Acquire(ctx); err == nil {
		t.Fatal("the peer has spent the whole limit; this request must not be admitted")
	}
}

func TestGateUsageBySourceSeparatesPeerContribution(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100, MaxTPM: 10_000, Peers: []string{"bc-prod"}})
	ctx := WithRouteLog(context.Background(), &RouteLog{EstimatedTokens: 30})
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.ApplyPeerDelta("bc-prod", 4, 700)
	localRPM, localTPM, peers := g.UsageBySource()
	if localRPM != 1 || localTPM != 30 {
		t.Fatalf("local rpm=%d tpm=%d want 1/30", localRPM, localTPM)
	}
	if peers["bc-prod"].RPM != 4 || peers["bc-prod"].TPM != 700 {
		t.Fatalf("peer usage=%+v", peers["bc-prod"])
	}
}

func TestGateStatsReportTheSplitAndTheEnforcedCeiling(t *testing.T) {
	g := testGate(t, GateConfig{
		MaxRPM: 100, MaxTPM: 10_000,
		RPMWindow: time.Minute, TPMWindow: time.Minute,
		Peers: []string{"bc-prod"},
	})
	ctx := WithRouteLog(context.Background(), &RouteLog{EstimatedTokens: 60})
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.ApplyPeerDelta("bc-prod", 9, 400)
	g.SetLimitScale(0.5)

	s := g.Stats()
	if s.RPMInWindow != 10 || s.TPMInWindow != 460 {
		t.Fatalf("window rpm=%d tpm=%d want 10/460", s.RPMInWindow, s.TPMInWindow)
	}
	if s.LocalRPMInWindow != 1 || s.PeerRPMInWindow != 9 {
		t.Fatalf("rpm split local=%d peer=%d want 1/9", s.LocalRPMInWindow, s.PeerRPMInWindow)
	}
	if s.LocalTPMInWindow != 60 || s.PeerTPMInWindow != 400 {
		t.Fatalf("tpm split local=%d peer=%d want 60/400", s.LocalTPMInWindow, s.PeerTPMInWindow)
	}
	if s.Peers["bc-prod"].RPM != 9 || s.Peers["bc-prod"].TPM != 400 {
		t.Fatalf("per-peer usage: %+v", s.Peers)
	}
	// The configured limit is what the vendor allows; the effective one is what
	// this instance admits against while it shares the quota.
	if s.MaxRPM != 100 || s.EffectiveMaxRPM != 50 {
		t.Fatalf("rpm max=%d effective=%d want 100/50", s.MaxRPM, s.EffectiveMaxRPM)
	}
	if s.MaxTPM != 10_000 || s.EffectiveMaxTPM != 5_000 {
		t.Fatalf("tpm max=%d effective=%d want 10000/5000", s.MaxTPM, s.EffectiveMaxTPM)
	}
}

func TestGateStatsEffectiveLimitIsZeroWhenUnlimited(t *testing.T) {
	g := testGate(t, GateConfig{})
	s := g.Stats()
	if s.EffectiveMaxRPM != 0 || s.EffectiveMaxTPM != 0 {
		t.Fatalf("%+v: an unlimited quota has no ceiling to scale", s)
	}
	if s.Peers != nil {
		t.Fatalf("peers=%+v want nil with nothing federated", s.Peers)
	}
}

func TestGateNotifiesWhenAPeersDeltaGrowsPastTheThreshold(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 100, RPMWindow: time.Minute, Peers: []string{"bc-prod"}})
	woken := make(chan struct{}, 8)
	g.SetOutboundNotify(0.05, func() {
		select {
		case woken <- struct{}{}:
		default:
		}
	})
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-woken:
		t.Fatal("4 of 100 requests is under the 5% threshold; no early exchange expected")
	default:
	}
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-woken:
	default:
		t.Fatal("the 5th request crosses 5% of the limit and should ask for an early exchange")
	}
}

func TestGateSetLimitScaleTightensAdmission(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 10, RPMWindow: time.Minute})
	g.SetLimitScale(0.5)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	tight, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := g.Acquire(tight); err == nil {
		t.Fatal("half of 10 is spent; the 6th request must wait")
	}
	if got := g.Stats().MaxRPM; got != 10 {
		t.Fatalf("max_rpm=%d want 10: the reported limit is the real one", got)
	}
}

// fakeClock lets a test move a gate's clock without sleeping. The offset is
// atomic because the gate's dispatcher reads the clock from its own goroutine.
type fakeClock struct {
	base   time.Time
	offset atomic.Int64
}

func (c *fakeClock) now() time.Time {
	return c.base.Add(time.Duration(c.offset.Load()))
}

func (c *fakeClock) advance(d time.Duration) {
	c.offset.Add(int64(d))
}
