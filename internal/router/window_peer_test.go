package router

import (
	"testing"
	"time"
)

func TestWindowRemoteUsageCountsTowardTheLimit(t *testing.T) {
	w := newWindow(10, time.Minute)
	now := time.Unix(1000, 0)
	w.commit(now, 4)
	w.applyRemote(now, "bc-prod", 6)
	if w.total != 10 {
		t.Fatalf("total=%d want 10 (local 4 + peer 6)", w.total)
	}
	if d := w.waitFor(now, 1); d != time.Minute {
		t.Fatalf("a peer's usage must fill the window too, wait=%s want 1m", d)
	}
}

func TestWindowRemoteEntriesAgeOutLocally(t *testing.T) {
	w := newWindow(10, time.Minute)
	now := time.Unix(1000, 0)
	w.applyRemote(now, "bc-prod", 10)
	if d := w.waitFor(now, 1); d != time.Minute {
		t.Fatalf("wait=%s want 1m", d)
	}
	// The peer never tells us its entry expired: we age it out on our own clock.
	later := now.Add(time.Minute + time.Millisecond)
	if got := w.inWindow(later); got != 0 {
		t.Fatalf("in window after expiry=%d want 0", got)
	}
}

func TestWindowRemoteNegativeDeltaWalksBackNewestFirst(t *testing.T) {
	w := newWindow(1000, time.Minute)
	now := time.Unix(1000, 0)
	w.applyRemote(now, "dev", 100)
	w.applyRemote(now.Add(time.Second), "dev", 400)
	// dev over-estimated the second request by 350 tokens.
	w.applyRemote(now.Add(2*time.Second), "dev", -350)
	if w.total != 150 {
		t.Fatalf("total=%d want 150", w.total)
	}
	if w.entries[0].w != 100 {
		t.Fatalf("the older entry should be untouched, w=%d", w.entries[0].w)
	}
}

func TestWindowRemoteNegativeDeltaStopsAtZero(t *testing.T) {
	w := newWindow(1000, time.Minute)
	now := time.Unix(1000, 0)
	w.applyRemote(now, "dev", 50)
	// A correction bigger than anything we still hold for that peer: the entry it
	// referred to has aged out, so the remainder is dropped rather than borrowed
	// from someone else.
	w.applyRemote(now, "dev", -500)
	if w.total != 0 {
		t.Fatalf("total=%d want 0", w.total)
	}
	w.commit(now, 7)
	w.applyRemote(now, "bc-prod", -7)
	if w.total != 7 {
		t.Fatalf("a peer's correction must not touch local usage, total=%d want 7", w.total)
	}
}

func TestWindowTotalBySourceSplitsLocalAndPeers(t *testing.T) {
	w := newWindow(0, time.Minute)
	now := time.Unix(1000, 0)
	w.commit(now, 3)
	w.applyRemote(now, "bc-prod", 5)
	w.applyRemote(now, "vr-prod", 11)
	local, peers := w.totalBySource(now)
	if local != 3 {
		t.Fatalf("local=%d want 3", local)
	}
	if peers["bc-prod"] != 5 || peers["vr-prod"] != 11 {
		t.Fatalf("peers=%v", peers)
	}
}

func TestWindowScaleReservesHeadroom(t *testing.T) {
	w := newWindow(100, time.Minute)
	now := time.Unix(1000, 0)
	w.setScale(0.95)
	if got := w.effLimit(); got != 95 {
		t.Fatalf("effLimit=%d want 95", got)
	}
	w.commit(now, 95)
	if d := w.waitFor(now, 1); d != time.Minute {
		t.Fatalf("admission stops at the reduced ceiling, wait=%s", d)
	}
	// The real limit is untouched, so the reduction can be lifted again.
	w.setScale(1)
	if d := w.waitFor(now, 5); d != 0 {
		t.Fatalf("wait=%s want 0 after lifting the reduction", d)
	}
}

func TestWindowScaleNeverClosesALimitedQuota(t *testing.T) {
	w := newWindow(3, time.Minute)
	w.setScale(0.01)
	if got := w.effLimit(); got != 1 {
		t.Fatalf("effLimit=%d want 1: a limited quota must not round down to nothing", got)
	}
	if d := w.waitFor(time.Unix(1000, 0), 1); d != 0 {
		t.Fatalf("one request must still get through, wait=%s", d)
	}
}

func TestWindowScaleLeavesUnlimitedAlone(t *testing.T) {
	w := newWindow(0, time.Minute)
	w.setScale(0.5)
	if got := w.effLimit(); got != 0 {
		t.Fatalf("effLimit=%d want 0", got)
	}
	if d := w.waitFor(time.Unix(1000, 0), 1_000_000); d != 0 {
		t.Fatalf("an unlimited window has no ceiling to shrink, wait=%s", d)
	}
}
