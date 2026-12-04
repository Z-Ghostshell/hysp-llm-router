package usage

import (
	"testing"
)

func TestParseBody_OpenAIChatJSON(t *testing.T) {
	body := []byte(`{"id":"x","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":50},"completion_tokens_details":{"reasoning_tokens":5}}}`)
	got := ParseBody(EndpointChat, body, false)
	if !got.Extracted {
		t.Fatal("expected extracted")
	}
	if got.InputTokens == nil || *got.InputTokens != 100 {
		t.Fatalf("input=%v", got.InputTokens)
	}
	if got.OutputTokens == nil || *got.OutputTokens != 20 {
		t.Fatalf("output=%v", got.OutputTokens)
	}
	if got.CacheReadTokens == nil || *got.CacheReadTokens != 50 {
		t.Fatalf("cache_read=%v", got.CacheReadTokens)
	}
	if got.CacheWriteTokens == nil || *got.CacheWriteTokens != 0 {
		t.Fatalf("cache_write=%v", got.CacheWriteTokens)
	}
	if got.ReasoningTokens == nil || *got.ReasoningTokens != 5 {
		t.Fatalf("reasoning=%v", got.ReasoningTokens)
	}
	if got.TotalTokens == nil || *got.TotalTokens != 120 {
		t.Fatalf("total=%v", got.TotalTokens)
	}
}

func TestParseBody_AnthropicSSE(t *testing.T) {
	body := []byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"cache_read_input_tokens\":5,\"cache_creation_input_tokens\":2}}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\n\n")
	got := ParseBody(EndpointMessages, body, true)
	if !got.Extracted {
		t.Fatal("expected extracted")
	}
	if got.InputTokens == nil || *got.InputTokens != 17 {
		t.Fatalf("input=%v want 17", got.InputTokens)
	}
	if got.OutputTokens == nil || *got.OutputTokens != 7 {
		t.Fatalf("output=%v", got.OutputTokens)
	}
	if got.CacheReadTokens == nil || *got.CacheReadTokens != 5 {
		t.Fatalf("cache_read=%v", got.CacheReadTokens)
	}
	if got.ReasoningTokens != nil {
		t.Fatalf("reasoning should be nil, got %v", got.ReasoningTokens)
	}
}

func TestParseBody_MissingUsageNULL(t *testing.T) {
	got := ParseBody(EndpointChat, []byte(`{"choices":[]}`), false)
	if got.Extracted {
		t.Fatal("expected not extracted")
	}
	if got.InputTokens != nil {
		t.Fatalf("input should be nil")
	}
}

func TestRawBodyMode_ShouldStoreRaw(t *testing.T) {
	if !RawBodyOnFailure.ShouldStoreRaw(false) {
		t.Fatal("on_failure should store on parse failure")
	}
	if RawBodyOnFailure.ShouldStoreRaw(true) {
		t.Fatal("on_failure should not store on success")
	}
	if !RawBodyAlways.ShouldStoreRaw(true) {
		t.Fatal("always should store on success")
	}
	if RawBodyNever.ShouldStoreRaw(false) {
		t.Fatal("never should not store")
	}
}

func TestParseRawBodyMode(t *testing.T) {
	m, err := ParseRawBodyMode("")
	if err != nil || m != RawBodyOnFailure {
		t.Fatalf("default: %v %v", m, err)
	}
	m, err = ParseRawBodyMode("always")
	if err != nil || m != RawBodyAlways {
		t.Fatalf("always: %v %v", m, err)
	}
	if _, err := ParseRawBodyMode("bogus"); err == nil {
		t.Fatal("expected error for bogus mode")
	}
}
