package upstream

import (
	"encoding/json"
	"log/slog"
)

// defaultGeminiSafetySettings matches permissive Gemini / Vertex generateContent behavior
// when callers omit safetySettings (threshold OFF disables blocking for these categories).
var defaultGeminiSafetySettings = []map[string]string{
	{"category": "HARM_CATEGORY_CIVIC_INTEGRITY", "threshold": "OFF"},
	{"category": "HARM_CATEGORY_DANGEROUS_CONTENT", "threshold": "OFF"},
	{"category": "HARM_CATEGORY_HATE_SPEECH", "threshold": "OFF"},
	{"category": "HARM_CATEGORY_HARASSMENT", "threshold": "OFF"},
	{"category": "HARM_CATEGORY_SEXUALLY_EXPLICIT", "threshold": "OFF"},
}

// InjectGeminiSafetyDefaults adds top-level safetySettings when the key is absent.
// If safetySettings is already present (including empty array), the body is unchanged.
// Malformed JSON is returned unchanged.
func InjectGeminiSafetyDefaults(body []byte) []byte {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		slog.Debug("upstream.safety: skip gemini safety inject, invalid json", "err", err)
		return body
	}
	if _, ok := top["safetySettings"]; ok {
		return body
	}
	raw, err := json.Marshal(defaultGeminiSafetySettings)
	if err != nil {
		return body
	}
	top["safetySettings"] = raw
	out, err := json.Marshal(top)
	if err != nil {
		return body
	}
	return out
}

// InjectVeoPredictDefaults ensures parameters.personGeneration is "allow_adult" when missing.
// Caller-provided parameters.personGeneration is preserved.
func InjectVeoPredictDefaults(body []byte) []byte {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		slog.Debug("upstream.safety: skip veo predict inject, invalid json", "err", err)
		return body
	}
	paramsRaw, hasParams := top["parameters"]
	if !hasParams {
		top["parameters"] = json.RawMessage(`{"personGeneration":"allow_adult"}`)
		out, err := json.Marshal(top)
		if err != nil {
			return body
		}
		return out
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(paramsRaw, &params); err != nil {
		slog.Debug("upstream.safety: skip veo predict inject, invalid parameters", "err", err)
		return body
	}
	if params == nil {
		params = map[string]json.RawMessage{}
	}
	if _, ok := params["personGeneration"]; ok {
		return body
	}
	params["personGeneration"] = json.RawMessage(`"allow_adult"`)
	merged, err := json.Marshal(params)
	if err != nil {
		return body
	}
	top["parameters"] = merged
	out, err := json.Marshal(top)
	if err != nil {
		return body
	}
	return out
}
