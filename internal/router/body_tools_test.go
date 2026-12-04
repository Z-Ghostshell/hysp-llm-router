package router

import (
	"encoding/json"
	"testing"
)

func TestNormalizeChatTools_ApplyPatchGrammar(t *testing.T) {
	t.Parallel()
	in := `{
		"model":"gpt-5",
		"messages":[{"role":"user","content":"hi"}],
		"tools":[{
			"type":"custom",
			"name":"ApplyPatch",
			"description":"Use this tool to edit files.",
			"format":{"type":"grammar","syntax":"lark","definition":"start: begin_patch"}
		}]
	}`
	out := NormalizeChatTools([]byte(in))
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	tools, ok := m["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("tools: %#v", m["tools"])
	}
	tool := tools[0].(map[string]any)
	if tool["type"] != "custom" {
		t.Fatalf("type: %#v", tool["type"])
	}
	if _, hasName := tool["name"]; hasName {
		t.Fatal("top-level name should be removed")
	}
	custom, ok := tool["custom"].(map[string]any)
	if !ok {
		t.Fatalf("custom: %#v", tool["custom"])
	}
	if custom["name"] != "ApplyPatch" {
		t.Fatalf("custom.name: %#v", custom["name"])
	}
	format, ok := custom["format"].(map[string]any)
	if !ok {
		t.Fatalf("format: %#v", custom["format"])
	}
	if format["type"] != "grammar" {
		t.Fatalf("format.type: %#v", format["type"])
	}
	if _, hasSyntax := format["syntax"]; hasSyntax {
		t.Fatal("syntax should be nested under grammar")
	}
	grammar, ok := format["grammar"].(map[string]any)
	if !ok {
		t.Fatalf("grammar: %#v", format["grammar"])
	}
	if grammar["syntax"] != "lark" {
		t.Fatalf("grammar.syntax: %#v", grammar["syntax"])
	}
	if grammar["definition"] != "start: begin_patch" {
		t.Fatalf("grammar.definition: %#v", grammar["definition"])
	}
}

func TestNormalizeChatTools_AlreadyNestedCustomUnchanged(t *testing.T) {
	t.Parallel()
	in := `{
		"tools":[{
			"type":"custom",
			"custom":{
				"name":"ApplyPatch",
				"format":{"type":"grammar","grammar":{"syntax":"lark","definition":"x"}}
			}
		}]
	}`
	out := NormalizeChatTools([]byte(in))
	if string(out) != in {
		t.Fatalf("expected unchanged body, got %s", out)
	}
}

func TestNormalizeChatTools_TextFormatUnchanged(t *testing.T) {
	t.Parallel()
	in := `{
		"tools":[{
			"type":"custom",
			"name":"MyTool",
			"format":{"type":"text"}
		}]
	}`
	out := NormalizeChatTools([]byte(in))
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	tool := m["tools"].([]any)[0].(map[string]any)
	custom := tool["custom"].(map[string]any)
	format := custom["format"].(map[string]any)
	if format["type"] != "text" {
		t.Fatalf("format.type: %#v", format["type"])
	}
	if _, hasGrammar := format["grammar"]; hasGrammar {
		t.Fatal("text format should not gain grammar key")
	}
}

func TestNormalizeChatTools_FlatFunctionTool(t *testing.T) {
	t.Parallel()
	in := `{
		"tools":[{
			"type":"function",
			"name":"Shell",
			"description":"run shell",
			"parameters":{"type":"object","properties":{}}
		}]
	}`
	out := NormalizeChatTools([]byte(in))
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	tool := m["tools"].([]any)[0].(map[string]any)
	if _, hasName := tool["name"]; hasName {
		t.Fatal("top-level name should be removed")
	}
	fn := tool["function"].(map[string]any)
	if fn["name"] != "Shell" {
		t.Fatalf("function.name: %#v", fn["name"])
	}
	if fn["description"] != "run shell" {
		t.Fatalf("function.description: %#v", fn["description"])
	}
}

func TestNormalizeChatTools_NoToolsPassthrough(t *testing.T) {
	t.Parallel()
	in := `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`
	out := NormalizeChatTools([]byte(in))
	if string(out) != in {
		t.Fatalf("expected unchanged body, got %s", out)
	}
}

func TestNormalizeChatTools_InvalidJSONPassthrough(t *testing.T) {
	t.Parallel()
	in := []byte(`not json`)
	out := NormalizeChatTools(in)
	if string(out) != string(in) {
		t.Fatalf("expected unchanged body, got %s", out)
	}
}

func TestNormalizeChatTools_PreservesOtherFields(t *testing.T) {
	t.Parallel()
	in := `{
		"model":"gpt-5",
		"stream":true,
		"messages":[{"role":"user","content":"hi"}],
		"tool_choice":"auto",
		"stream_options":{"include_usage":true},
		"tools":[{"type":"custom","name":"ApplyPatch","format":{"type":"text"}}]
	}`
	out := NormalizeChatTools([]byte(in))
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["model"] != "gpt-5" {
		t.Fatalf("model: %#v", m["model"])
	}
	if m["stream"] != true {
		t.Fatalf("stream: %#v", m["stream"])
	}
	if m["tool_choice"] != "auto" {
		t.Fatalf("tool_choice: %#v", m["tool_choice"])
	}
	opts, ok := m["stream_options"].(map[string]any)
	if !ok || opts["include_usage"] != true {
		t.Fatalf("stream_options: %#v", m["stream_options"])
	}
}
