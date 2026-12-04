package router

import (
	"context"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestGateRegistrySharesOneWindowAcrossModels(t *testing.T) {
	reg := newGateRegistry()
	t.Cleanup(reg.close)
	const quota = "vertex-d/us-central1/gemini"
	acc := func(kind string) config.AccountEntry {
		return config.AccountEntry{
			Provider:  "vertex-d",
			Kind:      kind,
			Quota:     quota,
			MaxRPM:    2,
			RPMWindow: time.Minute,
		}
	}
	// Two logical models routed to the same upstream boundary.
	p1 := NewPool("round_robin", config.SectionModels, "gemini-flash", []config.AccountEntry{acc("vertexai")}, poolDeps{reg: reg})
	p2 := NewPool("round_robin", config.SectionModels, "gemini-flash-native", []config.AccountEntry{acc("vertexai-native")}, poolDeps{reg: reg})

	ctx := context.Background()
	g1 := p1.Gate(ctx, 0)
	g2 := p2.Gate(ctx, 0)
	if g1 != g2 {
		t.Fatal("rows naming the same quota must share one gate")
	}
	if got := g1.QuotaKey(); got != quota {
		t.Fatalf("quota key = %q want %q", got, quota)
	}

	if err := g1.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g1.Release()
	if got := g2.Stats().RPMInWindow; got != 1 {
		t.Fatalf("the other model should see the shared window, got %d", got)
	}
}

func TestGateRegistryKeepsDistinctKeysApart(t *testing.T) {
	reg := newGateRegistry()
	t.Cleanup(reg.close)
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a", MaxRPM: 1, RPMWindow: time.Minute},
		{Provider: "b", MaxRPM: 1, RPMWindow: time.Minute},
	}, poolDeps{reg: reg})
	ctx := context.Background()
	if p.Gate(ctx, 0) == p.Gate(ctx, 1) {
		t.Fatal("two providers without an explicit quota are separate boundaries")
	}
}

func TestPoolClosesOnlyItsOwnGates(t *testing.T) {
	reg := newGateRegistry()
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a", MaxRPM: 1, RPMWindow: time.Minute},
	}, poolDeps{reg: reg})
	ctx := context.Background()
	g := p.Gate(ctx, 0)
	p.Close()
	if err := g.Acquire(ctx); err != nil {
		t.Fatalf("closing a pool must not shut down a registry gate: %v", err)
	}
	g.Release()
	reg.close()
	if err := g.Acquire(ctx); err == nil {
		t.Fatal("expected the gate to refuse after the registry closed it")
	}
}

func TestPoolTakesLimitsFromTheResolvedQuota(t *testing.T) {
	reg := newGateRegistry()
	t.Cleanup(reg.close)
	const quota = "azure-example/gpt-5.6-sol"
	idx := &config.Index{QuotaByKey: map[string]config.QuotaGroup{
		quota: {Key: quota, Defined: true, MaxRPM: 15000, MaxTPM: 15_000_000, MaxConcurrency: 8},
	}}
	// The row itself carries no numbers: the shared definition does.
	p := NewPool("round_robin", config.SectionModels, "gpt-5.6-sol", []config.AccountEntry{
		{Provider: "azure-openai-example", Quota: quota},
	}, poolDeps{idx: idx, reg: reg})
	st := p.Gate(context.Background(), 0).Stats()
	if st.MaxRPM != 15000 || st.MaxTPM != 15_000_000 {
		t.Fatalf("gate should use the resolved limits, got %+v", st)
	}
	if st.MaxConcurrency != 8 {
		t.Fatalf("gate should use the resolved concurrency, got %d", st.MaxConcurrency)
	}
	if p.ests[0] == nil {
		t.Fatal("a TPM-limited quota still needs a per-row estimator")
	}
}

func TestPoolEstimatorStaysWithTheRow(t *testing.T) {
	reg := newGateRegistry()
	t.Cleanup(reg.close)
	const quota = "acct-a/shared"
	mk := func(model string) *Pool {
		return NewPool("round_robin", config.SectionModels, model, []config.AccountEntry{
			{Provider: "a", Quota: quota, MaxTPM: 1_000_000, TPMWindow: time.Minute},
		}, poolDeps{reg: reg})
	}
	p1, p2 := mk("model-one"), mk("model-two")
	if p1.Gate(context.Background(), 0) != p2.Gate(context.Background(), 0) {
		t.Fatal("expected a shared gate")
	}
	if p1.ests[0] == nil || p2.ests[0] == nil {
		t.Fatal("a TPM-limited row needs its own estimator")
	}
	if p1.ests[0] == p2.ests[0] {
		t.Fatal("two models must not share a bytes-per-token EWMA")
	}

	rl := &RouteLog{PromptBytes: 4000}
	ctx := WithRouteLog(context.Background(), rl)
	p2.Gate(ctx, 0)
	if rl.est != p2.ests[0] {
		t.Fatal("the route log should carry the estimator of the row being routed")
	}
}
