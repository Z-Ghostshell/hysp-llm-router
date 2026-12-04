package router

import (
	"context"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestNextIndices(t *testing.T) {
	got := NextIndices(0, 3)
	want := []int{1, 2}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("idx %d: got %d want %d", i, got[i], want[i])
		}
	}
}

func TestPoolPinAlwaysZero(t *testing.T) {
	p := NewPool("pin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a"}, {Provider: "b"},
	}, poolDeps{})
	for i := 0; i < 8; i++ {
		if got := p.Pick(); got != 0 {
			t.Fatalf("pick %d: got %d want 0", i, got)
		}
	}
}

func TestPoolRoundRobin(t *testing.T) {
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a"}, {Provider: "b"},
	}, poolDeps{})
	seen := map[int]bool{}
	for i := 0; i < 6; i++ {
		seen[p.Pick()] = true
	}
	if !seen[0] || !seen[1] {
		t.Fatalf("expected both indices over round robin: %v", seen)
	}
}

func TestPickWeighted(t *testing.T) {
	accs := []config.AccountEntry{
		{Provider: "a", Weight: 1},
		{Provider: "b", Weight: 99},
	}
	hits := map[int]int{}
	for i := 0; i < 1000; i++ {
		hits[pickWeighted(accs)]++
	}
	if hits[1] < hits[0] {
		t.Fatalf("expected heavier weight to win more often: %v", hits)
	}
}

func TestPoolGateWithoutLimitsStillCounts(t *testing.T) {
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a"},
	}, poolDeps{})
	t.Cleanup(p.Close)
	g := p.Gate(context.Background(), 0)
	if g == nil {
		t.Fatal("Gate() returned nil")
	}
	if !g.unlimited() {
		t.Fatal("an account with no limits should throttle nothing")
	}
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatalf("an unlimited gate should admit immediately: %v", err)
	}
	if got := g.Stats().RPMInWindow; got != 1 {
		t.Fatalf("expected the request to be counted, got rpm_in_window=%d", got)
	}
}

func TestPoolGateLimits(t *testing.T) {
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a", MaxConcurrency: 3, QueueCapacity: 10},
		{Provider: "b", MaxConcurrency: 2, QueueCapacity: 5, MaxRPM: 12},
	}, poolDeps{})

	g0 := p.Gate(context.Background(), 0)
	if g0 == nil || g0.sem == nil {
		t.Fatal("expected a concurrency semaphore for account 0")
	}
	if g0.maxConcurrency() != 3 {
		t.Fatalf("expected max_concurrency=3 for account 0, got %d", g0.maxConcurrency())
	}

	g1 := p.Gate(context.Background(), 1)
	if g1 == nil || g1.sem == nil {
		t.Fatal("expected a concurrency semaphore for account 1")
	}
	if g1.maxConcurrency() != 2 {
		t.Fatalf("expected max_concurrency=2 for account 1, got %d", g1.maxConcurrency())
	}
	if g1.maxRPM() != 12 {
		t.Fatalf("expected max_rpm=12 for account 1, got %d", g1.maxRPM())
	}
	t.Cleanup(p.Close)
}

func TestPoolGateOutOfBounds(t *testing.T) {
	p := NewPool("round_robin", config.SectionModels, "m", []config.AccountEntry{
		{Provider: "a", MaxConcurrency: 3, QueueCapacity: 10},
	}, poolDeps{})

	g := p.Gate(context.Background(), 99)
	if g == nil {
		t.Fatal("Gate() with an out-of-bounds index should return a passthrough gate, not nil")
	}
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatalf("a passthrough gate should admit immediately: %v", err)
	}
	t.Cleanup(p.Close)
}
