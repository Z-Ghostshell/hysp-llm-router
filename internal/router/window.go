package router

import "time"

// winEntry is one admitted request in a sliding window. Only real admits are
// recorded (no future reservations).
//
// src names the instance the entry came from; empty means this process. A peer's
// entries age out on the local clock like any other, which is why the exchange
// sends activity deltas and never the peer's own pruning.
type winEntry struct {
	at  time.Time
	w   int64
	id  uint64
	src string
}

// window is a weighted sliding-window limiter. RPM uses weight 1; TPM uses
// estimated (later adjusted) token counts. Methods are not safe for concurrent
// use; the admitter mutex serializes them.
//
// A limit of 0 means "unlimited": the window still records usage but never
// makes anyone wait. Usage of an unlimited quota has to be counted anyway —
// several routers share the same upstream accounts, and a quota nobody counts
// is a quota nobody can reason about.
type window struct {
	limit  int64
	window time.Duration
	// scale shrinks the admission ceiling below limit. Instances exchange usage
	// on a tick, so each of them is always a little behind the others; admitting
	// against the full limit would spend that lag at the upstream's expense.
	scale   float64
	entries []winEntry // ascending by at
	total   int64
	nextID  uint64
}

func newWindow(limit int64, d time.Duration) *window {
	if limit < 0 {
		limit = 0
	}
	if d <= 0 {
		d = time.Minute
	}
	return &window{
		limit:   limit,
		window:  d,
		scale:   1,
		entries: make([]winEntry, 0, 16),
	}
}

// unlimited reports whether this window admits everything (it still counts).
func (w *window) unlimited() bool {
	return w == nil || w.limit <= 0
}

// effLimit is the ceiling admission actually enforces. A limited window never
// drops below 1: a scale that rounded down to zero would wedge the quota shut.
func (w *window) effLimit() int64 {
	if w == nil || w.limit <= 0 {
		return 0
	}
	if w.scale <= 0 || w.scale >= 1 {
		return w.limit
	}
	eff := int64(float64(w.limit) * w.scale)
	if eff < 1 {
		eff = 1
	}
	return eff
}

// setScale changes the admission ceiling multiplier. Values outside (0, 1] mean
// "no reduction".
func (w *window) setScale(f float64) {
	if w == nil {
		return
	}
	if f <= 0 || f > 1 {
		f = 1
	}
	w.scale = f
}

func (w *window) prune(now time.Time) {
	if w == nil {
		return
	}
	cutoff := now.Add(-w.window)
	i := 0
	for i < len(w.entries) && !w.entries[i].at.After(cutoff) {
		w.total -= w.entries[i].w
		i++
	}
	if i > 0 {
		w.entries = append([]winEntry(nil), w.entries[i:]...)
	}
	if w.total < 0 {
		w.total = 0
	}
}

func (w *window) clampNeed(need int64) int64 {
	if w.limit <= 0 {
		// Unlimited: no floor either. A TPM entry starts at 0 and is corrected
		// to the reported token count once the response lands, so there is
		// nothing to estimate up front.
		if need < 0 {
			return 0
		}
		return need
	}
	if need < 1 {
		need = 1
	}
	if lim := w.effLimit(); need > lim {
		need = lim
	}
	return need
}

// waitFor returns how long until `need` fits in the window. Zero means admit now.
func (w *window) waitFor(now time.Time, need int64) time.Duration {
	if w.unlimited() {
		return 0
	}
	w.prune(now)
	need = w.clampNeed(need)
	limit := w.effLimit()
	if w.total+need <= limit {
		return 0
	}
	rem := w.total
	for i := range w.entries {
		rem -= w.entries[i].w
		if rem+need <= limit {
			d := w.entries[i].at.Add(w.window).Sub(now)
			if d < 0 {
				return 0
			}
			return d
		}
	}
	if len(w.entries) == 0 {
		return 0
	}
	d := w.entries[len(w.entries)-1].at.Add(w.window).Sub(now)
	if d < 0 {
		return 0
	}
	return d
}

func (w *window) commit(now time.Time, need int64) uint64 {
	if w == nil {
		return 0
	}
	w.prune(now)
	need = w.clampNeed(need)
	w.nextID++
	id := w.nextID
	w.entries = append(w.entries, winEntry{at: now, w: need, id: id})
	w.total += need
	return id
}

// adjust corrects an entry to the token count the response actually reported and
// returns the change, which is what peers have to be told about (the estimate
// they were sent is now wrong by exactly this much).
func (w *window) adjust(id uint64, actual int64) int64 {
	if w == nil || id == 0 {
		return 0
	}
	if actual < 0 {
		actual = 0
	}
	for i := range w.entries {
		if w.entries[i].id != id {
			continue
		}
		delta := actual - w.entries[i].w
		w.entries[i].w = actual
		w.total += delta
		if w.total < 0 {
			w.total = 0
		}
		return delta
	}
	return 0
}

// applyRemote folds a peer's activity delta into the window.
//
// A positive delta is appended as one entry tagged with src, so it ages out on
// the local clock. A negative delta — a peer correcting an estimate downward
// after a response reported its real token count — is taken off that peer's
// newest entries first, since that is where the correction belongs. Anything
// left over is dropped: the entry it referred to has already aged out.
func (w *window) applyRemote(now time.Time, src string, delta int64) {
	if w == nil || src == "" || delta == 0 {
		return
	}
	w.prune(now)
	if delta > 0 {
		w.nextID++
		w.entries = append(w.entries, winEntry{at: now, w: delta, id: w.nextID, src: src})
		w.total += delta
		return
	}
	owed := -delta
	for i := len(w.entries) - 1; i >= 0 && owed > 0; i-- {
		e := &w.entries[i]
		if e.src != src {
			continue
		}
		take := e.w
		if take > owed {
			take = owed
		}
		e.w -= take
		w.total -= take
		owed -= take
	}
	if w.total < 0 {
		w.total = 0
	}
}

// totalBySource splits the window between this process and each peer. The peer
// map is nil when no peer has contributed.
func (w *window) totalBySource(now time.Time) (local int64, peers map[string]int64) {
	if w == nil {
		return 0, nil
	}
	w.prune(now)
	for _, e := range w.entries {
		if e.src == "" {
			local += e.w
			continue
		}
		if peers == nil {
			peers = make(map[string]int64, 2)
		}
		peers[e.src] += e.w
	}
	return local, peers
}

func (w *window) inWindow(now time.Time) int64 {
	if w == nil {
		return 0
	}
	w.prune(now)
	return w.total
}
