package usage

import (
	"encoding/json"
	"strings"
	"time"
)

// ParserVersion is bumped when canonical extraction rules change.
const ParserVersion = 2

// Endpoint identifies the inbound API surface.
type Endpoint string

const (
	EndpointChat      Endpoint = "chat"
	EndpointResponses Endpoint = "responses"
	EndpointMessages  Endpoint = "messages"
)

// UsageRecord is one completed upstream request for persistence.
type UsageRecord struct {
	RequestID     string
	CreatedAt     time.Time
	Endpoint      Endpoint
	Modality      Modality
	ProviderID    string
	ProviderKind  string
	LogicalModel  string
	UpstreamModel string
	AccountID     string
	APIKeyID      int64
	Stream        bool
	StatusCode    int
	Success       bool

	QueueWaitMs       int64
	UpstreamHeadersMs int64
	TTFBMs            int64
	DecodeMs          int64
	TotalMs           int64

	InputTokens      *int
	OutputTokens     *int
	CacheReadTokens  *int
	CacheWriteTokens *int
	ReasoningTokens  *int
	TotalTokens      *int
	// Image* tokens are the image portion of the totals above (gpt-image usage).
	ImageInputTokens  *int
	ImageCachedTokens *int
	ImageOutputTokens *int

	UnitKind        UnitKind
	Units           *int64
	UnitSecondary   *int64
	UsageJSON       json.RawMessage
	RawResponseBody []byte
	ParserVersion   int
}

// ParseResult holds extracted usage and canonical token columns.
type ParseResult struct {
	UsageJSON         json.RawMessage
	InputTokens       *int
	OutputTokens      *int
	CacheReadTokens   *int
	CacheWriteTokens  *int
	ReasoningTokens   *int
	TotalTokens       *int
	ImageInputTokens  *int
	ImageCachedTokens *int
	ImageOutputTokens *int
	Extracted         bool
}

// ParseBody extracts usage from a complete response body (JSON or SSE text).
func ParseBody(endpoint Endpoint, body []byte, stream bool) ParseResult {
	if len(body) == 0 {
		return ParseResult{}
	}
	var usage map[string]any
	if stream {
		usage = extractUsageFromSSE(body)
	} else {
		usage = extractUsageFromJSON(body)
	}
	if usage == nil {
		return ParseResult{}
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return ParseResult{}
	}
	tokens := canonicalTokens(endpoint, usage)
	tokens.UsageJSON = raw
	tokens.Extracted = true
	return tokens
}

func extractUsageFromJSON(body []byte) map[string]any {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return nil
	}
	if u, ok := root["usage"]; ok {
		return rawToMap(u)
	}
	return nil
}

func extractUsageFromSSE(body []byte) map[string]any {
	merged := make(map[string]any)
	var found bool
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var evt map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &evt); err != nil {
			continue
		}
		// OpenAI chat / responses: top-level usage
		if u, ok := evt["usage"]; ok {
			mergeUsageMaps(merged, rawToMap(u))
			found = true
		}
		// OpenAI responses: response.completed -> response.usage
		if resp, ok := evt["response"]; ok {
			if rm := rawToMap(resp); rm != nil {
				if u, ok := rm["usage"].(map[string]any); ok {
					mergeUsageMaps(merged, u)
					found = true
				}
			}
		}
		// Anthropic: message_start -> message.usage (input/cache)
		if typ, ok := evt["type"]; ok && string(typ) == `"message_start"` {
			if msg, ok := evt["message"]; ok {
				if mm := rawToMap(msg); mm != nil {
					if u, ok := mm["usage"].(map[string]any); ok {
						mergeUsageMaps(merged, u)
						found = true
					}
				}
			}
		}
		// Anthropic: message_delta -> usage (output)
		if typ, ok := evt["type"]; ok && string(typ) == `"message_delta"` {
			if u, ok := evt["usage"]; ok {
				mergeUsageMaps(merged, rawToMap(u))
				found = true
			}
		}
	}
	if !found {
		return nil
	}
	return merged
}

func rawToMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

func mergeUsageMaps(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	for k, v := range src {
		if v == nil {
			continue
		}
		// Later SSE events overwrite scalar fields; nested maps shallow-merge.
		if existing, ok := dst[k].(map[string]any); ok {
			if incoming, ok := v.(map[string]any); ok {
				mergeUsageMaps(existing, incoming)
				continue
			}
		}
		dst[k] = v
	}
}

func canonicalTokens(endpoint Endpoint, usage map[string]any) ParseResult {
	var out ParseResult
	switch endpoint {
	case EndpointChat:
		out.InputTokens = intPtr(intFrom(usage, "prompt_tokens"))
		out.OutputTokens = intPtr(intFrom(usage, "completion_tokens"))
		out.CacheReadTokens = intFromNested(usage, "prompt_tokens_details", "cached_tokens")
		out.ReasoningTokens = intFromNested(usage, "completion_tokens_details", "reasoning_tokens")
		out.CacheWriteTokens = intPtr(0) // OpenAI chat has no cache write concept
	case EndpointResponses:
		out.InputTokens = intPtr(intFrom(usage, "input_tokens"))
		out.OutputTokens = intPtr(intFrom(usage, "output_tokens"))
		out.CacheReadTokens = intFromNested(usage, "input_tokens_details", "cached_tokens")
		out.ReasoningTokens = intFromNested(usage, "output_tokens_details", "reasoning_tokens")
		out.CacheWriteTokens = intPtr(0)
	case EndpointMessages:
		in := intFrom(usage, "input_tokens")
		cacheRead := intFrom(usage, "cache_read_input_tokens")
		cacheWrite := intFrom(usage, "cache_creation_input_tokens")
		if in >= 0 || cacheRead >= 0 || cacheWrite >= 0 {
			sum := 0
			if in >= 0 {
				sum += in
			}
			if cacheRead >= 0 {
				sum += cacheRead
			}
			if cacheWrite >= 0 {
				sum += cacheWrite
			}
			out.InputTokens = intPtr(sum)
		}
		out.OutputTokens = intPtr(intFrom(usage, "output_tokens"))
		out.CacheReadTokens = intPtr(intFrom(usage, "cache_read_input_tokens"))
		out.CacheWriteTokens = intPtr(intFrom(usage, "cache_creation_input_tokens"))
		// reasoning_tokens: NULL for Anthropic (not reported)
	default:
		return out
	}
	if out.InputTokens != nil && out.OutputTokens != nil {
		out.TotalTokens = intPtr(*out.InputTokens + *out.OutputTokens)
	}
	return out
}

func intFrom(m map[string]any, key string) int {
	if m == nil {
		return -1
	}
	v, ok := m[key]
	if !ok || v == nil {
		return -1
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return -1
		}
		return int(i)
	default:
		return -1
	}
}

func intFromNested(m map[string]any, outer, inner string) *int {
	if m == nil {
		return nil
	}
	om, ok := m[outer].(map[string]any)
	if !ok {
		return nil
	}
	v := intFrom(om, inner)
	if v < 0 {
		return nil
	}
	return intPtr(v)
}

func intPtr(v int) *int {
	if v < 0 {
		return nil
	}
	p := v
	return &p
}
