package pricing

import (
	"testing"
)

func TestLoadEmbeddedDefaults(t *testing.T) {
	d, err := LoadEmbeddedDefaults()
	if err != nil {
		t.Fatal(err)
	}
	if d.Currency != "USD" {
		t.Fatalf("currency: got %q", d.Currency)
	}
	if len(d.Collections) < 2 {
		t.Fatalf("expected collections, got %d", len(d.Collections))
	}
	var foundSonnet bool
	for _, c := range d.Collections {
		for _, r := range c.Rates {
			if r.UpstreamModel == "claude-sonnet-5" {
				foundSonnet = true
				if r.InputUncached == nil || *r.InputUncached != 2.0 {
					t.Fatalf("sonnet input_uncached: %#v", r.InputUncached)
				}
				if r.OutputUncached == nil || *r.OutputUncached != 10.0 {
					t.Fatalf("sonnet output_uncached: %#v", r.OutputUncached)
				}
			}
		}
	}
	if !foundSonnet {
		t.Fatal("missing claude-sonnet-5 seed rate")
	}
	wantImages := map[string]bool{
		"gpt-image-2":            false,
		"gpt-image-2.5-sunburst": false,
		"gpt-image-2.5-flare":    false,
	}
	for _, c := range d.Collections {
		if c.ID != "azure-openai-global" {
			continue
		}
		for _, r := range c.Rates {
			if _, ok := wantImages[r.UpstreamModel]; !ok {
				continue
			}
			wantImages[r.UpstreamModel] = true
			if r.InputUncached == nil || *r.InputUncached != 5 {
				t.Fatalf("%s text input: %#v", r.UpstreamModel, r.InputUncached)
			}
			if r.ImageInputUncached == nil || *r.ImageInputUncached != 8 {
				t.Fatalf("%s image input: %#v", r.UpstreamModel, r.ImageInputUncached)
			}
			if r.ImageOutput == nil || *r.ImageOutput != 30 {
				t.Fatalf("%s image output: %#v", r.UpstreamModel, r.ImageOutput)
			}
			if r.OutputUncached != nil {
				t.Fatalf("%s text output should be unset, got %#v", r.UpstreamModel, r.OutputUncached)
			}
		}
	}
	for model, ok := range wantImages {
		if !ok {
			t.Fatalf("missing seed rate %s", model)
		}
	}
	var example bool
	for _, b := range d.Bindings {
		if b.ProviderID == "azure-openai-example-eastus2" && b.CollectionID == "azure-openai-global" {
			example = true
		}
	}
	if !example {
		t.Fatal("missing azure-openai-example-eastus2 binding")
	}
}

func TestParseDefaults_rejectsUnknownBinding(t *testing.T) {
	_, err := ParseDefaults([]byte(`
currency: USD
collections:
  - id: only
    display_name: Only
    rates: []
bindings:
  - provider_id: p1
    collection_id: missing
`))
	if err == nil {
		t.Fatal("expected error")
	}
}
