package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// ErrUnknownModel is returned by SetPin/ClearPin when the logical id is not configured.
var ErrUnknownModel = errors.New("unknown model")

// ErrPinNotCandidate is returned when the requested provider/kind is not on the model's routing list.
var ErrPinNotCandidate = errors.New("provider is not a routing candidate for this model")

// ErrNotPinStrategy is returned when SetPin is called on a model that is not strategy: pin.
var ErrNotPinStrategy = errors.New("routing pin is only allowed when strategy is pin")

// RoutePin is an in-memory override selecting one routing row for a logical model.
// It is process-local: a restart discards it and traffic returns to the YAML default.
type RoutePin struct {
	Provider string
	Kind     string // YAML account kind; empty matches the first row with Provider
}

// RoutingCandidate is one YAML routing.accounts row as shown to operators.
type RoutingCandidate struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind,omitempty"`
	Quota    string `json:"quota,omitempty"`
}

// RoutingRow is one logical model's candidate list plus the live pin, if any.
type RoutingRow struct {
	Model       string             `json:"model"`
	Section     string             `json:"section"`
	Strategy    string             `json:"strategy"`
	YAMLDefault RoutingCandidate   `json:"yaml_default"`
	Active      RoutingCandidate   `json:"active"`
	Pinned      bool               `json:"pinned"`
	Candidates  []RoutingCandidate `json:"candidates"`
}

type modelRoute struct {
	section string
	model   config.Model
	pool    *Pool
}

func (e *Engine) lookupModel(logical string) (modelRoute, bool) {
	if e == nil || e.idx == nil {
		return modelRoute{}, false
	}
	if m, ok := e.idx.Models[logical]; ok {
		return modelRoute{section: config.SectionModels, model: m, pool: e.pools[logical]}, true
	}
	if m, ok := e.idx.EmbeddingModels[logical]; ok {
		return modelRoute{section: config.SectionEmbeddingModels, model: m, pool: e.embeddingPools[logical]}, true
	}
	return modelRoute{}, false
}

func accountMatchesPin(a config.AccountEntry, pin RoutePin) bool {
	if a.Provider != pin.Provider {
		return false
	}
	if pin.Kind == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(a.Kind), pin.Kind)
}

func findPinIndex(accs []config.AccountEntry, pin RoutePin) (int, bool) {
	for i, a := range accs {
		if accountMatchesPin(a, pin) {
			return i, true
		}
	}
	return 0, false
}

func candidateFromAccount(a config.AccountEntry) RoutingCandidate {
	return RoutingCandidate{
		Provider: a.Provider,
		Kind:     strings.TrimSpace(a.Kind),
		Quota:    strings.TrimSpace(a.Quota),
	}
}

// SetPin stores an ephemeral override for logical. provider must name a routing row;
// kind, when set, must match that row's YAML kind.
func (e *Engine) SetPin(logical, provider, kind string) error {
	if e == nil {
		return ErrUnknownModel
	}
	logical = strings.TrimSpace(logical)
	provider = strings.TrimSpace(provider)
	kind = strings.TrimSpace(kind)
	mr, ok := e.lookupModel(logical)
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownModel, logical)
	}
	if !strings.EqualFold(strings.TrimSpace(mr.model.Routing.Strategy), "pin") {
		return fmt.Errorf("%w (model %q uses %q)", ErrNotPinStrategy, logical, mr.model.Routing.Strategy)
	}
	if provider == "" {
		return fmt.Errorf("%w: provider is required", ErrPinNotCandidate)
	}
	pin := RoutePin{Provider: provider, Kind: kind}
	if _, ok := findPinIndex(mr.model.Routing.Accounts, pin); !ok {
		return fmt.Errorf("%w %q (kind %q) for model %q", ErrPinNotCandidate, provider, kind, logical)
	}
	e.pins.Store(logical, pin)
	slog.Info("route.pin_set", "model", logical, "provider", provider, "kind", kind)
	return nil
}

// ClearPin drops the overlay for logical. Unknown models error; a missing pin is a no-op.
func (e *Engine) ClearPin(logical string) error {
	if e == nil {
		return ErrUnknownModel
	}
	logical = strings.TrimSpace(logical)
	if _, ok := e.lookupModel(logical); !ok {
		return fmt.Errorf("%w %q", ErrUnknownModel, logical)
	}
	e.pins.Delete(logical)
	slog.Info("route.pin_clear", "model", logical)
	return nil
}

// Pin returns the stored overlay for logical, if any. It does not validate against YAML.
func (e *Engine) Pin(logical string) (RoutePin, bool) {
	if e == nil {
		return RoutePin{}, false
	}
	v, ok := e.pins.Load(logical)
	if !ok {
		return RoutePin{}, false
	}
	pin, ok := v.(RoutePin)
	if !ok {
		return RoutePin{}, false
	}
	return pin, true
}

func (e *Engine) livePinIndex(logical string, accs []config.AccountEntry) (int, bool) {
	pin, ok := e.Pin(logical)
	if !ok {
		return 0, false
	}
	idx, ok := findPinIndex(accs, pin)
	if !ok {
		slog.Warn("route.pin_stale",
			"model", logical,
			"provider", pin.Provider,
			"kind", pin.Kind,
		)
		return 0, false
	}
	return idx, true
}

// pickAccountIndex chooses the first pool index for this request.
// Order: exact provider-id affinity (LRO / xAI video) → live pin → hash affinity → Pool.Pick.
func (e *Engine) pickAccountIndex(logical string, pool *Pool, accs []config.AccountEntry, opts routeOpts) (idx int, pinned bool) {
	if opts.affinityByProviderID && opts.affinityKey != "" {
		for i, a := range accs {
			if a.Provider == opts.affinityKey {
				return i, false
			}
		}
	}
	if i, ok := e.livePinIndex(logical, accs); ok {
		return i, true
	}
	if pool == nil {
		return 0, false
	}
	if opts.affinityKey != "" {
		return pool.PickByHash(opts.affinityKey), false
	}
	return pool.Pick(), false
}

// accountIndices is the single place that builds the account walk for a request.
// A live pin, or strategy pin, never walks the rest of the pool.
func (e *Engine) accountIndices(ctx context.Context, logical string, pool *Pool, accs []config.AccountEntry, opts routeOpts) []int {
	first, pinned := e.pickAccountIndex(logical, pool, accs, opts)
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.Pinned = pinned
	}
	walk := opts.allowFallbacks && !pinned
	if pool != nil && pool.strategy == "pin" {
		walk = false
	}
	if !walk {
		return []int{first}
	}
	return append([]int{first}, NextIndices(first, len(accs))...)
}

func routingRowFor(logical string, mr modelRoute, pin RoutePin, pinOK bool) RoutingRow {
	accs := mr.model.Routing.Accounts
	cands := make([]RoutingCandidate, 0, len(accs))
	for _, a := range accs {
		cands = append(cands, candidateFromAccount(a))
	}
	var def RoutingCandidate
	if len(accs) > 0 {
		def = candidateFromAccount(accs[0])
	}
	row := RoutingRow{
		Model:       logical,
		Section:     mr.section,
		Strategy:    mr.model.Routing.Strategy,
		YAMLDefault: def,
		Active:      def,
		Candidates:  cands,
	}
	if pinOK {
		if idx, ok := findPinIndex(accs, pin); ok {
			row.Pinned = true
			row.Active = candidateFromAccount(accs[idx])
		}
	}
	return row
}

// RoutingSnapshot lists models whose YAML strategy is pin (candidate-list switch).
func (e *Engine) RoutingSnapshot() []RoutingRow {
	if e == nil || e.idx == nil {
		return nil
	}
	seen := map[string]struct{}{}
	var out []RoutingRow
	add := func(logical string, mr modelRoute) {
		if _, ok := seen[logical]; ok {
			return
		}
		if !strings.EqualFold(strings.TrimSpace(mr.model.Routing.Strategy), "pin") {
			return
		}
		pin, pinOK := e.Pin(logical)
		if len(mr.model.Routing.Accounts) < 2 && !pinOK {
			return
		}
		seen[logical] = struct{}{}
		out = append(out, routingRowFor(logical, mr, pin, pinOK))
	}
	for mid, m := range e.idx.Models {
		add(mid, modelRoute{section: config.SectionModels, model: m, pool: e.pools[mid]})
	}
	for mid, m := range e.idx.EmbeddingModels {
		add(mid, modelRoute{section: config.SectionEmbeddingModels, model: m, pool: e.embeddingPools[mid]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].Model < out[j].Model
	})
	return out
}
