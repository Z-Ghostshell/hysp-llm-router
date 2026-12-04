package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// QuotaDef is one upstream rate-limit boundary, declared once and referenced by
// every routing row that draws on it.
//
// The numbers here are facts about the vendor account, not about a deployment,
// which is why they can live in a file shared by every instance: three routers
// pointed at one Azure deployment face one 15k RPM allowance between them, no
// matter how many replicas each runs.
type QuotaDef struct {
	// Providers, when set, restricts which provider ids may reference this
	// quota. It is a review aid, not a routing input: the account entry still
	// names its own provider.
	Providers []string `yaml:"providers"`
	// UpstreamModel records the upstream deployment or model this boundary is
	// scoped to. It only feeds the duplicate-boundary check, so a vendor that
	// allocates quota per deployment (Azure) should set it.
	UpstreamModel string `yaml:"upstream_model"`

	MaxRPM    int           `yaml:"max_rpm"`    // 0 = unlimited
	RPMWindow time.Duration `yaml:"rpm_window"` // 0 = 60s
	MaxTPM    int64         `yaml:"max_tpm"`    // 0 = unlimited
	TPMWindow time.Duration `yaml:"tpm_window"` // 0 = 60s

	// MaxConcurrency and QueueCapacity protect this router rather than the
	// vendor, so the shared file only carries a default an instance may
	// override. A pointer distinguishes "unset" from an explicit 0, which means
	// unlimited and must survive the merge.
	MaxConcurrency *int `yaml:"max_concurrency"`
	QueueCapacity  *int `yaml:"queue_capacity"`

	// Note says what the boundary actually is (deployment level, project ×
	// region × base model, whole account). Free text, for review and triage.
	Note string `yaml:"note"`
}

// QuotaOverride is an instance's deviation from a shared quota's local
// protection defaults. Rate limits are deliberately absent: those belong to the
// vendor account and must stay identical everywhere.
type QuotaOverride struct {
	MaxConcurrency *int `yaml:"max_concurrency"`
	QueueCapacity  *int `yaml:"queue_capacity"`
}

// quotaDefsDoc is the shape of the file named by quota_defs_file: the provider
// catalog and the quota table, and nothing else.
type quotaDefsDoc struct {
	Providers []Provider          `yaml:"providers"`
	Quotas    map[string]QuotaDef `yaml:"quotas"`
}

// resolveQuotaDefsFile merges the shared definitions file into the config.
//
// The file holds what every instance must agree on — which accounts exist and
// what each upstream boundary allows — so all three deployments reference one
// copy in git. Everything deployment-specific (which models are routed, which
// credentials exist, local concurrency) stays in the instance config.
//
// Paths are relative to the main config file and absolute paths are rejected,
// matching speech_voice_profiles_files. A key defined both here and inline is an
// error: letting one shadow the other would make the effective limit depend on
// load order.
func (c *Config) resolveQuotaDefsFile(configPath string) error {
	rel := strings.TrimSpace(c.QuotaDefsFile)
	if rel == "" {
		return nil
	}
	if filepath.IsAbs(rel) {
		return fmt.Errorf("quota_defs_file: %q must be relative to the config file, not absolute", c.QuotaDefsFile)
	}
	full := filepath.Clean(filepath.Join(filepath.Dir(configPath), rel))
	b, err := os.ReadFile(full)
	if err != nil {
		return fmt.Errorf("quota_defs_file %q: %w", rel, err)
	}
	var doc quotaDefsDoc
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("quota_defs_file %q: yaml: %w", rel, err)
	}
	if len(doc.Providers) == 0 && len(doc.Quotas) == 0 {
		return fmt.Errorf("quota_defs_file %q: no providers or quotas found (expected top-level providers: and quotas: keys)", rel)
	}

	inline := make(map[string]struct{}, len(c.Providers))
	for _, p := range c.Providers {
		inline[strings.TrimSpace(p.ID)] = struct{}{}
	}
	for _, p := range doc.Providers {
		id := strings.TrimSpace(p.ID)
		if _, dup := inline[id]; dup {
			return fmt.Errorf("quota_defs_file %q: provider %q is already defined in the main config; provider ids must be unique", rel, id)
		}
		inline[id] = struct{}{}
		c.Providers = append(c.Providers, p)
	}

	if c.Quotas == nil && len(doc.Quotas) > 0 {
		c.Quotas = make(map[string]QuotaDef, len(doc.Quotas))
	}
	for _, key := range sortedQuotaKeys(doc.Quotas) {
		if _, dup := c.Quotas[key]; dup {
			return fmt.Errorf("quota_defs_file %q: quota %q is already defined in the main config; quota keys must be unique", rel, key)
		}
		c.Quotas[key] = doc.Quotas[key]
	}
	return nil
}

// validateQuotaDefs checks the quota table on its own, before any routing row is
// matched against it.
func (c *Config) validateQuotaDefs(providers map[string]struct{}) error {
	for _, key := range sortedQuotaKeys(c.Quotas) {
		def := c.Quotas[key]
		if err := validateQuotaKeyName(key); err != nil {
			return fmt.Errorf("quotas: %w", err)
		}
		if def.MaxRPM < 0 {
			return fmt.Errorf("quota %q: max_rpm must not be negative", key)
		}
		if def.MaxTPM < 0 {
			return fmt.Errorf("quota %q: max_tpm must not be negative", key)
		}
		if def.MaxConcurrency != nil && *def.MaxConcurrency < 0 {
			return fmt.Errorf("quota %q: max_concurrency must not be negative", key)
		}
		if def.QueueCapacity != nil && *def.QueueCapacity < 0 {
			return fmt.Errorf("quota %q: queue_capacity must not be negative", key)
		}
		for _, id := range def.Providers {
			if _, ok := providers[strings.TrimSpace(id)]; !ok {
				return fmt.Errorf("quota %q: providers lists unknown provider %q", key, id)
			}
		}
	}
	return c.validateQuotaBoundaries()
}

// validateQuotaBoundaries rejects two keys that describe the same upstream
// boundary. Splitting one allowance across two keys hands out the full limit
// twice; merging two allowances into one key halves the capacity. Neither shows
// up as an error at runtime, so the shape of the boundary is checked here.
func (c *Config) validateQuotaBoundaries() error {
	type ident struct {
		providers string
		upstream  string
	}
	seen := map[ident]string{}
	for _, key := range sortedQuotaKeys(c.Quotas) {
		def := c.Quotas[key]
		if len(def.Providers) == 0 || strings.TrimSpace(def.UpstreamModel) == "" {
			// Without both halves there is nothing to compare; a vendor that
			// allocates per deployment should set upstream_model so this check
			// has teeth.
			continue
		}
		ids := make([]string, 0, len(def.Providers))
		for _, id := range def.Providers {
			ids = append(ids, strings.TrimSpace(id))
		}
		sort.Strings(ids)
		id := ident{providers: strings.Join(ids, ","), upstream: strings.TrimSpace(def.UpstreamModel)}
		if other, dup := seen[id]; dup {
			return fmt.Errorf("quotas %q and %q describe the same boundary (providers %s, upstream_model %q); one boundary must have exactly one key",
				other, key, id.providers, id.upstream)
		}
		seen[id] = key
	}
	return nil
}

func sortedQuotaKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
