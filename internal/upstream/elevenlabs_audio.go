package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func elevenlabsTTSVoiceURL(p config.ResolvedProvider, voiceID string, stream bool) string {
	path := "/v1/text-to-speech/" + url.PathEscape(voiceID)
	if stream {
		path += "/stream"
	}
	return MergeProviderQuery(elevenHTTPRoot(p)+path, p)
}

// openAIFormatToElevenOutput maps OpenAI response_format to an ElevenLabs
// output_format query value.
func openAIFormatToElevenOutput(responseFormat string) (outputFormat, mime string) {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "", "mp3", "aac":
		return "mp3_44100_128", "audio/mpeg"
	case "opus":
		return "opus_48000_64", "audio/ogg"
	case "pcm":
		return "pcm_44100", "application/octet-stream"
	case "wav":
		// ElevenLabs has no wav container; fall back to pcm.
		return "pcm_44100", "audio/wav"
	default:
		return "mp3_44100_128", "audio/mpeg"
	}
}

// ForwardElevenLabsSpeech adapts OpenAI POST /v1/audio/speech to ElevenLabs TTS
// (POST /v1/text-to-speech/{voice_id}). The OpenAI voice field maps to the path
// voice_id; model maps to model_id; response_format maps to output_format.
func ForwardElevenLabsSpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte) (*http.Response, string, error) {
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
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing voice (OpenAI field \"voice\" maps to ElevenLabs voice_id)"}}`)), "", nil
	}
	modelID := strings.TrimSpace(reqFields.Model)
	outputFormat, mime := openAIFormatToElevenOutput(reqFields.ResponseFormat)

	payload := map[string]any{"text": text}
	if modelID != "" {
		payload["model_id"] = modelID
	}
	if reqFields.Speed != nil && *reqFields.Speed > 0 {
		payload["voice_settings"] = map[string]any{"speed": *reqFields.Speed}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}

	rawURL := elevenlabsTTSVoiceURL(p, voice, reqFields.Stream)
	if q := strings.TrimSpace(outputFormat); q != "" {
		if strings.Contains(rawURL, "?") {
			rawURL += "&output_format=" + url.QueryEscape(q)
		} else {
			rawURL += "?output_format=" + url.QueryEscape(q)
		}
	}
	urlForLog := URLForLog(rawURL)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(b))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", mime)
	applyProviderHTTPAuth(httpReq, p)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, urlForLog, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, urlForLog, rerr
		}
		return reuseUpstreamError(resp, respBody), urlForLog, nil
	}
	// ElevenLabs returns raw audio bytes (streamed or whole); pass through with
	// the negotiated content type.
	if reqFields.Stream {
		out := &http.Response{
			StatusCode: http.StatusOK,
			Status:     http.StatusText(http.StatusOK),
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     http.Header{"Content-Type": []string{mime}},
			Body:       resp.Body,
		}
		return out, urlForLog, nil
	}
	audio, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, urlForLog, err
	}
	return httpBytesResponse(http.StatusOK, mime, audio), urlForLog, nil
}
