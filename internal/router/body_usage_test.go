package router

import (
	"encoding/json"
	"testing"
)

func TestEnsureChatStreamUsage_InjectsWhenMissing(t *testing.T) {
	in := []byte(`{"model":"gpt-4","messages":[],"stream":true}`)
	out := EnsureChatStreamUsage(in)
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	so, ok := m["stream_options"]
	if !ok {
		t.Fatal("missing stream_options")
	}
	var opts map[string]bool
	if err := json.Unmarshal(so, &opts); err != nil {
		t.Fatal(err)
	}
	if !opts["include_usage"] {
		t.Fatal("expected include_usage true")
	}
}

func TestEnsureChatStreamUsage_DoesNotOverrideFalse(t *testing.T) {
	in := []byte(`{"model":"gpt-4","stream":true,"stream_options":{"include_usage":false}}`)
	out := EnsureChatStreamUsage(in)
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	so := m["stream_options"].(map[string]any)
	if so["include_usage"] != false {
		t.Fatal("should not override explicit false")
	}
}

func TestEnsureChatStreamUsage_NonStreamUnchanged(t *testing.T) {
	in := []byte(`{"model":"gpt-4","stream":false}`)
	out := EnsureChatStreamUsage(in)
	if string(out) != string(in) {
		t.Fatalf("changed non-stream body: %s", out)
	}
}
