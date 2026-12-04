package upstream

import (
	"encoding/json"
	"testing"
)

func TestInjectGeminiSafetyDefaults_EmptyObject(t *testing.T) {
	out := InjectGeminiSafetyDefaults([]byte(`{}`))
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	raw, ok := m["safetySettings"]
	if !ok {
		t.Fatal("expected safetySettings")
	}
	var settings []map[string]string
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings) != 5 {
		t.Fatalf("want 5 categories, got %d", len(settings))
	}
	for _, s := range settings {
		if s["threshold"] != "OFF" {
			t.Errorf("want OFF, got %q", s["threshold"])
		}
	}
}

func TestInjectGeminiSafetyDefaults_ExistingSafetySettings(t *testing.T) {
	orig := []byte(`{"safetySettings":[],"contents":[]}`)
	out := InjectGeminiSafetyDefaults(orig)
	if string(out) != string(orig) {
		t.Fatalf("expected unchanged, got %s", out)
	}

	orig2 := []byte(`{"safetySettings":[{"category":"HARM_CATEGORY_HATE_SPEECH","threshold":"BLOCK_ONLY_HIGH"}]}`)
	out2 := InjectGeminiSafetyDefaults(orig2)
	if string(out2) != string(orig2) {
		t.Fatalf("expected unchanged, got %s", out2)
	}
}

func TestInjectGeminiSafetyDefaults_PreservesOtherKeys(t *testing.T) {
	orig := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"temperature":0.7}}`)
	out := InjectGeminiSafetyDefaults(orig)

	var origTop map[string]json.RawMessage
	var outTop map[string]json.RawMessage
	_ = json.Unmarshal(orig, &origTop)
	if err := json.Unmarshal(out, &outTop); err != nil {
		t.Fatal(err)
	}
	if string(origTop["contents"]) != string(outTop["contents"]) {
		t.Error("contents subtree changed")
	}
	if string(origTop["generationConfig"]) != string(outTop["generationConfig"]) {
		t.Error("generationConfig subtree changed")
	}
	if _, ok := outTop["safetySettings"]; !ok {
		t.Fatal("expected safetySettings injected")
	}
}

func TestInjectGeminiSafetyDefaults_MalformedJSON(t *testing.T) {
	bad := []byte(`{not json`)
	out := InjectGeminiSafetyDefaults(bad)
	if string(out) != string(bad) {
		t.Fatal("expected verbatim passthrough")
	}
}

func TestInjectVeoPredictDefaults_NoParameters(t *testing.T) {
	out := InjectVeoPredictDefaults([]byte(`{}`))
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	raw, ok := m["parameters"]
	if !ok {
		t.Fatal("expected parameters")
	}
	var p struct {
		PersonGeneration string `json:"personGeneration"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.PersonGeneration != "allow_adult" {
		t.Fatalf("want allow_adult, got %q", p.PersonGeneration)
	}
}

func TestInjectVeoPredictDefaults_PartialParameters(t *testing.T) {
	orig := []byte(`{"parameters":{"aspectRatio":"16:9"}}`)
	out := InjectVeoPredictDefaults(orig)

	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		t.Fatal(err)
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(top["parameters"], &params); err != nil {
		t.Fatal(err)
	}
	var ar string
	_ = json.Unmarshal(params["aspectRatio"], &ar)
	if ar != "16:9" {
		t.Fatalf("aspectRatio: want 16:9, got %q", ar)
	}
	var pg string
	_ = json.Unmarshal(params["personGeneration"], &pg)
	if pg != "allow_adult" {
		t.Fatalf("personGeneration: want allow_adult, got %q", pg)
	}
}

func TestInjectVeoPredictDefaults_PreservesExplicitPersonGeneration(t *testing.T) {
	orig := []byte(`{"parameters":{"personGeneration":"allow_all"}}`)
	out := InjectVeoPredictDefaults(orig)
	if string(out) != string(orig) {
		t.Fatalf("expected unchanged, got %s", out)
	}
}

func TestInjectVeoPredictDefaults_MalformedJSON(t *testing.T) {
	bad := []byte(`{`)
	out := InjectVeoPredictDefaults(bad)
	if string(out) != string(bad) {
		t.Fatal("expected verbatim passthrough")
	}
}
