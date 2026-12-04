package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// openAIFormatToFishFormat maps OpenAI response_format to Fish's `format` field.
func openAIFormatToFishFormat(responseFormat string) (format, mime string) {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "", "mp3", "aac":
		return "mp3", "audio/mpeg"
	case "opus":
		return "opus", "audio/ogg"
	case "wav":
		return "wav", "audio/wav"
	case "pcm":
		return "pcm", "application/octet-stream"
	default:
		return "mp3", "audio/mpeg"
	}
}

// ForwardFishSpeech adapts OpenAI POST /v1/audio/speech to Fish POST /v1/tts.
// The OpenAI voice field maps to Fish reference_id; the model selects the Fish
// synthesis model via the required `model:` HTTP header (not the body).
func ForwardFishSpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte) (*http.Response, string, error) {
	var reqFields openAISpeechLike
	if err := json.Unmarshal(body, &reqFields); err != nil {
		bad, _ := json.Marshal(map[string]any{"error": map[string]string{"message": "invalid JSON: " + err.Error()}})
		return httpBytesResponse(http.StatusBadRequest, "application/json", bad), "", nil
	}
	text := strings.TrimSpace(reqFields.Input)
	if text == "" {
		text = strings.TrimSpace(reqFields.Text)
	}
	if text == "" {
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing input text (OpenAI field \"input\")"}}`)), "", nil
	}
	voice := strings.TrimSpace(reqFields.Voice)
	if voice == "" {
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing voice (OpenAI field \"voice\" maps to Fish reference_id)"}}`)), "", nil
	}
	format, mime := openAIFormatToFishFormat(reqFields.ResponseFormat)

	payload := map[string]any{
		"text":         text,
		"reference_id": voice,
		"format":       format,
	}
	if reqFields.Speed != nil && *reqFields.Speed > 0 {
		payload["prosody"] = map[string]any{"speed": *reqFields.Speed}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}

	rawURL := MergeProviderQuery(fishHTTPRoot(p)+"/v1/tts", p)
	urlForLog := URLForLog(rawURL)
	// Fish selects the synthesis model via the `model:` header. Use the router's
	// resolved (upstream) model id; fall back to the recommended production model.
	modelHeader := strings.TrimSpace(reqFields.Model)
	if modelHeader == "" {
		modelHeader = "s2.1-pro"
	}
	respBody, status, err := doFishRequest(ctx, client, p, http.MethodPost, rawURL, "application/json", modelHeader, b)
	if err != nil {
		return nil, urlForLog, err
	}
	if status < 200 || status >= 300 {
		return httpBytesResponse(status, "application/json", respBody), urlForLog, nil
	}
	// Fish returns raw audio bytes.
	return httpBytesResponse(http.StatusOK, mime, respBody), urlForLog, nil
}
