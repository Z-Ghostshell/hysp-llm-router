package pricing

import (
	_ "embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed defaults.yaml
var defaultsYAML []byte

// SeedDefaults is the parsed bootstrap catalog.
type SeedDefaults struct {
	Currency    string           `yaml:"currency"`
	Unit        string           `yaml:"unit"`
	Collections []SeedCollection `yaml:"collections"`
	Bindings    []SeedBinding    `yaml:"bindings"`
}

// SeedCollection is one price catalog in the bootstrap file.
type SeedCollection struct {
	ID          string     `yaml:"id"`
	DisplayName string     `yaml:"display_name"`
	Notes       string     `yaml:"notes"`
	Rates       []SeedRate `yaml:"rates"`
}

// SeedRate is a bootstrap rate row (nullable floats).
type SeedRate struct {
	UpstreamModel      string   `yaml:"upstream_model"`
	InputUncached      *float64 `yaml:"input_uncached"`
	InputCached        *float64 `yaml:"input_cached"`
	OutputUncached     *float64 `yaml:"output_uncached"`
	OutputCached       *float64 `yaml:"output_cached"`
	ImageInputUncached *float64 `yaml:"image_input_uncached"`
	ImageInputCached   *float64 `yaml:"image_input_cached"`
	ImageOutput        *float64 `yaml:"image_output"`
}

// SeedBinding maps a provider account to a collection.
type SeedBinding struct {
	ProviderID   string `yaml:"provider_id"`
	CollectionID string `yaml:"collection_id"`
}

// LoadEmbeddedDefaults parses the embedded defaults.yaml.
func LoadEmbeddedDefaults() (*SeedDefaults, error) {
	return ParseDefaults(defaultsYAML)
}

// ParseDefaults parses bootstrap YAML bytes.
func ParseDefaults(data []byte) (*SeedDefaults, error) {
	var out SeedDefaults
	if err := yaml.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("pricing defaults yaml: %w", err)
	}
	if err := out.validate(); err != nil {
		return nil, err
	}
	return &out, nil
}

func (d *SeedDefaults) validate() error {
	if d == nil {
		return fmt.Errorf("nil defaults")
	}
	seenCol := map[string]struct{}{}
	for i, c := range d.Collections {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			return fmt.Errorf("collections[%d]: empty id", i)
		}
		if strings.TrimSpace(c.DisplayName) == "" {
			return fmt.Errorf("collection %q: empty display_name", id)
		}
		if _, ok := seenCol[id]; ok {
			return fmt.Errorf("duplicate collection id %q", id)
		}
		seenCol[id] = struct{}{}
		seenModel := map[string]struct{}{}
		for j, r := range c.Rates {
			m := strings.TrimSpace(r.UpstreamModel)
			if m == "" {
				return fmt.Errorf("collection %q rates[%d]: empty upstream_model", id, j)
			}
			if _, ok := seenModel[m]; ok {
				return fmt.Errorf("collection %q: duplicate upstream_model %q", id, m)
			}
			seenModel[m] = struct{}{}
		}
	}
	seenProv := map[string]struct{}{}
	for i, b := range d.Bindings {
		pid := strings.TrimSpace(b.ProviderID)
		cid := strings.TrimSpace(b.CollectionID)
		if pid == "" || cid == "" {
			return fmt.Errorf("bindings[%d]: empty provider_id or collection_id", i)
		}
		if _, ok := seenCol[cid]; !ok {
			return fmt.Errorf("binding provider %q: unknown collection %q", pid, cid)
		}
		if _, ok := seenProv[pid]; ok {
			return fmt.Errorf("duplicate binding provider_id %q", pid)
		}
		seenProv[pid] = struct{}{}
	}
	return nil
}
