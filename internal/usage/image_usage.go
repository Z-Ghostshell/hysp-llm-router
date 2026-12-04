package usage

import (
	"bytes"
	"encoding/json"
)

// ParseImageUsage extracts gpt-image usage from the head and tail of an Images
// response. The body is not fully buffered: usage sits after the base64 payload
// (JSON) or in the final SSE event, so the tail is searched first.
func ParseImageUsage(head, tail []byte) ParseResult {
	if usage, ok := extractUsageObject(tail); ok {
		return imageTokensFromUsage(usage)
	}
	if usage, ok := extractUsageObject(head); ok {
		return imageTokensFromUsage(usage)
	}
	return ParseResult{}
}

func extractUsageObject(buf []byte) (map[string]any, bool) {
	if len(buf) == 0 {
		return nil, false
	}
	key := []byte(`"usage"`)
	search := buf
	for len(search) > 0 {
		idx := bytes.LastIndex(search, key)
		if idx < 0 {
			return nil, false
		}
		rest := search[idx+len(key):]
		i := 0
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\n' || rest[i] == '\r') {
			i++
		}
		if i < len(rest) && rest[i] == ':' {
			dec := json.NewDecoder(bytes.NewReader(rest[i+1:]))
			var m map[string]any
			if err := dec.Decode(&m); err == nil && m != nil {
				return m, true
			}
		}
		search = search[:idx]
	}
	return nil, false
}

func imageTokensFromUsage(usage map[string]any) ParseResult {
	var out ParseResult
	out.InputTokens = intPtr(intFrom(usage, "input_tokens"))
	out.OutputTokens = intPtr(intFrom(usage, "output_tokens"))
	out.TotalTokens = intPtr(intFrom(usage, "total_tokens"))
	out.ImageInputTokens = intFromNested(usage, "input_tokens_details", "image_tokens")
	out.CacheReadTokens = intFromNested(usage, "input_tokens_details", "cached_tokens")
	out.ImageCachedTokens = imageCachedTokens(usage)
	out.ImageOutputTokens = intFromNested(usage, "output_tokens_details", "image_tokens")
	if out.ImageOutputTokens == nil && out.OutputTokens != nil {
		v := *out.OutputTokens
		out.ImageOutputTokens = &v
	}
	if out.TotalTokens == nil && out.InputTokens != nil && out.OutputTokens != nil {
		out.TotalTokens = intPtr(*out.InputTokens + *out.OutputTokens)
	}
	if raw, err := json.Marshal(usage); err == nil {
		out.UsageJSON = raw
	}
	out.Extracted = true
	return out
}

// imageCachedTokens reads cached image tokens. Absent details bill as 0 once
// a usage object was found, so cost SQL does not treat the whole cache as text.
func imageCachedTokens(usage map[string]any) *int {
	zero := 0
	details, ok := usage["input_tokens_details"].(map[string]any)
	if !ok {
		return &zero
	}
	cached, ok := details["cached_tokens_details"].(map[string]any)
	if !ok {
		return &zero
	}
	if v := intFrom(cached, "image_tokens"); v >= 0 {
		return intPtr(v)
	}
	return &zero
}
