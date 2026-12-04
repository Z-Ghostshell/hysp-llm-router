package upstream

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestForwardInworldSpeech_mapsRequestAndAudioResponse(t *testing.T) {
	var sawMethod, sawPath, sawAuth string
	var sawBody []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawMethod = r.Method
		sawPath = r.URL.Path
		sawAuth = r.Header.Get("Authorization")
		var err error
		sawBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		payload := map[string]string{"audioContent": base64.StdEncoding.EncodeToString([]byte{0x01, 0x02, 0xff})}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(ts.Close)

	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:       "inworld",
			BaseURL:    ts.URL,
			AuthHeader: "basic",
		},
		APIKey: "my-basic-credential",
	}

	body := []byte(`{"model":"inworld-tts-1.5-max","input":"Hello","voice":"Dennis","response_format":"mp3"}`)
	resp, err := ForwardAudioSpeech(context.Background(), http.DefaultClient, p, "", body, SpeechRouteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if sawMethod != http.MethodPost || sawPath != "/tts/v1/voice" {
		t.Fatalf("upstream got %s %s", sawMethod, sawPath)
	}
	if sawAuth != "Basic my-basic-credential" {
		t.Fatalf("Authorization: got %q", sawAuth)
	}
	var iwReq map[string]any
	if err := json.Unmarshal(sawBody, &iwReq); err != nil {
		t.Fatal(err)
	}
	if iwReq["text"] != "Hello" || iwReq["voiceId"] != "Dennis" || iwReq["modelId"] != "inworld-tts-1.5-max" {
		t.Fatalf("inworld payload: %v", iwReq)
	}
	ac, ok := iwReq["audioConfig"].(map[string]any)
	if !ok || ac["audioEncoding"] != "MP3" {
		t.Fatalf("audioConfig: %v", iwReq["audioConfig"])
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("Content-Type: got %q", ct)
	}
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || out[0] != 1 {
		t.Fatalf("decoded audio: %v", out)
	}
}

func TestForwardInworldSpeech_stream_concatChunks(t *testing.T) {
	var sawPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		c1 := base64.StdEncoding.EncodeToString([]byte{0x01})
		c2 := base64.StdEncoding.EncodeToString([]byte{0x02, 0x03})
		_, _ = w.Write([]byte(`{"result":{"audioContent":"` + c1 + `"}}` + "\n"))
		_, _ = w.Write([]byte(`{"result":{"audioContent":"` + c2 + `"}}` + "\n"))
	}))
	t.Cleanup(ts.Close)

	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:       "inworld",
			BaseURL:    ts.URL,
			AuthHeader: "basic",
		},
		APIKey: "my-basic-credential",
	}

	body := []byte(`{"model":"inworld-tts-1.5-max","input":"Hello","voice":"Dennis","response_format":"mp3","stream":true}`)
	resp, err := ForwardAudioSpeech(context.Background(), http.DefaultClient, p, "", body, SpeechRouteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if sawPath != "/tts/v1/voice:stream" {
		t.Fatalf("upstream path: got %q", sawPath)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("Content-Type: got %q", ct)
	}
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || out[0] != 1 || out[1] != 2 || out[2] != 3 {
		t.Fatalf("decoded audio: %v", out)
	}
}

func TestForwardInworldSpeech_stream_rejectsUnsupportedEncoding(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "inworld", BaseURL: "http://unused", AuthHeader: "basic"},
		APIKey:   "x",
	}
	body := []byte(`{"model":"m","input":"x","voice":"v","response_format":"pcm","stream":true}`)
	resp, _, err := ForwardInworldSpeech(context.Background(), http.DefaultClient, p, body)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestForwardInworldTranscription_buildsJSONAndParsesResponse(t *testing.T) {
	wavHeader := []byte("RIFFxxxxWAVE")
	audio := append(wavHeader, []byte("fake")...)

	var sawPath string
	var sawBody []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		var err error
		sawBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transcription":{"transcript":"hello world","isFinal":true},"usage":null}`))
	}))
	t.Cleanup(ts.Close)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "groq/whisper-large-v3")
	_ = mw.WriteField("language", "en-US")
	fw, err := mw.CreateFormFile("file", "clip.wav")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(audio)
	_ = mw.Close()

	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:       "inworld",
			BaseURL:    ts.URL,
			AuthHeader: "basic",
		},
		APIKey: "key",
	}

	resp, err := ForwardAudioTranscription(context.Background(), http.DefaultClient, p, "", buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if sawPath != "/stt/v1/transcribe" {
		t.Fatalf("path %q", sawPath)
	}
	var payload map[string]any
	if err := json.Unmarshal(sawBody, &payload); err != nil {
		t.Fatal(err)
	}
	tc, ok := payload["transcribeConfig"].(map[string]any)
	if !ok || tc["modelId"] != "groq/whisper-large-v3" || tc["audioEncoding"] != "AUTO_DETECT" || tc["language"] != "en-US" {
		t.Fatalf("transcribeConfig: %v", tc)
	}

	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("bad response: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	b, _ := io.ReadAll(resp.Body)
	var out map[string]string
	if err := json.Unmarshal(b, &out); err != nil || out["text"] != "hello world" {
		t.Fatalf("body %s err %v", b, err)
	}
}

func TestForwardInworldTranscription_responseFormatText(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transcription":{"transcript":"plain"}}`))
	}))
	t.Cleanup(ts.Close)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "groq/whisper-large-v3")
	_ = mw.WriteField("response_format", "text")
	fw, _ := mw.CreateFormFile("file", "x.wav")
	_, _ = fw.Write([]byte("RIFFxxxxWAVEpad"))
	_ = mw.Close()

	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "inworld", BaseURL: ts.URL, AuthHeader: "basic"},
		APIKey:   "k",
	}
	resp, err := ForwardAudioTranscription(context.Background(), http.DefaultClient, p, "", buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "plain" {
		t.Fatalf("got %q", b)
	}
}
