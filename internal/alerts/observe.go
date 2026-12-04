package alerts

import (
	"fmt"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
)

// observation is one rule's condition holding for one subject in this pass.
// Rules only report violations: a subject absent from the list is healthy.
type observation struct {
	rule      Rule
	subject   string
	value     float64
	threshold float64
	summary   string
}

func (e *Evaluator) observe(now time.Time) []observation {
	snap := e.quotas.Snapshot()
	var obs []observation
	obs = append(obs, e.observeQuotas(snap)...)
	obs = append(obs, e.observeSampler(snap)...)
	obs = append(obs, e.observePeers(snap)...)
	return obs
}

func (e *Evaluator) observeQuotas(snap quotastats.Snapshot) []observation {
	t := e.opts.Thresholds
	util := t.utilization()
	eta := t.queueETA().Seconds()
	var obs []observation
	for _, q := range snap.Quotas {
		if u := q.Utilization(); u >= util {
			obs = append(obs, observation{
				rule:      rule(RuleQuotaUtilization),
				subject:   q.QuotaKey,
				value:     u,
				threshold: util,
				summary: fmt.Sprintf("%s is at %.0f%% of its limit (%s)",
					q.QuotaKey, u*100, utilizationDetail(q)),
			})
		}
		if q.ETASeconds >= eta {
			obs = append(obs, observation{
				rule:      rule(RuleQueueETA),
				subject:   q.QuotaKey,
				value:     q.ETASeconds,
				threshold: eta,
				summary: fmt.Sprintf("%s is quoting a %.0fs wait to be admitted (%d waiting, %d in flight)",
					q.QuotaKey, q.ETASeconds, q.Waiting, q.Active),
			})
		}
		if o, ok := e.counterMoved(RuleUpstreamThrottle, q.QuotaKey, q.BreakerTripsTotal, func(delta int64) string {
			return fmt.Sprintf("%s: %d breaker trip(s) — the vendor is refusing traffic", q.QuotaKey, delta)
		}); ok {
			obs = append(obs, o)
		}
	}
	return obs
}

// utilizationDetail names the side that is close to the limit and, on a shared
// quota, how much of it is not this instance's traffic — the first thing worth
// knowing before touching anything.
func utilizationDetail(q quotastats.QuotaState) string {
	side := "rpm"
	used, limit, peer := q.RPMInWindow, q.MaxRPM, q.PeerRPMInWindow
	if q.TPMUtilization() > q.RPMUtilization() {
		side, used, limit, peer = "tpm", q.TPMInWindow, q.MaxTPM, q.PeerTPMInWindow
	}
	if peer > 0 {
		return fmt.Sprintf("%s %d/%d, %d of it from other instances", side, used, limit, peer)
	}
	return fmt.Sprintf("%s %d/%d", side, used, limit)
}

func (e *Evaluator) observeSampler(snap quotastats.Snapshot) []observation {
	subject := snap.InstanceID
	if subject == "" {
		subject = e.opts.InstanceID
	}
	if o, ok := e.counterMoved(RuleSamplesDropped, subject, snap.Dropped, func(delta int64) string {
		return fmt.Sprintf("%d quota sample(s) dropped: the recorder is behind, so history has gaps", delta)
	}); ok {
		return []observation{o}
	}
	return nil
}

func (e *Evaluator) observePeers(snap quotastats.Snapshot) []observation {
	if e.peers == nil {
		return nil
	}
	fleet := e.peers.Status()
	if !fleet.Enabled {
		return nil
	}
	stale := e.opts.Thresholds.peerStaleness()
	contrib := peerContribution(snap)
	localBusy := hasLocalTraffic(snap)
	var obs []observation
	for _, p := range fleet.Peers {
		if !p.Reachable {
			// Never answered: report it as unreachable rather than as stale, so
			// "was working, went quiet" stays a distinct and scarier signal.
			obs = append(obs, observation{
				rule:      rule(RulePeerUnreachable),
				subject:   p.ID,
				value:     float64(p.ConsecutiveFail),
				threshold: 0,
				summary: fmt.Sprintf("%s (%s) has never answered: %s",
					p.ID, p.BaseURL, orUnknown(p.LastError)),
			})
			continue
		}
		if p.SilentSeconds >= stale.Seconds() {
			obs = append(obs, observation{
				rule:      rule(RulePeerStale),
				subject:   p.ID,
				value:     p.SilentSeconds,
				threshold: stale.Seconds(),
				summary: fmt.Sprintf("%s has been silent for %.0fs; its share of the shared quotas is unaccounted for (%s)",
					p.ID, p.SilentSeconds, orUnknown(p.LastError)),
			})
			// A stale peer contributing nothing is the same fault reported twice.
			continue
		}
		if localBusy && contrib[p.ID] == 0 {
			obs = append(obs, observation{
				rule:      rule(RulePeerNoTraffic),
				subject:   p.ID,
				value:     0,
				threshold: 0,
				summary: fmt.Sprintf("%s is exchanging normally but has reported no usage while this instance has traffic",
					p.ID),
			})
		}
		if o, ok := e.counterMoved(RulePeerUnknownQuota, p.ID, p.UnknownQuotas, func(delta int64) string {
			return fmt.Sprintf("%s reported %d quota key(s) this instance does not route; the two configs disagree", p.ID, delta)
		}); ok {
			obs = append(obs, o)
		}
	}
	return obs
}

// counterMoved reports a violation when a cumulative counter has grown since the
// previous pass. The first pass only records the baseline: a counter that was
// already non-zero at startup describes something that happened before this
// process existed.
func (e *Evaluator) counterMoved(ruleID, subject string, total int64, summary func(delta int64) string) (observation, bool) {
	k := stateKey{rule: ruleID, subject: subject}
	e.mu.Lock()
	prev, seen := e.counters[k]
	e.counters[k] = total
	e.mu.Unlock()
	if !seen || total <= prev {
		return observation{}, false
	}
	delta := total - prev
	return observation{
		rule:      rule(ruleID),
		subject:   subject,
		value:     float64(delta),
		threshold: 0,
		summary:   summary(delta),
	}, true
}

// peerContribution totals what each peer has reported across every quota.
func peerContribution(snap quotastats.Snapshot) map[string]int64 {
	out := map[string]int64{}
	for _, q := range snap.Quotas {
		for id, u := range q.Peers {
			out[id] += u.RPM + u.TPM
		}
	}
	return out
}

// hasLocalTraffic reports whether this instance is serving anything, which is
// what makes "a peer reported nothing" suspicious rather than just quiet.
func hasLocalTraffic(snap quotastats.Snapshot) bool {
	for _, q := range snap.Quotas {
		if q.LocalRPMInWindow > 0 || q.LocalTPMInWindow > 0 {
			return true
		}
	}
	return false
}

func orUnknown(s string) string {
	if s == "" {
		return "no error reported yet"
	}
	return s
}
