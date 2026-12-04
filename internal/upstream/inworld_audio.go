package upstream

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func inworldHTTPRoot(p config.ResolvedProvider) string {
	return strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
}

func inworldTTSVoiceURL(p config.ResolvedProvider) string {
	return MergeProviderQuery(inworldHTTPRoot(p)+"/tts/v1/voice", p)
}

func inworldTTSVoiceStreamURL(p config.ResolvedProvider) string {
	return MergeProviderQuery(inworldHTTPRoot(p)+"/tts/v1/voice:stream", p)
}

func inworldSTTTranscribeURL(p config.ResolvedProvider) string {
	return MergeProviderQuery(inworldHTTPRoot(p)+"/stt/v1/transcribe", p)
}

func applyProviderHTTPAuth(req *http.Request, p config.ResolvedProvider) {
	switch strings.ToLower(strings.TrimSpace(p.AuthHeader)) {
	case "api-key":
		req.Header.Set("api-key", p.APIKey)
	case "xi-api-key":
		req.Header.Set("xi-api-key", p.APIKey)
	case "basic":
		req.Header.Set("Authorization", "Basic "+strings.TrimSpace(p.APIKey))
	default:
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
}

func httpBytesResponse(status int, contentType string, body []byte) *http.Response {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     h,
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

type openAISpeechLike struct {
	Model          string   `json:"model"`
	Input          string   `json:"input"`
	Text           string   `json:"text"`
	Voice          string   `json:"voice"`
	ResponseFormat string   `json:"response_format"`
	Speed          *float64 `json:"speed"`
	Stream         bool     `json:"stream"`
	// Instructions is the OpenAI free-form style prompt (gpt-4o-mini-tts). Adapters
	// that support prompt-driven delivery map it to their vendor equivalent.
	Instructions string `json:"instructions"`
	// Emotion and EmotionScale are documented router extensions for discrete,
	// reproducible expression, complementing free-form Instructions. Vendors that
	// do not support them ignore the fields. See docs/design.md §3.2.
	Emotion      string   `json:"emotion"`
	EmotionScale *float64 `json:"emotion_scale"`
}

type inworldTTSVoiceReq struct {
	Text        string          `json:"text"`
	VoiceID     string          `json:"voiceId"`
	ModelID     string          `json:"modelId"`
	AudioConfig inworldAudioCfg `json:"audioConfig"`
}

type inworldAudioCfg struct {
	AudioEncoding   string   `json:"audioEncoding"`
	SampleRateHertz int      `json:"sampleRateHertz,omitempty"`
	SpeakingRate    *float64 `json:"speakingRate,omitempty"`
}

func openAIFormatToInworldEncoding(responseFormat string) string {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "", "mp3":
		return "MP3"
	case "opus":
		return "OGG_OPUS"
	case "wav":
		return "WAV"
	case "pcm":
		return "PCM"
	case "flac":
		return "FLAC"
	case "aac":
		return "MP3"
	default:
		return "MP3"
	}
}

func audioMIMEForInworldEncoding(enc string) string {
	switch strings.ToUpper(strings.TrimSpace(enc)) {
	case "MP3":
		return "audio/mpeg"
	case "OGG_OPUS":
		return "audio/ogg"
	case "WAV", "LINEAR16":
		return "audio/wav"
	case "PCM":
		return "application/octet-stream"
	case "FLAC":
		return "audio/flac"
	default:
		return "application/octet-stream"
	}
}

func clampSpeakingRate(v float64) float64 {
	if v < 0.5 {
		return 0.5
	}
	if v > 1.5 {
		return 1.5
	}
	return v
}

// inworldTTSEncodingSupportsStreaming concatenates reliably for OpenAI-shaped streaming responses.
// LINEAR16 streaming may emit full WAV headers per chunk; PCM is raw — omit until normalized.
func inworldTTSEncodingSupportsStreaming(enc string) bool {
	switch strings.ToUpper(strings.TrimSpace(enc)) {
	case "MP3", "OGG_OPUS", "WAV", "FLAC":
		return true
	default:
		return false
	}
}

type inworldSpeechStreamMsg struct {
	Result *struct {
		AudioContent string `json:"audioContent"`
	} `json:"result"`
	Error json.RawMessage `json:"error"`
}

func forwardInworldSpeechStream(ctx context.Context, client *http.Client, p config.ResolvedProvider, iwBody inworldTTSVoiceReq, enc string) (*http.Response, string, error) {
	payload, err := json.Marshal(iwBody)
	if err != nil {
		return nil, "", err
	}
	rawURL := inworldTTSVoiceStreamURL(p)
	urlForLog := URLForLog(rawURL)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyProviderHTTPAuth(httpReq, p)
	upstream, err := client.Do(httpReq)
	if err != nil {
		return nil, urlForLog, err
	}
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		respBody, rerr := io.ReadAll(upstream.Body)
		_ = upstream.Body.Close()
		if rerr != nil {
			return nil, urlForLog, rerr
		}
		return reuseUpstreamError(upstream, respBody), urlForLog, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = upstream.Body.Close() }()
		dec := json.NewDecoder(upstream.Body)
		for {
			if ctx.Err() != nil {
				_ = pw.CloseWithError(ctx.Err())
				return
			}
			var msg inworldSpeechStreamMsg
			if err := dec.Decode(&msg); err != nil {
				if errors.Is(err, io.EOF) {
					_ = pw.Close()
					return
				}
				_ = pw.CloseWithError(err)
				return
			}
			if len(bytes.TrimSpace(msg.Error)) > 0 && string(bytes.TrimSpace(msg.Error)) != "null" {
				_ = pw.CloseWithError(fmt.Errorf("inworld stream error: %s", bytes.TrimSpace(msg.Error)))
				return
			}
			if msg.Result == nil || strings.TrimSpace(msg.Result.AudioContent) == "" {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(msg.Result.AudioContent))
			if err != nil {
				_ = pw.CloseWithError(fmt.Errorf("inworld stream audioContent base64: %w", err))
				return
			}
			if _, err := pw.Write(raw); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
	}()

	h := http.Header{}
	h.Set("Content-Type", audioMIMEForInworldEncoding(enc))
	out := &http.Response{
		StatusCode: http.StatusOK,
		Status:     http.StatusText(http.StatusOK),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     h,
		Body:       pr,
	}
	return out, urlForLog, nil
}

// ForwardInworldSpeech adapts OpenAI-shaped POST /v1/audio/speech JSON to Inworld POST /tts/v1/voice or /tts/v1/voice:stream.
func ForwardInworldSpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte) (*http.Response, string, error) {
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
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing voice (OpenAI field \"voice\" maps to Inworld voiceId)"}}`)), "", nil
	}
	modelID := strings.TrimSpace(reqFields.Model)
	if modelID == "" {
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing model"}}`)), "", nil
	}
	enc := openAIFormatToInworldEncoding(reqFields.ResponseFormat)
	iwBody := inworldTTSVoiceReq{
		Text:    text,
		VoiceID: voice,
		ModelID: modelID,
		AudioConfig: inworldAudioCfg{
			AudioEncoding: enc,
		},
	}
	if reqFields.Speed != nil && *reqFields.Speed > 0 {
		s := clampSpeakingRate(*reqFields.Speed)
		iwBody.AudioConfig.SpeakingRate = &s
	}
	if reqFields.Stream {
		if !inworldTTSEncodingSupportsStreaming(enc) {
			msg, _ := json.Marshal(map[string]any{
				"error": map[string]string{
					"message": fmt.Sprintf("streaming Inworld TTS with response_format %q is not supported (use mp3, opus, wav, flac, or omit stream)", strings.TrimSpace(reqFields.ResponseFormat)),
				},
			})
			return httpBytesResponse(http.StatusBadRequest, "application/json", msg), "", nil
		}
		return forwardInworldSpeechStream(ctx, client, p, iwBody, enc)
	}
	payload, err := json.Marshal(iwBody)
	if err != nil {
		return nil, "", err
	}
	u := inworldTTSVoiceURL(p)
	urlForLog := URLForLog(u)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyProviderHTTPAuth(httpReq, p)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, urlForLog, err
	}
	respBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, urlForLog, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return reuseUpstreamError(resp, respBody), urlForLog, nil
	}
	var iw struct {
		AudioContent string `json:"audioContent"`
	}
	if err := json.Unmarshal(respBody, &iw); err != nil {
		return httpBytesResponse(http.StatusBadGateway, "application/json", []byte(`{"error":{"message":"inworld TTS response was not valid JSON"}}`)), urlForLog, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(iw.AudioContent))
	if err != nil {
		return httpBytesResponse(http.StatusBadGateway, "application/json", []byte(`{"error":{"message":"inworld TTS audioContent base64 decode failed"}}`)), urlForLog, nil
	}
	out := httpBytesResponse(http.StatusOK, audioMIMEForInworldEncoding(enc), raw)
	return out, urlForLog, nil
}

func reuseUpstreamError(orig *http.Response, body []byte) *http.Response {
	h := orig.Header.Clone()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json")
	}
	return &http.Response{
		StatusCode: orig.StatusCode,
		Status:     orig.Status,
		Proto:      orig.Proto,
		ProtoMajor: orig.ProtoMajor,
		ProtoMinor: orig.ProtoMinor,
		Header:     h,
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

type multipartTranscription struct {
	Model          string
	File           []byte
	FileName       string
	Language       string
	ResponseFormat string
}

func parseMultipartTranscription(body []byte, contentType string) (multipartTranscription, error) {
	var z multipartTranscription
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return z, fmt.Errorf("missing Content-Type")
	}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return z, fmt.Errorf("parse Content-Type: %w", err)
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return z, fmt.Errorf("multipart boundary missing")
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return z, err
		}
		name := strings.ToLower(strings.TrimSpace(part.FormName()))
		switch name {
		case "model":
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return z, rerr
			}
			z.Model = strings.TrimSpace(string(b))
		case "file":
			z.FileName = part.FileName()
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return z, rerr
			}
			z.File = b
		case "language":
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return z, rerr
			}
			z.Language = strings.TrimSpace(string(b))
		case "response_format":
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return z, rerr
			}
			z.ResponseFormat = strings.TrimSpace(string(b))
		default:
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
		}
	}
	if strings.TrimSpace(z.Model) == "" {
		return z, fmt.Errorf("multipart: missing model field")
	}
	if len(z.File) == 0 {
		return z, fmt.Errorf("multipart: missing or empty file field")
	}
	return z, nil
}

func inferSTTAudioEncoding(file []byte) (encoding string, sampleRate int, channels int) {
	if len(file) >= 12 && string(file[:4]) == "RIFF" && string(file[8:12]) == "WAVE" {
		return "AUTO_DETECT", 0, 0
	}
	if len(file) >= 3 && string(file[:3]) == "ID3" {
		return "AUTO_DETECT", 0, 0
	}
	if len(file) >= 2 && file[0] == 0xff && (file[1]&0xe0) == 0xe0 {
		return "AUTO_DETECT", 0, 0
	}
	if len(file) >= 4 && string(file[:4]) == "fLaC" {
		return "AUTO_DETECT", 0, 0
	}
	if len(file) >= 4 && string(file[:4]) == "OggS" {
		return "AUTO_DETECT", 0, 0
	}
	return "LINEAR16", 16000, 1
}

// ForwardInworldTranscription adapts OpenAI multipart /v1/audio/transcriptions to Inworld POST /stt/v1/transcribe.
func ForwardInworldTranscription(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte, contentType string) (*http.Response, string, error) {
	parsed, err := parseMultipartTranscription(body, contentType)
	if err != nil {
		bad, _ := json.Marshal(map[string]any{"error": map[string]string{"message": err.Error()}})
		return httpBytesResponse(http.StatusBadRequest, "application/json", bad), "", nil
	}
	rf := strings.ToLower(strings.TrimSpace(parsed.ResponseFormat))
	switch rf {
	case "", "json", "text":
	default:
		msg, _ := json.Marshal(map[string]any{"error": map[string]string{"message": fmt.Sprintf("response_format %q is not supported for Inworld STT (use json or text)", rf)}})
		return httpBytesResponse(http.StatusBadRequest, "application/json", msg), "", nil
	}

	modelID := strings.TrimSpace(parsed.Model)
	enc, sr, ch := inferSTTAudioEncoding(parsed.File)
	tc := map[string]any{
		"modelId":       modelID,
		"audioEncoding": enc,
	}
	if strings.TrimSpace(parsed.Language) != "" {
		tc["language"] = parsed.Language
	}
	if enc == "LINEAR16" {
		if sr > 0 {
			tc["sampleRateHertz"] = sr
		}
		if ch > 0 {
			tc["numberOfChannels"] = ch
		}
	}
	iwPayload := map[string]any{
		"transcribeConfig": tc,
		"audioData": map[string]any{
			"content": base64.StdEncoding.EncodeToString(parsed.File),
		},
	}
	payload, err := json.Marshal(iwPayload)
	if err != nil {
		return nil, "", err
	}
	u := inworldSTTTranscribeURL(p)
	urlForLog := URLForLog(u)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyProviderHTTPAuth(httpReq, p)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, urlForLog, err
	}
	respBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, urlForLog, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return reuseUpstreamError(resp, respBody), urlForLog, nil
	}
	var iw struct {
		Transcription struct {
			Transcript string `json:"transcript"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(respBody, &iw); err != nil {
		return httpBytesResponse(http.StatusBadGateway, "application/json", []byte(`{"error":{"message":"inworld STT response was not valid JSON"}}`)), urlForLog, nil
	}
	transcript := iw.Transcription.Transcript
	switch rf {
	case "text":
		return httpBytesResponse(http.StatusOK, "text/plain; charset=utf-8", []byte(transcript)), urlForLog, nil
	default:
		out := map[string]string{"text": transcript}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, urlForLog, err
		}
		return httpBytesResponse(http.StatusOK, "application/json", b), urlForLog, nil
	}
}
