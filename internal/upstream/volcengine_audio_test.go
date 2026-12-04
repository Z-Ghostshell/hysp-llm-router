package upstream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// volcFrames renders newline-delimited JSON frames like the vendor's chunked response.
func volcFrames(frames ...string) string {
	return strings.Join(frames, "\n") + "\n"
}

func volcAudioFrame(audio string) string {
	return fmt.Sprintf(`{"code":0,"message":"","data":%q}`, base64.StdEncoding.EncodeToString([]byte(audio)))
}

func volcProvider(kind, baseURL, key string) config.ResolvedProvider {
	return config.ResolvedProvider{
		Provider: config.Provider{Kind: kind, BaseURL: baseURL},
		APIKey:   key,
	}
}

func TestForwardVolcengineSpeech_mapsRequestAndConcatenatesFrames(t *testing.T) {
	var gotPath, gotAPIKey, gotResourceID, gotRequestID, gotUsageCtl string
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-Api-Key")
		gotResourceID = r.Header.Get("X-Api-Resource-Id")
		gotRequestID = r.Header.Get("X-Api-Request-Id")
		gotUsageCtl = r.Header.Get("X-Control-Require-Usage-Tokens-Return")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("X-Tt-Logid", "logid-123")
		_, _ = io.WriteString(w, volcFrames(
			volcAudioFrame("AUDIO"),
			`{"code":0,"message":"","data":null,"sentence":{"text":"hi"}}`,
			volcAudioFrame("BYTES"),
			`{"code":20000000,"message":"ok","data":null,"usage":{"text_words":7}}`,
		))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "vk-key")
	body := []byte(`{"model":"seed-tts-2.0","input":"你好","voice":"zh_female_vv_uranus_bigtts","response_format":"mp3"}`)
	resp, urlForLog, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p, body, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: got %d", resp.StatusCode)
	}
	got, _ := io.ReadAll(resp.Body)
	// Audio frames concatenate; the sentence-only frame is skipped.
	if string(got) != "AUDIOBYTES" {
		t.Fatalf("audio: got %q, want %q", got, "AUDIOBYTES")
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Errorf("content-type: got %q", ct)
	}
	if lid := resp.Header.Get("X-Tt-Logid"); lid != "logid-123" {
		t.Errorf("logid: got %q", lid)
	}
	if units := resp.Header.Get(HeaderUpstreamUnits); units != "7" {
		t.Errorf("upstream units: got %q, want 7", units)
	}
	if gotPath != volcTTSPathSpeech {
		t.Errorf("path: got %q, want %q", gotPath, volcTTSPathSpeech)
	}
	if gotAPIKey != "vk-key" {
		t.Errorf("X-Api-Key: got %q", gotAPIKey)
	}
	if gotResourceID != "seed-tts-2.0" {
		t.Errorf("X-Api-Resource-Id: got %q, want the rewritten upstream_model", gotResourceID)
	}
	if gotRequestID == "" {
		t.Error("expected an X-Api-Request-Id")
	}
	if gotUsageCtl != "*" {
		t.Errorf("usage control header: got %q", gotUsageCtl)
	}
	if urlForLog == "" {
		t.Error("expected urlForLog")
	}

	reqParams, _ := gotBody["req_params"].(map[string]any)
	if reqParams["text"] != "你好" {
		t.Errorf("text: got %v", reqParams["text"])
	}
	if reqParams["speaker"] != "zh_female_vv_uranus_bigtts" {
		t.Errorf("speaker: got %v", reqParams["speaker"])
	}
	audioParams, _ := reqParams["audio_params"].(map[string]any)
	if audioParams["format"] != "mp3" {
		t.Errorf("format: got %v", audioParams["format"])
	}
	if audioParams["sample_rate"] != float64(24000) {
		t.Errorf("sample_rate: got %v", audioParams["sample_rate"])
	}
}

func TestForwardVolcengineSpeech_arkChannelPathAndAuth(t *testing.T) {
	var gotPath, gotAPIKey, gotAppID string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-Api-Key")
		gotAppID = r.Header.Get("X-Api-App-Id")
		_, _ = io.WriteString(w, volcFrames(volcAudioFrame("A"), `{"code":20000000,"message":"ok"}`))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengineArk, ts.URL, "ark-key")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if gotPath != volcTTSPathArk {
		t.Errorf("path: got %q, want %q", gotPath, volcTTSPathArk)
	}
	if gotAPIKey != "ark-key" {
		t.Errorf("X-Api-Key: got %q", gotAPIKey)
	}
	if gotAppID != "" {
		t.Errorf("ark channel must not send legacy app-id auth, got %q", gotAppID)
	}
}

func TestForwardVolcengineSpeech_legacyPipedCredential(t *testing.T) {
	var gotAppID, gotAccessKey, gotAPIKey string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAppID = r.Header.Get("X-Api-App-Id")
		gotAccessKey = r.Header.Get("X-Api-Access-Key")
		gotAPIKey = r.Header.Get("X-Api-Key")
		_, _ = io.WriteString(w, volcFrames(volcAudioFrame("A"), `{"code":20000000,"message":"ok"}`))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "123456789|secret-token")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if gotAppID != "123456789" || gotAccessKey != "secret-token" {
		t.Errorf("legacy auth: got app-id %q access-key %q", gotAppID, gotAccessKey)
	}
	if gotAPIKey != "" {
		t.Errorf("legacy auth must not also send X-Api-Key, got %q", gotAPIKey)
	}
}

func TestForwardVolcengineSpeech_appliesSpeechParamsAndRequestOverrides(t *testing.T) {
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		_, _ = io.WriteString(w, volcFrames(volcAudioFrame("A"), `{"code":20000000,"message":"ok"}`))
	}))
	defer ts.Close()

	params := map[string]any{
		"sample_rate":   48000,
		"loudness_rate": 10,
		"model":         "seed-tts-2.0-expressive",
		"additions": map[string]any{
			"explicit_language":       "zh-cn",
			"disable_markdown_filter": true,
		},
	}
	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	// instructions carries CJK on purpose: additions is serialized as a JSON string
	// nested inside the outer JSON body, so this also pins that the double encoding
	// keeps multi-byte text intact.
	body := []byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v","speed":1.5,"emotion":"angry","emotion_scale":9,"instructions":"用痛心的语气说"}`)
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p, body, params)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	reqParams, _ := gotBody["req_params"].(map[string]any)
	if reqParams["model"] != "seed-tts-2.0-expressive" {
		t.Errorf("model variant: got %v", reqParams["model"])
	}
	audioParams, _ := reqParams["audio_params"].(map[string]any)
	if audioParams["sample_rate"] != float64(48000) {
		t.Errorf("sample_rate from YAML: got %v", audioParams["sample_rate"])
	}
	if audioParams["loudness_rate"] != float64(10) {
		t.Errorf("loudness_rate from YAML: got %v", audioParams["loudness_rate"])
	}
	// speed 1.5 -> +50% speech_rate
	if audioParams["speech_rate"] != float64(50) {
		t.Errorf("speech_rate: got %v, want 50", audioParams["speech_rate"])
	}
	if audioParams["emotion"] != "angry" {
		t.Errorf("emotion: got %v", audioParams["emotion"])
	}
	// emotion_scale clamps to the vendor's 1..5 range.
	if audioParams["emotion_scale"] != float64(5) {
		t.Errorf("emotion_scale: got %v, want clamp to 5", audioParams["emotion_scale"])
	}

	// additions is a JSON-encoded string, not an object.
	raw, ok := reqParams["additions"].(string)
	if !ok {
		t.Fatalf("additions: got %T, want a JSON string", reqParams["additions"])
	}
	var additions map[string]any
	if err := json.Unmarshal([]byte(raw), &additions); err != nil {
		t.Fatalf("additions is not valid JSON: %v", err)
	}
	if additions["explicit_language"] != "zh-cn" {
		t.Errorf("explicit_language: got %v", additions["explicit_language"])
	}
	if additions["disable_markdown_filter"] != true {
		t.Errorf("disable_markdown_filter: got %v", additions["disable_markdown_filter"])
	}
	ctxTexts, _ := additions["context_texts"].([]any)
	if len(ctxTexts) != 1 || ctxTexts[0] != "用痛心的语气说" {
		t.Errorf("context_texts from instructions: got %v", additions["context_texts"])
	}
}

func TestForwardVolcengineSpeech_inBandErrorsMapToStatus(t *testing.T) {
	cases := []struct {
		name     string
		frame    string
		wantCode int
	}{
		{
			name:     "concurrency throttle becomes 429 so the breaker trips",
			frame:    `{"code":45000000,"message":"quota exceeded for types: concurrency"}`,
			wantCode: http.StatusTooManyRequests,
		},
		{
			name:     "speaker permission denied becomes 403",
			frame:    `{"code":45000000,"message":"speaker permission denied: get resource id: access denied"}`,
			wantCode: http.StatusForbidden,
		},
		{
			name:     "text limit becomes 400",
			frame:    `{"code":40402003,"message":"TTSExceededTextLimit:exceed max limit"}`,
			wantCode: http.StatusBadRequest,
		},
		{
			// Observed in the wild: the vendor uses the whole 450000xx family for
			// authorization, so a neighbouring code must not fall through to a
			// retryable 502 and walk the account pool on a permanent failure.
			name:     "agent plan deduction not enabled becomes 403, not a retryable 502",
			frame:    `{"code":45000030,"message":"acquire failed err:call ark get status code:403 code:Forbidden.AgentPlanDeductNotEnabled message:Agent Plan deduction is not enabled for this account or seat."}`,
			wantCode: http.StatusForbidden,
		},
		{
			name:     "server error becomes 502",
			frame:    `{"code":55000000,"message":"internal"}`,
			wantCode: http.StatusBadGateway,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The vendor answers 200 and only then reports the failure in-band.
				_, _ = io.WriteString(w, volcFrames(tc.frame))
			}))
			defer ts.Close()

			p := volcProvider(config.KindVolcengine, ts.URL, "k")
			resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
				[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status: got %d, want %d", resp.StatusCode, tc.wantCode)
			}
			payload, _ := io.ReadAll(resp.Body)
			if !strings.Contains(string(payload), "volcengine TTS error") {
				t.Errorf("body: got %q, want a structured error", payload)
			}
		})
	}
}

func TestVolcStatusForCode_permissionFamilyIsNeverRetryable(t *testing.T) {
	// Every authorization code must map to a terminal status. A retryable 5xx here
	// would make the engine walk the whole account pool on a permanent failure.
	for _, code := range []int{45000000, 45000030, 45000001, 45999999} {
		status := volcStatusForCode(code, "permission denied")
		if ShouldRetryUpstream(status) {
			t.Errorf("code %d → HTTP %d, which is retryable", code, status)
		}
		if status != http.StatusForbidden {
			t.Errorf("code %d → HTTP %d, want 403", code, status)
		}
	}
	// Concurrency throttling is the one member that *should* be retried elsewhere.
	if got := volcStatusForCode(45000000, "quota exceeded for types: concurrency"); got != http.StatusTooManyRequests {
		t.Errorf("concurrency: got %d, want 429", got)
	}
	// Outside the family, a server error stays a retryable 502.
	if got := volcStatusForCode(55000000, "internal"); got != http.StatusBadGateway {
		t.Errorf("55000000: got %d, want 502", got)
	}
}

func TestVolcPermissionHint_matchesTheActualCause(t *testing.T) {
	cases := []struct {
		name       string
		code       int
		message    string
		wantSubstr string
	}{
		{
			name:       "deduction not enabled points at the Ark console",
			code:       45000030,
			message:    "code:Forbidden.AgentPlanDeductNotEnabled message:Agent Plan deduction is not enabled",
			wantSubstr: "Agent Plan deduction",
		},
		{
			name:       "speaker mismatch points at the voice generation",
			code:       45000000,
			message:    "speaker permission denied: get resource id: access denied",
			wantSubstr: "same generation",
		},
		{
			name:       "concurrency needs no operator hint",
			code:       45000000,
			message:    "quota exceeded for types: concurrency",
			wantSubstr: "",
		},
		{
			name:       "non-permission codes get no hint",
			code:       55000000,
			message:    "internal",
			wantSubstr: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := volcPermissionHint(tc.code, tc.message)
			if tc.wantSubstr == "" {
				if got != "" {
					t.Fatalf("expected no hint, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSubstr) {
				t.Fatalf("hint %q does not mention %q", got, tc.wantSubstr)
			}
			// A deduction failure must not be blamed on the voice.
			if tc.code == 45000030 && strings.Contains(got, "generation") {
				t.Error("deduction error misattributed to a voice/resource-id mismatch")
			}
		})
	}
}

func TestForwardVolcengineSpeech_errorAfterAudioStillFailsWhenBuffered(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, volcFrames(
			volcAudioFrame("PARTIAL"),
			`{"code":55000000,"message":"died mid-stream"}`,
		))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Buffered path sees the whole stream, so a late failure is a real error
	// rather than silently truncated audio.
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status: got %d, want 502", resp.StatusCode)
	}
}

func TestForwardVolcengineSpeech_streamsAudio(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, volcFrames(
			volcAudioFrame("ONE"),
			volcAudioFrame("TWO"),
			`{"code":20000000,"message":"ok"}`,
		))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v","stream":true,"response_format":"mp3"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: got %d", resp.StatusCode)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ONETWO" {
		t.Fatalf("streamed audio: got %q", got)
	}
}

func TestForwardVolcengineSpeech_streamErrorBeforeAudioKeepsStatus(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, volcFrames(`{"code":45000000,"message":"quota exceeded for types: concurrency"}`))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v","stream":true}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Headers are only committed once audio arrives, so this is still a real 429.
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status: got %d, want 429", resp.StatusCode)
	}
}

func TestForwardVolcengineSpeech_rejectsStreamingForUncontainedFormats(t *testing.T) {
	for _, format := range []string{"pcm", "wav"} {
		t.Run(format, func(t *testing.T) {
			p := volcProvider(config.KindVolcengine, "https://example.invalid", "k")
			body := fmt.Sprintf(`{"model":"seed-tts-2.0","input":"hi","voice":"v","stream":true,"response_format":%q}`, format)
			resp, _, err := ForwardVolcengineSpeech(context.Background(), http.DefaultClient, p, []byte(body), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status: got %d, want 400", resp.StatusCode)
			}
		})
	}
}

func TestForwardVolcengineSpeech_wavWrapsPCMOnce(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		reqParams, _ := body["req_params"].(map[string]any)
		audioParams, _ := reqParams["audio_params"].(map[string]any)
		// wav is requested from the vendor as pcm to avoid a header per frame.
		if audioParams["format"] != "pcm" {
			t.Errorf("format: got %v, want pcm", audioParams["format"])
		}
		_, _ = io.WriteString(w, volcFrames(volcAudioFrame("0123"), `{"code":20000000,"message":"ok"}`))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v","response_format":"wav"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	got, _ := io.ReadAll(resp.Body)
	if len(got) != 44+4 {
		t.Fatalf("wav length: got %d, want 48 (44-byte header + 4 bytes pcm)", len(got))
	}
	if string(got[0:4]) != "RIFF" || string(got[8:12]) != "WAVE" {
		t.Fatalf("missing RIFF/WAVE header: %q", got[:12])
	}
	if string(got[44:]) != "0123" {
		t.Errorf("pcm payload: got %q", got[44:])
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("content-type: got %q", ct)
	}
}

func TestForwardVolcengineSpeech_validatesRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"missing input", `{"model":"seed-tts-2.0","voice":"v"}`},
		{"missing voice", `{"model":"seed-tts-2.0","input":"hi"}`},
		{"missing model", `{"input":"hi","voice":"v"}`},
		{"invalid json", `{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := volcProvider(config.KindVolcengine, "https://example.invalid", "k")
			resp, _, err := ForwardVolcengineSpeech(context.Background(), http.DefaultClient, p, []byte(tc.body), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status: got %d, want 400", resp.StatusCode)
			}
		})
	}
}

func TestForwardVolcengineSpeech_parsesSSEFramesWhenBaseURLOverridden(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/tts/unidirectional/sse" {
			t.Errorf("path: got %q, want the overridden base_url path", r.URL.Path)
		}
		_, _ = io.WriteString(w, "event: 352\ndata: "+volcAudioFrame("SSE")+"\nevent: 152\ndata: {\"code\":20000000,\"message\":\"OK\"}\n")
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL+"/api/v3/tts/unidirectional/sse", "k")
	resp, _, err := ForwardVolcengineSpeech(context.Background(), ts.Client(), p,
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	if string(got) != "SSE" {
		t.Fatalf("audio: got %q", got)
	}
}

func TestOpenAISpeedToVolcSpeechRate(t *testing.T) {
	cases := []struct {
		speed float64
		want  int
	}{
		{1.0, 0},
		{1.5, 50},
		{2.0, 100},
		{0.5, -50},
		{0.25, -50}, // clamps at the vendor floor
		{4.0, 100},  // OpenAI allows up to 4.0; the vendor tops out at 2.0
	}
	for _, tc := range cases {
		if got := openAISpeedToVolcSpeechRate(tc.speed); got != tc.want {
			t.Errorf("speed %v: got %d, want %d", tc.speed, got, tc.want)
		}
	}
}

func TestVolcTTSURL_channelsAndBaseURLOverride(t *testing.T) {
	cases := []struct {
		name    string
		kind    string
		baseURL string
		want    string
	}{
		{
			name: "speech console default",
			kind: config.KindVolcengine, baseURL: config.VolcengineDefaultBaseURL,
			want: "https://openspeech.bytedance.com/api/v3/tts/unidirectional",
		},
		{
			name: "ark plan default",
			kind: config.KindVolcengineArk, baseURL: config.VolcengineDefaultBaseURL,
			want: "https://openspeech.bytedance.com/api/v3/plan/tts/unidirectional",
		},
		{
			name: "base_url with a path is used verbatim",
			kind: config.KindVolcengine, baseURL: "https://voice.ap-southeast-1.bytepluses.com/api/v3/tts/unidirectional",
			want: "https://voice.ap-southeast-1.bytepluses.com/api/v3/tts/unidirectional",
		},
		{
			name: "trailing slash is normalized",
			kind: config.KindVolcengine, baseURL: "https://openspeech.bytedance.com/",
			want: "https://openspeech.bytedance.com/api/v3/tts/unidirectional",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := volcTTSURL(volcProvider(tc.kind, tc.baseURL, "k"))
			if got != tc.want {
				t.Fatalf("url: got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAudioSpeechURL_volcengineKinds(t *testing.T) {
	for _, kind := range []string{config.KindVolcengine, config.KindVolcengineArk} {
		u, ok := AudioSpeechURL(volcProvider(kind, config.VolcengineDefaultBaseURL, "k"))
		if !ok {
			t.Fatalf("%s: expected a URL", kind)
		}
		if !strings.Contains(u, "/tts/unidirectional") {
			t.Errorf("%s: got %q", kind, u)
		}
	}
}

func TestKindSupportsOpenAIAudioSpeech_volcengineKinds(t *testing.T) {
	for _, kind := range []string{config.KindVolcengine, config.KindVolcengineArk} {
		if !KindSupportsOpenAIAudioSpeech(kind) {
			t.Errorf("expected %s to serve openai audio speech", kind)
		}
	}
}

func TestForwardAudioSpeech_dispatchesVolcengineWithSpeechParams(t *testing.T) {
	var gotSampleRate any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		reqParams, _ := body["req_params"].(map[string]any)
		audioParams, _ := reqParams["audio_params"].(map[string]any)
		gotSampleRate = audioParams["sample_rate"]
		_, _ = io.WriteString(w, volcFrames(volcAudioFrame("A"), `{"code":20000000,"message":"ok"}`))
	}))
	defer ts.Close()

	p := volcProvider(config.KindVolcengine, ts.URL, "k")
	opts := SpeechRouteOptions{SpeechParams: config.SpeechParams{
		config.SpeechParamVendorVolcengine: {"sample_rate": 16000},
	}}
	resp, err := ForwardAudioSpeech(context.Background(), ts.Client(), p, "",
		[]byte(`{"model":"seed-tts-2.0","input":"hi","voice":"v"}`), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if gotSampleRate != float64(16000) {
		t.Fatalf("sample_rate threaded from model config: got %v", gotSampleRate)
	}
}
