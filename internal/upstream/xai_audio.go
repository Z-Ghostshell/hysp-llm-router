package upstream

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// ForwardXAISpeech adapts OpenAI POST /v1/audio/speech JSON to xAI POST /v1/tts
// or WebSocket streaming at wss://…/v1/tts when stream is true.
// See https://docs.x.ai/developers/model-capabilities/audio/text-to-speech
func ForwardXAISpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte) (*http.Response, string, error) {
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
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing voice (OpenAI field \"voice\" maps to xAI voice_id)"}}`)), "", nil
	}
	if reqFields.Stream {
		return forwardXAISpeechWebSocket(ctx, client, p, text, voice, reqFields.ResponseFormat)
	}
	lang := "en"
	xaiBody := map[string]any{
		"text":     text,
		"voice_id": voice,
		"language": lang,
	}
	payload, err := json.Marshal(xaiBody)
	if err != nil {
		return nil, "", err
	}
	u, ok := xaiTTSURLRaw(p)
	if !ok {
		return nil, "", fmt.Errorf("xAI TTS URL resolution failed")
	}
	urlForLog := URLForLog(u)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyProviderHTTPAuth(httpReq, p)
	resp, err := client.Do(httpReq)
	return resp, urlForLog, err
}

const xaiTTSMaxTextDeltaRunes = 15000

func openAIResponseFormatToXAICodec(responseFormat string) string {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "wav":
		return "wav"
	case "pcm":
		return "pcm"
	case "flac":
		// xAI streaming query codec set is mp3|wav|pcm|… — no flac; pick mp3 for safe concat.
		return "mp3"
	default:
		return "mp3"
	}
}

func xaiCodecContentType(codec string) string {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "wav":
		return "audio/wav"
	case "pcm":
		return "application/octet-stream"
	default:
		return "audio/mpeg"
	}
}

func splitXAITextDeltas(text string) []string {
	r := []rune(text)
	if len(r) <= xaiTTSMaxTextDeltaRunes {
		return []string{text}
	}
	var out []string
	for i := 0; i < len(r); i += xaiTTSMaxTextDeltaRunes {
		j := i + xaiTTSMaxTextDeltaRunes
		if j > len(r) {
			j = len(r)
		}
		out = append(out, string(r[i:j]))
	}
	return out
}

func xaiTTSWebSocketEndpoint(p config.ResolvedProvider, voice, codec, lang string) (string, error) {
	raw := XAITTSWebSocketURL(p.BaseURL)
	raw = MergeProviderQuery(raw, p)
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("voice", voice)
	q.Set("language", lang)
	q.Set("codec", codec)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func applyProviderWebSocketAuth(opts *websocket.DialOptions, p config.ResolvedProvider) {
	if opts.HTTPHeader == nil {
		opts.HTTPHeader = http.Header{}
	}
	switch strings.ToLower(strings.TrimSpace(p.AuthHeader)) {
	case "api-key":
		opts.HTTPHeader.Set("api-key", p.APIKey)
	case "basic":
		opts.HTTPHeader.Set("Authorization", "Basic "+strings.TrimSpace(p.APIKey))
	default:
		opts.HTTPHeader.Set("Authorization", "Bearer "+p.APIKey)
	}
}

// forwardXAISpeechWebSocket streams TTS over xAI WebSocket (text.delta / text.done → audio.delta / audio.done).
func forwardXAISpeechWebSocket(ctx context.Context, client *http.Client, p config.ResolvedProvider, text, voice, responseFormat string) (*http.Response, string, error) {
	codec := openAIResponseFormatToXAICodec(responseFormat)
	lang := "en"
	ct := xaiCodecContentType(codec)
	wsURL, err := xaiTTSWebSocketEndpoint(p, voice, codec, lang)
	if err != nil {
		return nil, "", err
	}
	urlForLog := URLForLog(wsURL)

	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = pw.Close() }()
		opts := &websocket.DialOptions{}
		applyProviderWebSocketAuth(opts, p)
		if p.HTTP1Only {
			opts.HTTPClient = http11Client
		} else if client != nil {
			opts.HTTPClient = client
		}
		conn, _, err := websocket.Dial(ctx, wsURL, opts)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

		for _, delta := range splitXAITextDeltas(text) {
			if ctx.Err() != nil {
				_ = pw.CloseWithError(ctx.Err())
				return
			}
			msg, err := json.Marshal(map[string]string{"type": "text.delta", "delta": delta})
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
		doneMsg, err := json.Marshal(map[string]string{"type": "text.done"})
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := conn.Write(ctx, websocket.MessageText, doneMsg); err != nil {
			_ = pw.CloseWithError(err)
			return
		}

		for {
			if ctx.Err() != nil {
				_ = pw.CloseWithError(ctx.Err())
				return
			}
			typ, data, err := conn.Read(ctx)
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var env struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
			}
			if err := json.Unmarshal(data, &env); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			switch env.Type {
			case "audio.delta":
				if strings.TrimSpace(env.Delta) == "" {
					continue
				}
				raw, err := base64.StdEncoding.DecodeString(env.Delta)
				if err != nil {
					_ = pw.CloseWithError(fmt.Errorf("xAI TTS stream audio delta base64: %w", err))
					return
				}
				if _, err := pw.Write(raw); err != nil {
					return
				}
			case "audio.done":
				return
			case "error":
				_ = pw.CloseWithError(fmt.Errorf("xAI TTS stream: %s", string(data)))
				return
			default:
				// ignore heartbeat / unknown types
			}
		}
	}()

	h := http.Header{}
	h.Set("Content-Type", ct)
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

// ForwardXAITranscription adapts OpenAI multipart /v1/audio/transcriptions to xAI POST /v1/stt (multipart).
// xAI requires non-file fields before the file part. See https://docs.x.ai/developers/model-capabilities/audio/speech-to-text
func ForwardXAITranscription(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte, contentType string) (*http.Response, string, error) {
	parsed, err := parseMultipartTranscription(body, contentType)
	if err != nil {
		bad, _ := json.Marshal(map[string]any{"error": map[string]string{"message": err.Error()}})
		return httpBytesResponse(http.StatusBadRequest, "application/json", bad), "", nil
	}
	rf := strings.ToLower(strings.TrimSpace(parsed.ResponseFormat))
	switch rf {
	case "", "json", "text":
	default:
		msg, _ := json.Marshal(map[string]any{"error": map[string]string{"message": fmt.Sprintf("response_format %q is not supported for xAI STT (use json or text)", rf)}})
		return httpBytesResponse(http.StatusBadRequest, "application/json", msg), "", nil
	}

	lang := strings.TrimSpace(parsed.Language)
	if lang == "" {
		lang = "en"
	}
	fname := strings.TrimSpace(parsed.FileName)
	if fname == "" {
		fname = "audio.mp3"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("format", "true"); err != nil {
		return nil, "", err
	}
	if err := mw.WriteField("language", lang); err != nil {
		return nil, "", err
	}
	wpart, err := mw.CreateFormFile("file", fname)
	if err != nil {
		return nil, "", err
	}
	if _, err := wpart.Write(parsed.File); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}

	u, ok := xaiSTTURLRaw(p)
	if !ok {
		return nil, "", fmt.Errorf("xAI STT URL resolution failed")
	}
	urlForLog := URLForLog(u)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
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
	var xr struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(respBody, &xr); err != nil {
		return httpBytesResponse(http.StatusBadGateway, "application/json", []byte(`{"error":{"message":"xAI STT response was not valid JSON"}}`)), urlForLog, nil
	}
	switch rf {
	case "text":
		return httpBytesResponse(http.StatusOK, "text/plain; charset=utf-8", []byte(xr.Text)), urlForLog, nil
	default:
		out := map[string]string{"text": xr.Text}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, urlForLog, err
		}
		return httpBytesResponse(http.StatusOK, "application/json", b), urlForLog, nil
	}
}

func xaiTTSURLRaw(p config.ResolvedProvider) (string, bool) {
	if strings.ToLower(strings.TrimSpace(p.Kind)) != "xai" {
		return "", false
	}
	u := XAITTSURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

func xaiSTTURLRaw(p config.ResolvedProvider) (string, bool) {
	if strings.ToLower(strings.TrimSpace(p.Kind)) != "xai" {
		return "", false
	}
	u := XAISTTURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}
