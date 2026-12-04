package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// Volcengine (Doubao) v3 unidirectional TTS over HTTP chunked.
//
// The upstream answers 200 and then streams newline-delimited JSON frames, each
// carrying a base64 audio slice, a sentence timestamp, or a terminal status. See
// docs/volcengine-tts-adapter.md for the mapping rationale.
const (
	// volcTTSPathSpeech is the speech-console channel path (kind: volcengine).
	volcTTSPathSpeech = "/api/v3/tts/unidirectional"
	// volcTTSPathArk is the Ark Agent Plan channel path (kind: volcengine-ark).
	volcTTSPathArk = "/api/v3/plan/tts/unidirectional"

	// volcCodeOK marks a data-bearing frame; volcCodeFinished ends the stream.
	volcCodeOK       = 0
	volcCodeFinished = 20000000
	// volcCodeTextLimit is returned when the submitted text exceeds the vendor limit.
	volcCodeTextLimit = 40402003
	// volcCodePermissionMin/Max bound the vendor's 450000xx authorization family.
	// It is a range, not a single code: 45000000 covers voice authorization and
	// concurrency throttling, while neighbours such as 45000030 (Agent Plan
	// deduction not enabled) report other permission failures. Treating only the
	// exact 45000000 as permission-related would let the rest fall through to 502,
	// which ShouldRetryUpstream retries — pointlessly walking the whole account
	// pool on a permanent configuration error.
	volcCodePermissionMin = 45000000
	volcCodePermissionMax = 45999999

	// volcDefaultSampleRate matches the vendor default for req_params.audio_params.
	volcDefaultSampleRate = 24000

	// volcMaxFrameBytes caps a single JSON frame. Audio slices are small; this only
	// guards against a malformed upstream producing an unbounded line.
	volcMaxFrameBytes = 8 << 20
)

// volcHTTPRoot returns the provider base URL without a trailing slash.
func volcHTTPRoot(p config.ResolvedProvider) string {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		base = config.VolcengineDefaultBaseURL
	}
	return base
}

// volcTTSURL builds the unidirectional TTS endpoint for the provider's channel.
// A base_url that already carries a path is treated as the full endpoint, so an
// operator can point at a regional host or the SSE variant without a code change.
func volcTTSURL(p config.ResolvedProvider) string {
	root := volcHTTPRoot(p)
	if volcBaseHasPath(root) {
		return MergeProviderQuery(root, p)
	}
	path := volcTTSPathSpeech
	if strings.EqualFold(strings.TrimSpace(p.Kind), config.KindVolcengineArk) {
		path = volcTTSPathArk
	}
	return MergeProviderQuery(root+path, p)
}

// volcBaseHasPath reports whether base_url carries a path beyond the host root.
func volcBaseHasPath(base string) bool {
	rest := base
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	return strings.Contains(rest, "/")
}

// applyVolcAuth sets the vendor auth headers.
//
// The speech console issues either a single API key (new console) or an
// "<app_id>|<access_token>" pair (legacy console); the Ark channel only ever
// issues a single key, and config rejects the piped form for that kind.
func applyVolcAuth(req *http.Request, p config.ResolvedProvider) {
	key := strings.TrimSpace(p.APIKey)
	if appID, accessKey, ok := strings.Cut(key, "|"); ok {
		req.Header.Set("X-Api-App-Id", strings.TrimSpace(appID))
		req.Header.Set("X-Api-Access-Key", strings.TrimSpace(accessKey))
		return
	}
	req.Header.Set("X-Api-Key", key)
}

// openAIFormatToVolcFormat maps OpenAI response_format to the vendor's audio format.
//
// The vendor accepts "wav" but, per its docs, emits a WAV header per frame in
// streaming mode. We therefore always request pcm for wav and, on the buffered
// path, wrap the result in a single RIFF header ourselves.
func openAIFormatToVolcFormat(responseFormat string) (format, mime string) {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "", "mp3", "aac":
		return "mp3", "audio/mpeg"
	case "opus", "ogg_opus", "ogg":
		return "ogg_opus", "audio/ogg"
	case "pcm":
		return "pcm", "application/octet-stream"
	case "wav":
		return "pcm", "audio/wav"
	default:
		return "mp3", "audio/mpeg"
	}
}

// volcFormatSupportsStreaming reports whether concatenated frames form a valid
// stream for the client. Raw pcm has no container to delimit it and wav would
// need a length-prefixed header, so both are buffered instead.
func volcFormatSupportsStreaming(responseFormat string) bool {
	switch strings.ToLower(strings.TrimSpace(responseFormat)) {
	case "", "mp3", "aac", "opus", "ogg_opus", "ogg":
		return true
	default:
		return false
	}
}

// openAISpeedToVolcSpeechRate converts the OpenAI speed multiplier to the vendor's
// integer percentage delta. The vendor tops out at 2.0x (100) and bottoms at
// 0.5x (-50); values beyond that clamp.
func openAISpeedToVolcSpeechRate(speed float64) int {
	rate := math.Round((speed - 1) * 100)
	if rate < -50 {
		rate = -50
	}
	if rate > 100 {
		rate = 100
	}
	return int(rate)
}

// volcSpeechFrame is one newline-delimited JSON frame from the upstream.
type volcSpeechFrame struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    string          `json:"data"`
	Usage   *volcFrameUsage `json:"usage"`
	// Sentence carries timestamp/subtitle payloads, which have no place in an
	// OpenAI audio-bytes response; frames bearing it are skipped.
	Sentence json.RawMessage `json:"sentence"`
}

type volcFrameUsage struct {
	TextWords int64 `json:"text_words"`
}

// volcIsPermissionCode reports whether code is in the vendor's authorization family.
func volcIsPermissionCode(code int) bool {
	return code >= volcCodePermissionMin && code <= volcCodePermissionMax
}

// volcStatusForCode maps a vendor frame code onto an HTTP status so the router's
// breaker and account fallback (which key off the status) behave correctly.
// Concurrency throttling in particular must surface as 429, not as a truncated 200,
// while permanent authorization failures must not land on a retryable 5xx.
func volcStatusForCode(code int, message string) int {
	if code == volcCodeTextLimit {
		return http.StatusBadRequest
	}
	if volcIsPermissionCode(code) {
		if strings.Contains(strings.ToLower(message), "concurrency") {
			return http.StatusTooManyRequests
		}
		return http.StatusForbidden
	}
	return http.StatusBadGateway
}

// volcPermissionHint returns an actionable note for the authorization failures we
// can identify from the vendor's message, or "" when the message speaks for itself.
// The vendor reuses the 450000xx family for several unrelated causes.
func volcPermissionHint(code int, message string) string {
	if !volcIsPermissionCode(code) {
		return ""
	}
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "concurrency"):
		// Surfaced as 429 and retried against the next account; no operator hint needed.
		return ""
	case strings.Contains(lower, "agentplandeduct") || strings.Contains(lower, "deduction is not enabled"):
		return "enable Agent Plan deduction for this account/seat in the Ark console (Activation Management -> deduction settings), or route this model through kind: volcengine instead"
	case strings.Contains(lower, "speaker"):
		return "the speaker must belong to the model family selected by X-Api-Resource-Id; check that the voice and the model's upstream_model are the same generation"
	default:
		return "check that the credential, the resource id (upstream_model) and the voice are all enabled for this account"
	}
}

// volcErrorResponse renders a vendor frame error as an OpenAI-shaped JSON error.
func volcErrorResponse(code int, message string, logID string) *http.Response {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "volcengine TTS error"
	}
	detail := map[string]any{
		"message": fmt.Sprintf("volcengine TTS error %d: %s", code, msg),
		"type":    "upstream_error",
		"code":    code,
	}
	// Append a hint only when it matches the actual failure: the vendor reuses the
	// 450000xx family for unrelated causes, so a blanket "check your voice" note
	// would misdirect debugging of e.g. an unenabled billing plan.
	if hint := volcPermissionHint(code, msg); hint != "" {
		detail["message"] = fmt.Sprintf("volcengine TTS error %d: %s (%s)", code, msg, hint)
	}
	body, err := json.Marshal(map[string]any{"error": detail})
	if err != nil {
		body = []byte(`{"error":{"message":"volcengine TTS error"}}`)
	}
	resp := httpBytesResponse(volcStatusForCode(code, msg), "application/json", body)
	if logID != "" {
		resp.Header.Set(volcLogIDHeader, logID)
	}
	return resp
}

const (
	// volcLogIDHeader is the vendor's trace id; the docs ask callers to record it.
	volcLogIDHeader = "X-Tt-Logid"
)

// buildVolcSpeechPayload maps the inbound OpenAI body plus YAML speech_params
// onto the vendor request. Standard request fields always win over YAML.
func buildVolcSpeechPayload(reqFields openAISpeechLike, params map[string]any) ([]byte, error) {
	audioFormat, _ := openAIFormatToVolcFormat(reqFields.ResponseFormat)

	audioParams := map[string]any{
		"format":      audioFormat,
		"sample_rate": volcDefaultSampleRate,
	}
	additions := map[string]any{}
	var modelVariant string

	// YAML defaults first, so request fields below can overwrite them.
	audioKeys := config.VolcengineAudioParamKeys()
	for k, v := range params {
		switch k {
		case "model":
			if s, ok := v.(string); ok {
				modelVariant = strings.TrimSpace(s)
			}
		case "additions":
			if nested, ok := v.(map[string]any); ok {
				for nk, nv := range nested {
					additions[nk] = nv
				}
			}
		default:
			if _, ok := audioKeys[k]; ok {
				audioParams[k] = v
			}
		}
	}

	if reqFields.Speed != nil && *reqFields.Speed > 0 {
		audioParams["speech_rate"] = openAISpeedToVolcSpeechRate(*reqFields.Speed)
	}
	if e := strings.TrimSpace(reqFields.Emotion); e != "" {
		// The set of supported emotions varies per voice, so it is not validated
		// here; an unsupported value surfaces as a vendor 45000000.
		audioParams["emotion"] = e
	}
	if reqFields.EmotionScale != nil {
		scale := math.Round(*reqFields.EmotionScale)
		if scale < 1 {
			scale = 1
		}
		if scale > 5 {
			scale = 5
		}
		audioParams["emotion_scale"] = int(scale)
	}
	if instr := strings.TrimSpace(reqFields.Instructions); instr != "" {
		// Only the first entry is honoured upstream, and it is not billed.
		additions["context_texts"] = []string{instr}
	}

	reqParams := map[string]any{
		"text":         strings.TrimSpace(reqFields.Input),
		"speaker":      strings.TrimSpace(reqFields.Voice),
		"audio_params": audioParams,
	}
	if modelVariant != "" {
		reqParams["model"] = modelVariant
	}
	if len(additions) > 0 {
		// The vendor types additions as a JSON-encoded string, not an object.
		encoded, err := json.Marshal(additions)
		if err != nil {
			return nil, fmt.Errorf("encode additions: %w", err)
		}
		reqParams["additions"] = string(encoded)
	}

	return json.Marshal(map[string]any{
		"user":       map[string]any{"uid": "hysp-llm-router"},
		"req_params": reqParams,
	})
}

// ForwardVolcengineSpeech adapts OpenAI POST /v1/audio/speech to the Volcengine
// v3 unidirectional TTS endpoint for kinds volcengine and volcengine-ark.
func ForwardVolcengineSpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, body []byte, params map[string]any) (*http.Response, string, error) {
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
	reqFields.Input = text
	if strings.TrimSpace(reqFields.Voice) == "" {
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing voice (OpenAI field \"voice\" maps to Volcengine req_params.speaker)"}}`)), "", nil
	}
	// The resource id selects the model family and billing tier; the engine has
	// already rewritten model to the row's upstream_model.
	resourceID := strings.TrimSpace(reqFields.Model)
	if resourceID == "" {
		return httpBytesResponse(http.StatusBadRequest, "application/json", []byte(`{"error":{"message":"missing model (maps to Volcengine X-Api-Resource-Id)"}}`)), "", nil
	}
	stream := reqFields.Stream
	if stream && !volcFormatSupportsStreaming(reqFields.ResponseFormat) {
		msg, _ := json.Marshal(map[string]any{
			"error": map[string]string{
				"message": fmt.Sprintf("streaming Volcengine TTS with response_format %q is not supported (use mp3 or opus, or omit stream)", strings.TrimSpace(reqFields.ResponseFormat)),
			},
		})
		return httpBytesResponse(http.StatusBadRequest, "application/json", msg), "", nil
	}

	payload, err := buildVolcSpeechPayload(reqFields, params)
	if err != nil {
		return nil, "", err
	}

	rawURL := volcTTSURL(p)
	urlForLog := URLForLog(rawURL)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, urlForLog, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Api-Resource-Id", resourceID)
	httpReq.Header.Set("X-Api-Request-Id", newRequestID())
	// Ask for billable character counts on the terminal frame.
	httpReq.Header.Set("X-Control-Require-Usage-Tokens-Return", "*")
	applyVolcAuth(httpReq, p)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, urlForLog, err
	}
	logID := resp.Header.Get(volcLogIDHeader)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, urlForLog, rerr
		}
		return reuseUpstreamError(resp, respBody), urlForLog, nil
	}

	_, mime := openAIFormatToVolcFormat(reqFields.ResponseFormat)
	wantWAV := strings.EqualFold(strings.TrimSpace(reqFields.ResponseFormat), "wav")
	if stream {
		return forwardVolcSpeechStream(ctx, resp, mime, logID, urlForLog)
	}
	return forwardVolcSpeechBuffered(resp, mime, logID, urlForLog, wantWAV, sampleRateFromParams(params))
}

// sampleRateFromParams returns the effective sample rate for WAV header synthesis.
func sampleRateFromParams(params map[string]any) int {
	if raw, ok := params["sample_rate"]; ok {
		switch n := raw.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(n)
		}
	}
	return volcDefaultSampleRate
}

// volcFrameScanner reads newline-delimited JSON frames from the upstream body.
func volcFrameScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), volcMaxFrameBytes)
	return sc
}

// decodeVolcFrame parses one line, tolerating the SSE "data:" prefix so a
// base_url pointed at the /sse variant still works.
func decodeVolcFrame(line string) (volcSpeechFrame, bool) {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "event:") {
		return volcSpeechFrame{}, false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "data:"))
	if s == "" || s == "[DONE]" {
		return volcSpeechFrame{}, false
	}
	var frame volcSpeechFrame
	if err := json.Unmarshal([]byte(s), &frame); err != nil {
		return volcSpeechFrame{}, false
	}
	return frame, true
}

// forwardVolcSpeechBuffered collects every frame, so a mid-stream error still
// produces a structured status rather than truncated audio, and the terminal
// usage frame can be reported back to the caller.
func forwardVolcSpeechBuffered(resp *http.Response, mime, logID, urlForLog string, wantWAV bool, sampleRate int) (*http.Response, string, error) {
	defer func() { _ = resp.Body.Close() }()

	var audio bytes.Buffer
	var usage *volcFrameUsage
	sc := volcFrameScanner(resp.Body)
	for sc.Scan() {
		frame, ok := decodeVolcFrame(sc.Text())
		if !ok {
			continue
		}
		switch {
		case frame.Code == volcCodeFinished:
			if frame.Usage != nil {
				usage = frame.Usage
			}
		case frame.Code != volcCodeOK:
			return volcErrorResponse(frame.Code, frame.Message, logID), urlForLog, nil
		case frame.Data != "":
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(frame.Data))
			if err != nil {
				return httpBytesResponse(http.StatusBadGateway, "application/json",
					[]byte(`{"error":{"message":"volcengine TTS audio frame base64 decode failed"}}`)), urlForLog, nil
			}
			audio.Write(raw)
		}
		// Frames carrying only `sentence` (timestamps/subtitles) are skipped: an
		// OpenAI audio response has nowhere to put them.
	}
	if err := sc.Err(); err != nil {
		return nil, urlForLog, fmt.Errorf("volcengine TTS read frames: %w", err)
	}
	if audio.Len() == 0 {
		return httpBytesResponse(http.StatusBadGateway, "application/json",
			[]byte(`{"error":{"message":"volcengine TTS returned no audio data"}}`)), urlForLog, nil
	}

	payload := audio.Bytes()
	if wantWAV {
		payload = wrapPCMAsWAV(payload, sampleRate)
	}
	out := httpBytesResponse(http.StatusOK, mime, payload)
	if logID != "" {
		out.Header.Set(volcLogIDHeader, logID)
	}
	if usage != nil && usage.TextWords > 0 {
		// Consumed and stripped by the API layer; never reaches the client.
		out.Header.Set(HeaderUpstreamUnits, strconv.FormatInt(usage.TextWords, 10))
	}
	return out, urlForLog, nil
}

// forwardVolcSpeechStream pipes decoded audio frames to the client as they arrive.
//
// Headers are committed only once the first audio frame decodes, so an error
// frame arriving before any audio can still be reported as a real status code.
// After that point a late error can only close the stream, and the terminal
// usage frame is no longer reportable — the API layer falls back to the
// request-side character estimate.
func forwardVolcSpeechStream(ctx context.Context, resp *http.Response, mime, logID, urlForLog string) (*http.Response, string, error) {
	sc := volcFrameScanner(resp.Body)
	var first []byte

	for sc.Scan() {
		frame, ok := decodeVolcFrame(sc.Text())
		if !ok {
			continue
		}
		if frame.Code == volcCodeFinished {
			break
		}
		if frame.Code != volcCodeOK {
			_ = resp.Body.Close()
			return volcErrorResponse(frame.Code, frame.Message, logID), urlForLog, nil
		}
		if frame.Data == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(frame.Data))
		if err != nil {
			_ = resp.Body.Close()
			return httpBytesResponse(http.StatusBadGateway, "application/json",
				[]byte(`{"error":{"message":"volcengine TTS audio frame base64 decode failed"}}`)), urlForLog, nil
		}
		first = raw
		break
	}
	if err := sc.Err(); err != nil {
		_ = resp.Body.Close()
		return nil, urlForLog, fmt.Errorf("volcengine TTS read frames: %w", err)
	}
	if first == nil {
		_ = resp.Body.Close()
		return httpBytesResponse(http.StatusBadGateway, "application/json",
			[]byte(`{"error":{"message":"volcengine TTS returned no audio data"}}`)), urlForLog, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = resp.Body.Close() }()
		if _, err := pw.Write(first); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		for sc.Scan() {
			if ctx.Err() != nil {
				_ = pw.CloseWithError(ctx.Err())
				return
			}
			frame, ok := decodeVolcFrame(sc.Text())
			if !ok {
				continue
			}
			if frame.Code == volcCodeFinished {
				_ = pw.Close()
				return
			}
			if frame.Code != volcCodeOK {
				_ = pw.CloseWithError(fmt.Errorf("volcengine TTS error %d: %s", frame.Code, frame.Message))
				return
			}
			if frame.Data == "" {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(frame.Data))
			if err != nil {
				_ = pw.CloseWithError(fmt.Errorf("volcengine TTS audio frame base64: %w", err))
				return
			}
			if _, err := pw.Write(raw); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
		if err := sc.Err(); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()

	h := http.Header{}
	h.Set("Content-Type", mime)
	if logID != "" {
		h.Set(volcLogIDHeader, logID)
	}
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

// wrapPCMAsWAV prefixes raw 16-bit mono PCM with a RIFF header. The vendor emits
// a header per frame when asked for wav directly, so we request pcm and add one.
func wrapPCMAsWAV(pcm []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = volcDefaultSampleRate
	}
	const (
		channels      = 1
		bitsPerSample = 16
	)
	byteRate := sampleRate * channels * bitsPerSample / 8
	blockAlign := channels * bitsPerSample / 8

	var buf bytes.Buffer
	buf.Grow(44 + len(pcm))
	buf.WriteString("RIFF")
	writeLE32(&buf, uint32(36+len(pcm)))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	writeLE32(&buf, 16) // PCM fmt chunk size
	writeLE16(&buf, 1)  // audio format: PCM
	writeLE16(&buf, uint16(channels))
	writeLE32(&buf, uint32(sampleRate))
	writeLE32(&buf, uint32(byteRate))
	writeLE16(&buf, uint16(blockAlign))
	writeLE16(&buf, bitsPerSample)
	buf.WriteString("data")
	writeLE32(&buf, uint32(len(pcm)))
	buf.Write(pcm)
	return buf.Bytes()
}

func writeLE16(buf *bytes.Buffer, v uint16) {
	buf.Write([]byte{byte(v), byte(v >> 8)})
}

func writeLE32(buf *bytes.Buffer, v uint32) {
	buf.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
}
