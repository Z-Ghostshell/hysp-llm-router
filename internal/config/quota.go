package config

import (
	"fmt"
	"strings"
)

// Section names used to scope model ids; a logical model id is only unique
// within its section.
const (
	SectionModels          = "models"
	SectionEmbeddingModels = "embedding_models"
)

// DefaultQuotaKey synthesizes the quota key for an account entry that does not
// declare one. It reproduces today's boundary exactly — one window per
// (section, model, provider, effective kind) — so leaving `quota` unset is a
// no-op. Only an explicit key merges windows.
func DefaultQuotaKey(section, modelID string, acc AccountEntry) string {
	kind := strings.TrimSpace(acc.Kind)
	return fmt.Sprintf("%s/%s|%s|%s", section, modelID, strings.TrimSpace(acc.Provider), kind)
}

// QuotaKey returns the key this row belongs to: its explicit `quota` when set,
// otherwise the synthesized default.
func QuotaKey(section, modelID string, acc AccountEntry) string {
	if q := strings.TrimSpace(acc.Quota); q != "" {
		return q
	}
	return DefaultQuotaKey(section, modelID, acc)
}

// validateQuotaKeyName checks the character set. The key travels through the
// sampling table, the admin API, the dashboard and the peer protocol, so it is
// held to lowercase `[a-z0-9._/-]`. The shape (how many segments, what they
// mean) is a documented convention rather than a rule: an Azure boundary is
// resource × deployment, a Vertex one is project × region × base model, and an
// ElevenLabs one is the whole account, so a fixed segment count would only
// force empty segments.
func validateQuotaKeyName(key string) error {
	if key == "" {
		return fmt.Errorf("quota key must not be empty")
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '/', r == '-':
		default:
			return fmt.Errorf("quota key %q: invalid character %q (allowed: lowercase letters, digits, and . _ / -)", key, r)
		}
	}
	return nil
}

// quotaMember records where a quota key was referenced, so a mismatch between
// two members can name both rows.
type quotaMember struct {
	section string
	modelID string
	acc     AccountEntry
}

func (m quotaMember) String() string {
	if m.acc.Kind != "" {
		return fmt.Sprintf("%s[%q] provider %q kind %q", m.section, m.modelID, m.acc.Provider, m.acc.Kind)
	}
	return fmt.Sprintf("%s[%q] provider %q", m.section, m.modelID, m.acc.Provider)
}

// quotaLimits are the per-boundary settings that a shared gate can only hold
// one of.
type quotaLimits struct {
	maxRPM         int
	rpmWindow      string
	maxTPM         int64
	tpmWindow      string
	maxConcurrency int
	queueCapacity  int
}

func limitsOf(acc AccountEntry) quotaLimits {
	return quotaLimits{
		maxRPM:         acc.MaxRPM,
		rpmWindow:      acc.RPMWindow.String(),
		maxTPM:         acc.MaxTPM,
		tpmWindow:      acc.TPMWindow.String(),
		maxConcurrency: acc.MaxConcurrency,
		queueCapacity:  acc.QueueCapacity,
	}
}

// mismatch names the first field the two members disagree on, or "" when they
// agree.
func (a quotaLimits) mismatch(b quotaLimits) string {
	switch {
	case a.maxRPM != b.maxRPM:
		return fmt.Sprintf("max_rpm (%d vs %d)", a.maxRPM, b.maxRPM)
	case a.rpmWindow != b.rpmWindow:
		return fmt.Sprintf("rpm_window (%s vs %s)", a.rpmWindow, b.rpmWindow)
	case a.maxTPM != b.maxTPM:
		return fmt.Sprintf("max_tpm (%d vs %d)", a.maxTPM, b.maxTPM)
	case a.tpmWindow != b.tpmWindow:
		return fmt.Sprintf("tpm_window (%s vs %s)", a.tpmWindow, b.tpmWindow)
	case a.maxConcurrency != b.maxConcurrency:
		return fmt.Sprintf("max_concurrency (%d vs %d)", a.maxConcurrency, b.maxConcurrency)
	case a.queueCapacity != b.queueCapacity:
		return fmt.Sprintf("queue_capacity (%d vs %d)", a.queueCapacity, b.queueCapacity)
	}
	return ""
}

// quotaGroups collects the members of every quota key across all routed rows,
// then resolves each key's effective limits from the shared definition and this
// instance's overrides.
type quotaGroups struct {
	order   []string
	members map[string][]quotaMember
	defs    map[string]QuotaDef
	over    map[string]QuotaOverride
}

func newQuotaGroups(defs map[string]QuotaDef, over map[string]QuotaOverride) *quotaGroups {
	return &quotaGroups{members: map[string][]quotaMember{}, defs: defs, over: over}
}

func (g *quotaGroups) add(section, modelID string, acc AccountEntry) {
	key := QuotaKey(section, modelID, acc)
	if _, seen := g.members[key]; !seen {
		g.order = append(g.order, key)
	}
	g.members[key] = append(g.members[key], quotaMember{section: section, modelID: modelID, acc: acc})
}

// snapshot exports the grouping and the resolved limits for the engine and the
// startup summary.
func (g *quotaGroups) snapshot() []QuotaGroup {
	out := make([]QuotaGroup, 0, len(g.order))
	for _, key := range g.order {
		members := g.members[key]
		def, defined := g.defs[key]
		grp := QuotaGroup{
			Key:      key,
			Explicit: strings.TrimSpace(members[0].acc.Quota) != "",
			Defined:  defined,
			Note:     def.Note,
		}
		if defined {
			grp.MaxRPM = def.MaxRPM
			grp.RPMWindow = def.RPMWindow
			grp.MaxTPM = def.MaxTPM
			grp.TPMWindow = def.TPMWindow
		} else {
			grp.MaxRPM = members[0].acc.MaxRPM
			grp.RPMWindow = members[0].acc.RPMWindow
			grp.MaxTPM = members[0].acc.MaxTPM
			grp.TPMWindow = members[0].acc.TPMWindow
		}
		// Local protection knobs merge in three layers: this instance's
		// override wins, then the shared default, then whatever the account
		// entries carry. A pointer keeps an explicit 0 (unlimited) from being
		// mistaken for "unset".
		grp.MaxConcurrency = members[0].acc.MaxConcurrency
		grp.QueueCapacity = members[0].acc.QueueCapacity
		if defined {
			if def.MaxConcurrency != nil {
				grp.MaxConcurrency = *def.MaxConcurrency
			}
			if def.QueueCapacity != nil {
				grp.QueueCapacity = *def.QueueCapacity
			}
		}
		if ov, ok := g.over[key]; ok {
			if ov.MaxConcurrency != nil {
				grp.MaxConcurrency = *ov.MaxConcurrency
			}
			if ov.QueueCapacity != nil {
				grp.QueueCapacity = *ov.QueueCapacity
			}
		}
		for _, m := range members {
			grp.Members = append(grp.Members, QuotaGroupMember{
				Section:  m.section,
				ModelID:  m.modelID,
				Provider: m.acc.Provider,
				Kind:     m.acc.Kind,
			})
		}
		out = append(out, grp)
	}
	return out
}

// validate checks the grouping against the quota table.
//
// A gate is shared by every member of a key, so each setting can hold only one
// value. Where the value comes from depends on whether the key is defined: a
// defined key carries the numbers itself, and an account entry that also writes
// them is a conflict rather than a duplicate. An undefined key is only a
// grouping label, so its members have to agree on what they wrote.
func (g *quotaGroups) validate() error {
	for _, key := range g.order {
		members := g.members[key]
		if strings.TrimSpace(members[0].acc.Quota) != "" {
			if err := validateQuotaKeyName(key); err != nil {
				return fmt.Errorf("%s: %w", members[0], err)
			}
		}
		def, defined := g.defs[key]
		if defined {
			if err := g.validateDefined(key, def, members); err != nil {
				return err
			}
		} else {
			first := limitsOf(members[0].acc)
			for _, m := range members[1:] {
				if field := first.mismatch(limitsOf(m.acc)); field != "" {
					return fmt.Errorf("quota %q: %s and %s disagree on %s; members of one quota share a single gate",
						key, members[0], m, field)
				}
			}
			continue
		}
		// The shared definition owns the rate limits; the entries may still
		// carry the local protection knobs during migration, and those must
		// agree because the gate is one.
		first := limitsOf(members[0].acc)
		for _, m := range members[1:] {
			other := limitsOf(m.acc)
			if first.maxConcurrency != other.maxConcurrency {
				return fmt.Errorf("quota %q: %s and %s disagree on max_concurrency (%d vs %d); move it into the quota definition",
					key, members[0], m, first.maxConcurrency, other.maxConcurrency)
			}
			if first.queueCapacity != other.queueCapacity {
				return fmt.Errorf("quota %q: %s and %s disagree on queue_capacity (%d vs %d); move it into the quota definition",
					key, members[0], m, first.queueCapacity, other.queueCapacity)
			}
		}
	}
	return g.validateOverrides()
}

// validateDefined rejects a row that contradicts the definition it references.
func (g *quotaGroups) validateDefined(key string, def QuotaDef, members []quotaMember) error {
	for _, m := range members {
		acc := m.acc
		for _, dup := range []struct {
			field string
			set   bool
		}{
			{"max_rpm", acc.MaxRPM != 0},
			{"rpm_window", acc.RPMWindow != 0},
			{"max_tpm", acc.MaxTPM != 0},
			{"tpm_window", acc.TPMWindow != 0},
		} {
			if dup.set {
				return fmt.Errorf("quota %q defines the limits, so %s must not also set %s; two numbers for one boundary will drift apart",
					key, m, dup.field)
			}
		}
		if len(def.Providers) == 0 {
			continue
		}
		provider := strings.TrimSpace(acc.Provider)
		allowed := false
		for _, id := range def.Providers {
			if strings.TrimSpace(id) == provider {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("quota %q lists providers %s, but %s uses provider %q; a row drawing on a boundary must belong to it",
				key, strings.Join(def.Providers, ", "), m, provider)
		}
	}
	return nil
}

// validateOverrides rejects an override for a key nothing here uses. A typo
// would otherwise leave the instance silently running the shared default.
func (g *quotaGroups) validateOverrides() error {
	for _, key := range sortedQuotaKeys(g.over) {
		if _, active := g.members[key]; active {
			continue
		}
		if _, defined := g.defs[key]; defined {
			// Defined but not routed here: the override is inert rather than
			// wrong, which is normal for a file shared by three instances.
			continue
		}
		return fmt.Errorf("quota_overrides %q: no quota by that name is defined or referenced", key)
	}
	return nil
}

// unreferenced lists defined keys no routing row here draws on. Normal with a
// shared file — another instance may be using them — so this is a warning.
func (g *quotaGroups) unreferenced() []string {
	var out []string
	for _, key := range sortedQuotaKeys(g.defs) {
		if _, active := g.members[key]; !active {
			out = append(out, key)
		}
	}
	return out
}
