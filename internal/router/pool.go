package router

import (
	"context"
	"hash/fnv"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// Pool picks the next account index for a logical model.
type Pool struct {
	strategy string
	section  string // models | embedding_models
	modelID  string
	accs     []config.AccountEntry
	seq      atomic.Uint64
	gates    []*Gate           // one per account; shared with other pools on the same quota
	ests     []*tokenEstimator // one per account; never shared (see NewPool)
	breakers []*Breaker        // one per account; 429 cooldown skip
	owned    []*Gate           // gates to close when the pool owns its registry
}

// poolDeps are the shared pieces a pool needs: global defaults, the resolved
// quota table, and the engine's gate registry. All three are optional so a test
// can build a pool from account entries alone.
type poolDeps struct {
	cfg *config.Config
	idx *config.Index
	reg *gateRegistry
	// peers are the instance ids every gate accumulates outbound deltas for.
	peers []string
}

// NewPool constructs a pool for one logical model. modelID is used as a
// Prometheus label. Every account gets a gate: whether it throttles depends on
// its quota's limits, but the usage is counted either way.
//
// Gates come from deps.reg so that rows naming the same quota — here or in
// another model's pool — share one window. Without a registry the pool gets
// private gates, which it then closes itself.
//
// The token estimator stays per (model, account) even when the gate is shared:
// it is an EWMA of bytes per token, and feeding it two models' tokenizers would
// make it predict neither.
func NewPool(strategy, section, modelID string, accs []config.AccountEntry, deps poolDeps) *Pool {
	p := &Pool{
		strategy: strategy,
		section:  section,
		modelID:  modelID,
		accs:     accs,
		gates:    make([]*Gate, len(accs)),
		ests:     make([]*tokenEstimator, len(accs)),
		breakers: make([]*Breaker, len(accs)),
	}
	for i, a := range accs {
		cd := config.EffectiveBreakerCooldown(deps.cfg, a)
		p.breakers[i] = NewBreaker(cd, modelID, a.Provider)
		q := resolveQuota(deps.idx, section, modelID, a)
		if q.MaxTPM > 0 {
			p.ests[i] = newTokenEstimator(a.TPMEstimate)
		}
		gc := GateConfig{
			MaxConcurrency: q.MaxConcurrency,
			QueueCapacity:  q.QueueCapacity,
			MaxRPM:         q.MaxRPM,
			RPMWindow:      q.RPMWindow,
			MaxTPM:         q.MaxTPM,
			TPMWindow:      q.TPMWindow,
			Model:          modelID,
			Provider:       a.Provider,
			QuotaKey:       q.Key,
			Peers:          deps.peers,
		}
		if deps.reg == nil {
			g := NewGate(gc)
			p.gates[i] = g
			p.owned = append(p.owned, g)
			continue
		}
		p.gates[i] = deps.reg.gate(gc)
	}
	return p
}

// resolveQuota returns the effective limits for a routing row. The index holds
// them already merged (shared definition, then this instance's overrides); the
// account entry is the fallback for a row whose key is only a grouping label,
// and for tests that build a pool without an index.
func resolveQuota(idx *config.Index, section, modelID string, a config.AccountEntry) config.QuotaGroup {
	key := config.QuotaKey(section, modelID, a)
	if idx != nil {
		if q, ok := idx.QuotaByKey[key]; ok {
			return q
		}
	}
	return config.QuotaGroup{
		Key:            key,
		MaxRPM:         a.MaxRPM,
		RPMWindow:      a.RPMWindow,
		MaxTPM:         a.MaxTPM,
		TPMWindow:      a.TPMWindow,
		MaxConcurrency: a.MaxConcurrency,
		QueueCapacity:  a.QueueCapacity,
	}
}

// Close stops the dispatchers of gates this pool owns. When gates come from the
// engine's registry they outlive the pool and Engine.Close closes them, so this
// is a no-op — a shared gate must not be closed by whichever pool finishes
// first.
func (p *Pool) Close() {
	if p == nil {
		return
	}
	for _, g := range p.owned {
		g.Close()
	}
}

// gateRow pairs one routing row with the gate serving it.
type gateRow struct {
	gate   *Gate
	member GateMember
}

// gateRows lists the (gate, routing row) pairs of this pool. Gates that limit
// nothing are still listed: they carry the usage of an unlimited quota, which
// is exactly what the quota view exists to show.
func (p *Pool) gateRows() []gateRow {
	if p == nil {
		return nil
	}
	var out []gateRow
	for i, g := range p.gates {
		if g == nil {
			continue
		}
		var acc config.AccountEntry
		if i < len(p.accs) {
			acc = p.accs[i]
		}
		br := p.Breaker(i)
		out = append(out, gateRow{
			gate: g,
			member: GateMember{
				Section:      p.section,
				Model:        p.modelID,
				Provider:     acc.Provider,
				Kind:         acc.Kind,
				BreakerOpen:  br.IsOpen(),
				BreakerTrips: br.Trips(),
			},
		})
	}
	return out
}

// gateNoop is returned for out-of-range indices (the engine should not call
// Gate with a bad idx). It has no admitter, so Acquire is a pure passthrough.
var gateNoop = &Gate{}

// noopBreaker is a closed breaker (never tripped by the engine for normal indices).
var noopBreaker = NewBreaker(30*time.Second, "_", "_noop")

// Gate returns the Gate for the account at idx, or a passthrough Gate when idx
// is out of range. The returned pointer is always non-nil.
//
// It also hands this row's token estimator to the route log, because the gate
// may be shared with rows of other models and must not use its own.
func (p *Pool) Gate(ctx context.Context, idx int) *Gate {
	if idx < 0 || idx >= len(p.gates) || p.gates[idx] == nil {
		// A no-op gate (no admitter → passthrough).
		return gateNoop
	}
	if idx < len(p.ests) && p.ests[idx] != nil {
		if rl := RouteLogFrom(ctx); rl != nil {
			rl.est = p.ests[idx]
		}
	}
	return p.gates[idx]
}

// Breaker returns the per-account 429 circuit breaker, or a safe no-op when out of range.
func (p *Pool) Breaker(idx int) *Breaker {
	if idx >= 0 && idx < len(p.breakers) && p.breakers[idx] != nil {
		return p.breakers[idx]
	}
	return noopBreaker
}

// Pick returns an index into accs.
func (p *Pool) Pick() int {
	n := len(p.accs)
	if n == 0 {
		return 0
	}
	switch p.strategy {
	case "weighted":
		return pickWeighted(p.accs)
	case "random":
		return rand.IntN(n)
	case "pin":
		return 0
	default: // round_robin
		v := p.seq.Add(1) - 1
		return int(v % uint64(n))
	}
}

// PickByHash returns a deterministic index into accs for a stable affinity key (FNV-1a).
func (p *Pool) PickByHash(key string) int {
	n := len(p.accs)
	if n == 0 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % uint32(n))
}

func pickWeighted(accs []config.AccountEntry) int {
	total := 0
	for _, a := range accs {
		w := a.Weight
		if w <= 0 {
			w = 1
		}
		total += w
	}
	if total <= 0 {
		return 0
	}
	r := rand.IntN(total)
	cum := 0
	for i, a := range accs {
		w := a.Weight
		if w <= 0 {
			w = 1
		}
		cum += w
		if r < cum {
			return i
		}
		if i == len(accs)-1 {
			return i
		}
	}
	return len(accs) - 1
}

// NextIndices returns other account indices to try after a failed attempt (round-robin order).
func NextIndices(failedIdx, n int) []int {
	if n <= 1 {
		return nil
	}
	var out []int
	for i := 1; i < n; i++ {
		out = append(out, (failedIdx+i)%n)
	}
	return out
}
