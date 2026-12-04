package router

import (
	"testing"
	"time"
)

func TestWindowWaitForSuffixSum(t *testing.T) {
	w := newWindow(10, time.Second)
	now := time.Unix(1000, 0)
	if d := w.waitFor(now, 5); d != 0 {
		t.Fatalf("empty window wait=%s", d)
	}
	w.commit(now, 6)
	if d := w.waitFor(now, 3); d != 0 {
		t.Fatalf("remaining 4 should fit 3, wait=%s", d)
	}
	d := w.waitFor(now, 5)
	if d != time.Second {
		t.Fatalf("need 5 with 6 in window: wait=%s want 1s", d)
	}
}

func TestWindowWaitForClampsNeed(t *testing.T) {
	w := newWindow(10, time.Second)
	now := time.Unix(1000, 0)
	if d := w.waitFor(now, 10_000); d != 0 {
		t.Fatalf("oversized need on empty window should admit, wait=%s", d)
	}
	w.commit(now, 10_000)
	if w.total != 10 {
		t.Fatalf("clamped commit total=%d want 10", w.total)
	}
	d := w.waitFor(now, 1)
	if d != time.Second {
		t.Fatalf("full window wait=%s", d)
	}
}

func TestWindowAdjustUpAndDown(t *testing.T) {
	w := newWindow(100, time.Second)
	now := time.Unix(1000, 0)
	id := w.commit(now, 80)
	w.adjust(id, 20)
	if w.total != 20 {
		t.Fatalf("adjust down total=%d", w.total)
	}
	if d := w.waitFor(now, 70); d != 0 {
		t.Fatalf("after adjust down, 70 should fit, wait=%s", d)
	}
	w.adjust(id, 90)
	if w.total != 90 {
		t.Fatalf("adjust up total=%d", w.total)
	}
	if d := w.waitFor(now, 20); d != time.Second {
		t.Fatalf("after adjust up, 20 should wait, wait=%s", d)
	}
}

func TestWindowPrune(t *testing.T) {
	w := newWindow(5, time.Second)
	t0 := time.Unix(1000, 0)
	w.commit(t0, 5)
	later := t0.Add(time.Second + time.Millisecond)
	if n := w.inWindow(later); n != 0 {
		t.Fatalf("pruned total=%d", n)
	}
	if len(w.entries) != 0 {
		t.Fatalf("pruned entries=%d", len(w.entries))
	}
	if w.total != 0 {
		t.Fatalf("pruned total=%d", w.total)
	}
}

func TestWindowUnlimitedCountsWithoutWaiting(t *testing.T) {
	w := newWindow(0, time.Minute)
	if !w.unlimited() {
		t.Fatal("limit 0 means unlimited")
	}
	now := time.Unix(1000, 0)
	w.commit(now, 1)
	id := w.commit(now, 0)
	if w.total != 1 {
		t.Fatalf("total=%d want 1 (an unlimited window does not inflate a zero need)", w.total)
	}
	if d := w.waitFor(now, 1_000_000); d != 0 {
		t.Fatalf("an unlimited window must never make anyone wait, got %s", d)
	}
	w.adjust(id, 900)
	if w.total != 901 {
		t.Fatalf("total=%d want 901 after recording the actual token count", w.total)
	}
	if n := w.inWindow(now.Add(time.Minute + time.Millisecond)); n != 0 {
		t.Fatalf("unlimited entries should still age out, total=%d", n)
	}
}

func TestWindowFIFOWeights(t *testing.T) {
	w := newWindow(10, time.Minute)
	now := time.Unix(0, 0)
	w.commit(now, 4)
	w.commit(now.Add(time.Second), 4)
	w.commit(now.Add(2*time.Second), 2)
	// need 5: drop first (rem=6) still 6+5>10; drop second (rem=2) 2+5<=10
	d := w.waitFor(now.Add(3*time.Second), 5)
	want := now.Add(time.Second).Add(time.Minute).Sub(now.Add(3 * time.Second))
	if d != want {
		t.Fatalf("wait=%s want %s", d, want)
	}
}
