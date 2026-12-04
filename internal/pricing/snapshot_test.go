package pricing

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSnapshot_validate(t *testing.T) {
	ok := Snapshot{
		Kind:    SnapshotKind,
		Version: SnapshotVersion,
		Collections: []SnapshotCollection{
			{ID: "c1", DisplayName: "C1", Rates: []SnapshotRate{{UpstreamModel: "m1"}}},
		},
		Bindings: []SnapshotBinding{{ProviderID: "p1", CollectionID: "c1"}},
	}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}

	badKind := ok
	badKind.Kind = "other"
	if err := badKind.validate(); err == nil {
		t.Fatal("expected kind error")
	}

	empty := Snapshot{Kind: SnapshotKind, Version: 1}
	if err := empty.validate(); err == nil {
		t.Fatal("expected collections required")
	}
}

func TestSnapshotRate_aliasUnmarshal(t *testing.T) {
	raw := []byte(`{
		"upstream_model": "gpt-x",
		"input_uncached": 1.5,
		"input_cached": 0.15,
		"output_uncached": 6,
		"output_cached": null
	}`)
	var r SnapshotRate
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.UpstreamModel != "gpt-x" {
		t.Fatalf("model: %q", r.UpstreamModel)
	}
	if r.InputUncached == nil || *r.InputUncached != 1.5 {
		t.Fatalf("input_uncached: %#v", r.InputUncached)
	}
	if r.InputCached == nil || *r.InputCached != 0.15 {
		t.Fatalf("input_cached: %#v", r.InputCached)
	}
	if r.OutputUncached == nil || *r.OutputUncached != 6 {
		t.Fatalf("output_uncached: %#v", r.OutputUncached)
	}
	if r.OutputCached != nil {
		t.Fatalf("output_cached want nil, got %#v", r.OutputCached)
	}

	api := []byte(`{"upstream_model":"m","input_uncached_per_mtok":2}`)
	var r2 SnapshotRate
	if err := json.Unmarshal(api, &r2); err != nil {
		t.Fatal(err)
	}
	if r2.InputUncached == nil || *r2.InputUncached != 2 {
		t.Fatalf("api alias: %#v", r2.InputUncached)
	}

	img := []byte(`{"upstream_model":"gpt-image-2","image_input_uncached":8,"image_input_cached":2,"image_output":30}`)
	var r3 SnapshotRate
	if err := json.Unmarshal(img, &r3); err != nil {
		t.Fatal(err)
	}
	if r3.ImageInputUncached == nil || *r3.ImageInputUncached != 8 || r3.ImageOutput == nil || *r3.ImageOutput != 30 {
		t.Fatalf("image aliases: %+v", r3)
	}
}

func TestSnapshot_roundTripJSON(t *testing.T) {
	inU, outU := 1.0, 5.0
	snap := Snapshot{
		Kind:     SnapshotKind,
		Version:  SnapshotVersion,
		Currency: "USD",
		Unit:     snapshotUnit,
		Collections: []SnapshotCollection{{
			ID:          "anthropic",
			DisplayName: "Anthropic",
			Rates: []SnapshotRate{{
				UpstreamModel:  "claude-sonnet-5",
				InputUncached:  &inU,
				OutputUncached: &outU,
				Currency:       "USD",
			}},
		}},
		Bindings: []SnapshotBinding{{ProviderID: "anthropic", CollectionID: "anthropic"}},
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"kind":"hysp-llm-router-pricing"`) {
		t.Fatalf("missing kind: %s", b)
	}
	var out Snapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if err := out.validate(); err != nil {
		t.Fatal(err)
	}
	if len(out.Collections) != 1 || out.Collections[0].Rates[0].UpstreamModel != "claude-sonnet-5" {
		t.Fatalf("roundtrip: %+v", out)
	}
}
