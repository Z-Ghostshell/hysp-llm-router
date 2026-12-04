// Package alerts turns the router's own quota and peer telemetry into a small
// set of named alerts.
//
// It replaces an external rules engine rather than reimplementing one: the
// catalog is fixed, only the thresholds are configurable, and there is no
// expression language. Three router instances each run their own evaluator over
// their own view, which is the same shape the rest of this observability stack
// has — in-process signal, own Postgres, own admin API.
//
// Nothing here may affect request handling. Evaluation reads snapshots, and both
// persistence and the webhook are best-effort.
package alerts

import "time"

// Severity ranks an alert. Critical means the fleet is silently mis-limiting —
// the cross-instance exchange is the thing whose failure is invisible from the
// request path, so its rules outrank everything else.
type Severity string

// Severity levels.
const (
	SeverityCritical Severity = "critical"
	SeverityWarning  Severity = "warning"
)

// kind is how a rule decides, which also decides what its For duration means.
type kind int

const (
	// kindGauge compares a value against a threshold. For debounces the start:
	// the condition must hold that long before the alert fires, and it resolves
	// as soon as the value comes back.
	kindGauge kind = iota
	// kindCounter watches a cumulative counter. Any movement fires at once —
	// a counter that only ever goes up is already evidence, not noise — and For
	// is instead the quiet period before it resolves.
	kindCounter
)

// SubjectKind names what a rule's subject identifies, so a UI can link to it.
const (
	SubjectQuota    = "quota"
	SubjectPeer     = "peer"
	SubjectInstance = "instance"
)

// Rule is one entry in the catalog.
type Rule struct {
	ID          string        `json:"id"`
	Severity    Severity      `json:"severity"`
	SubjectKind string        `json:"subject_kind"`
	For         time.Duration `json:"-"`
	// Description says what firing means, not what the condition is: the
	// condition is in the summary of each individual alert.
	Description string `json:"description"`

	kind kind
}

// ForSeconds exposes For to JSON without leaking Go's duration encoding.
func (r Rule) ForSeconds() float64 { return r.For.Seconds() }

// Rule ids. These are stable: they are written to llm_router_alert_events and
// matched by whatever consumes the webhook.
const (
	RuleQuotaUtilization = "quota_utilization_high"
	RuleQueueETA         = "queue_eta_high"
	RuleUpstreamThrottle = "upstream_throttling"
	RulePeerStale        = "peer_stale"
	RulePeerUnreachable  = "peer_unreachable"
	RulePeerUnknownQuota = "peer_unknown_quota_key"
	RulePeerNoTraffic    = "peer_no_contribution"
	RuleSamplesDropped   = "quota_samples_dropped"
)

// catalog is every rule, in the order they matter to an operator.
var catalog = []Rule{
	{
		ID:          RulePeerStale,
		Severity:    SeverityCritical,
		SubjectKind: SubjectPeer,
		For:         2 * time.Minute,
		kind:        kindGauge,
		Description: "A peer that was reporting has gone quiet, so its share of the shared quotas is being spent unseen. This is the failure the request path cannot show: limiting silently reverts to per-instance and the vendor sees the sum.",
	},
	{
		ID:          RulePeerUnreachable,
		Severity:    SeverityCritical,
		SubjectKind: SubjectPeer,
		For:         5 * time.Minute,
		kind:        kindGauge,
		Description: "A peer is enabled but has never answered, so it has never been part of the shared windows. Usually a wrong base_url, a missing peer key, or no route between the clusters.",
	},
	{
		ID:          RulePeerUnknownQuota,
		Severity:    SeverityWarning,
		SubjectKind: SubjectPeer,
		For:         10 * time.Minute,
		kind:        kindCounter,
		Description: "A peer is reporting quota keys this instance does not route. The two configurations disagree, so usage both sides believe is shared is being dropped on arrival.",
	},
	{
		ID:          RulePeerNoTraffic,
		Severity:    SeverityWarning,
		SubjectKind: SubjectPeer,
		For:         10 * time.Minute,
		kind:        kindGauge,
		Description: "A peer is exchanging normally but has contributed nothing while this instance has traffic. Either it is genuinely idle or its own gates are not counting.",
	},
	{
		ID:          RuleUpstreamThrottle,
		Severity:    SeverityWarning,
		SubjectKind: SubjectQuota,
		For:         10 * time.Minute,
		kind:        kindCounter,
		Description: "A breaker on this quota is tripping, which means the vendor is refusing traffic. This is the ground truth the whole shared-quota mechanism exists to prevent.",
	},
	{
		ID:          RuleQuotaUtilization,
		Severity:    SeverityWarning,
		SubjectKind: SubjectQuota,
		For:         5 * time.Minute,
		kind:        kindGauge,
		Description: "A quota is running near its configured limit, so requests are about to start queueing or being throttled.",
	},
	{
		ID:          RuleQueueETA,
		Severity:    SeverityWarning,
		SubjectKind: SubjectQuota,
		For:         5 * time.Minute,
		kind:        kindGauge,
		Description: "The estimated wait to be admitted on this quota is long enough that callers are likely timing out instead of waiting.",
	},
	{
		ID:          RuleSamplesDropped,
		Severity:    SeverityWarning,
		SubjectKind: SubjectInstance,
		For:         5 * time.Minute,
		kind:        kindCounter,
		Description: "The sampler is dropping rows because its writer is behind, so the history these alerts and the dashboard read has gaps.",
	},
}

// Catalog returns every rule, for the admin API and the UI.
func Catalog() []Rule {
	out := make([]Rule, len(catalog))
	copy(out, catalog)
	return out
}

func rule(id string) Rule {
	for _, r := range catalog {
		if r.ID == id {
			return r
		}
	}
	// Unreachable: ids are constants in this package.
	return Rule{ID: id, Severity: SeverityWarning, kind: kindGauge}
}
