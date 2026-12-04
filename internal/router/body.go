package router

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ChatBodyFields are the minimal fields we read from a chat completions body.
type ChatBodyFields struct {
	Model           string   `json:"model"`
	Sort            []string `json:"sort"`
	Stream          bool     `json:"stream"`
	AllowFallbacks  *bool    `json:"allow_fallbacks"`
	FallbackTimeout *string  `json:"fallback_timeout"` // duration string, e.g. "800ms"
}

// MessagesBodyFields are minimal fields from Anthropic messages body.
type MessagesBodyFields struct {
	Model           string  `json:"model"`
	Stream          bool    `json:"stream"`
	AllowFallbacks  *bool   `json:"allow_fallbacks"`
	FallbackTimeout *string `json:"fallback_timeout"`
}

// ResponsesBodyFields are minimal fields from OpenAI Responses API body.
type ResponsesBodyFields struct {
	Model           string   `json:"model"`
	Sort            []string `json:"sort"`
	Stream          bool     `json:"stream"`
	AllowFallbacks  *bool    `json:"allow_fallbacks"`
	FallbackTimeout *string  `json:"fallback_timeout"`
}

// ParseChatBody extracts routing fields.
func ParseChatBody(body []byte) (ChatBodyFields, error) {
	var f ChatBodyFields
	if err := json.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("json: %w", err)
	}
	return f, nil
}

// EmbeddingsBodyFields is the minimal model field for OpenAI /v1/embeddings.
type EmbeddingsBodyFields struct {
	Model string `json:"model"`
}

// ParseEmbeddingsBody extracts the model field.
func ParseEmbeddingsBody(body []byte) (EmbeddingsBodyFields, error) {
	var f EmbeddingsBodyFields
	if err := json.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("json: %w", err)
	}
	return f, nil
}

// ParseMessagesBody extracts model and stream.
func ParseMessagesBody(body []byte) (MessagesBodyFields, error) {
	var f MessagesBodyFields
	if err := json.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("json: %w", err)
	}
	return f, nil
}

// ParseResponsesBody extracts routing fields for POST /v1/responses.
func ParseResponsesBody(body []byte) (ResponsesBodyFields, error) {
	var f ResponsesBodyFields
	if err := json.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("json: %w", err)
	}
	return f, nil
}

// ParseImagesBody extracts routing fields for POST /images (same JSON shape as Responses for model + router hints).
func ParseImagesBody(body []byte) (ResponsesBodyFields, error) {
	return ParseResponsesBody(body)
}

// ParseAudioSpeechBody extracts routing fields for POST /v1/audio/speech.
func ParseAudioSpeechBody(body []byte) (ResponsesBodyFields, error) {
	return ParseResponsesBody(body)
}

// EnsureChatStreamUsage injects stream_options.include_usage=true for streaming chat
// when not already set. Returns the original body on error or when stream is false.
func EnsureChatStreamUsage(body []byte) []byte {
	var fields ChatBodyFields
	if err := json.Unmarshal(body, &fields); err != nil || !fields.Stream {
		return body
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	if so, ok := m["stream_options"]; ok {
		var opts map[string]json.RawMessage
		if err := json.Unmarshal(so, &opts); err == nil {
			if _, has := opts["include_usage"]; has {
				return body // explicit setting (true or false) — do not override
			}
		}
	}
	include, _ := json.Marshal(true)
	opts := map[string]json.RawMessage{"include_usage": include}
	optsRaw, err := json.Marshal(opts)
	if err != nil {
		return body
	}
	m["stream_options"] = optsRaw
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// NormalizeChatTools rewrites Responses-API-shaped tools into Chat Completions shape.
// Returns the original body on parse error or when no rewrite is needed.
func NormalizeChatTools(body []byte) []byte {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	rawTools, ok := m["tools"]
	if !ok {
		return body
	}
	var tools []map[string]json.RawMessage
	if err := json.Unmarshal(rawTools, &tools); err != nil {
		return body
	}
	changed := false
	for i, t := range tools {
		var typ string
		_ = json.Unmarshal(t["type"], &typ)
		switch typ {
		case "custom":
			if _, nested := t["custom"]; nested {
				continue
			}
			inner := map[string]json.RawMessage{}
			if v, ok := t["name"]; ok {
				inner["name"] = v
			}
			if v, ok := t["description"]; ok {
				inner["description"] = v
			}
			if v, ok := t["format"]; ok {
				inner["format"] = normalizeCustomFormat(v)
			}
			innerRaw, err := json.Marshal(inner)
			if err != nil {
				return body
			}
			tools[i] = map[string]json.RawMessage{
				"type":   t["type"],
				"custom": innerRaw,
			}
			changed = true
		case "function":
			if _, nested := t["function"]; nested {
				continue
			}
			if _, hasName := t["name"]; !hasName {
				continue
			}
			fn := map[string]json.RawMessage{"name": t["name"]}
			if v, ok := t["description"]; ok {
				fn["description"] = v
			}
			if v, ok := t["parameters"]; ok {
				fn["parameters"] = v
			}
			if v, ok := t["strict"]; ok {
				fn["strict"] = v
			}
			fnRaw, err := json.Marshal(fn)
			if err != nil {
				return body
			}
			tools[i] = map[string]json.RawMessage{
				"type":     t["type"],
				"function": fnRaw,
			}
			changed = true
		}
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(tools)
	if err != nil {
		return body
	}
	m["tools"] = out
	b, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return b
}

func normalizeCustomFormat(raw json.RawMessage) json.RawMessage {
	var f map[string]json.RawMessage
	if err := json.Unmarshal(raw, &f); err != nil {
		return raw
	}
	var typ string
	_ = json.Unmarshal(f["type"], &typ)
	if typ != "grammar" {
		return raw
	}
	if _, nested := f["grammar"]; nested {
		return raw
	}
	g := map[string]json.RawMessage{}
	if v, ok := f["syntax"]; ok {
		g["syntax"] = v
	}
	if v, ok := f["definition"]; ok {
		g["definition"] = v
	}
	gRaw, err := json.Marshal(g)
	if err != nil {
		return raw
	}
	out, err := json.Marshal(map[string]json.RawMessage{
		"type":    f["type"],
		"grammar": gRaw,
	})
	if err != nil {
		return raw
	}
	return out
}

// ReplaceModel rewrites the JSON body model field.
func ReplaceModel(body []byte, newModel string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(newModel)
	if err != nil {
		return nil, err
	}
	m["model"] = raw
	return json.Marshal(m)
}

// ParseFallbackDuration parses optional JSON duration string (e.g. "1s", "800ms").
func ParseFallbackDuration(s *string) (time.Duration, bool) {
	if s == nil {
		return 0, false
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return 0, false
	}
	d, err := time.ParseDuration(t)
	if err != nil {
		return 0, false
	}
	return d, true
}

// ExtractMaxOutputTokens reads max_tokens / max_completion_tokens / max_output_tokens.
func ExtractMaxOutputTokens(body []byte) int {
	var m struct {
		MaxTokens           *int `json:"max_tokens"`
		MaxCompletionTokens *int `json:"max_completion_tokens"`
		MaxOutputTokens     *int `json:"max_output_tokens"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return 0
	}
	if m.MaxCompletionTokens != nil && *m.MaxCompletionTokens > 0 {
		return *m.MaxCompletionTokens
	}
	if m.MaxOutputTokens != nil && *m.MaxOutputTokens > 0 {
		return *m.MaxOutputTokens
	}
	if m.MaxTokens != nil && *m.MaxTokens > 0 {
		return *m.MaxTokens
	}
	return 0
}
