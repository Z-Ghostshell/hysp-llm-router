package router

// gateRegistry hands out one Gate per quota key. Two routing rows that name the
// same quota draw on one upstream rate limit, so they must also share one gate:
// a gate per row would let each of them spend the full limit.
//
// The registry is built while the engine is constructed — single-threaded — and
// is read-only afterwards, so it needs no lock.
type gateRegistry struct {
	gates map[string]*Gate
	order []string
}

func newGateRegistry() *gateRegistry {
	return &gateRegistry{gates: map[string]*Gate{}}
}

// gate returns the gate for cfg.QuotaKey, creating it on first use. Later rows
// on the same key reuse the existing gate; config validation has already
// checked that they agree on the limits, so cfg is only read for the first one.
func (r *gateRegistry) gate(cfg GateConfig) *Gate {
	if r == nil {
		return NewGate(cfg)
	}
	if g, ok := r.gates[cfg.QuotaKey]; ok {
		return g
	}
	g := NewGate(cfg)
	r.gates[cfg.QuotaKey] = g
	r.order = append(r.order, cfg.QuotaKey)
	return g
}

// close stops every dispatcher. Gate.Close is idempotent, so a gate shared by
// several pools is safe to close once here.
func (r *gateRegistry) close() {
	if r == nil {
		return
	}
	for _, key := range r.order {
		r.gates[key].Close()
	}
}
