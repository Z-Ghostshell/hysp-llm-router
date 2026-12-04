package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// Fish Audio voice-management adapter. Fish calls a persistent cloned voice a
// "model" (an object with an _id used later as reference_id for TTS). Voice design
// is stateless: it returns base64 audio previews with NO handle, so persisting a
// designed voice means re-uploading that audio as a model.
//
// Auth: Authorization: Bearer <key> (the default). Design requires a
// `model: voice-design-1` HTTP header; TTS requires a `model:` header selecting
// the synthesis model. Fish has no vendor workspace concept.
//
// Docs: https://docs.fish.audio

const fishDesignModelHeader = "voice-design-1"

func fishHTTPRoot(p config.ResolvedProvider) string {
	root := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if root == "" {
		root = "https://api.fish.audio"
	}
	return root
}

// FishCloneVoice creates a voice model via POST /model (multipart, train_mode=fast).
func FishCloneVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, params CloneVoiceParams) (ClonedVoiceResult, error) {
	if len(params.Samples) == 0 {
		return ClonedVoiceResult{}, fmt.Errorf("clone: at least one audio sample is required")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("type", "tts")
	_ = mw.WriteField("title", strings.TrimSpace(params.DisplayName))
	_ = mw.WriteField("train_mode", "fast")
	// Keep clones private by default; a public model would require a cover image.
	_ = mw.WriteField("visibility", "private")
	if d := strings.TrimSpace(params.Description); d != "" {
		_ = mw.WriteField("description", d)
	}
	for _, t := range params.Tags {
		if t = strings.TrimSpace(t); t != "" {
			_ = mw.WriteField("tags", t)
		}
	}
	for i, s := range params.Samples {
		if len(s.Audio) == 0 {
			continue
		}
		fw, err := mw.CreateFormFile("voices", fmt.Sprintf("sample-%d", i))
		if err != nil {
			return ClonedVoiceResult{}, err
		}
		if _, err := fw.Write(s.Audio); err != nil {
			return ClonedVoiceResult{}, err
		}
		if tr := strings.TrimSpace(s.Transcription); tr != "" {
			_ = mw.WriteField("texts", tr)
		}
	}
	if err := mw.Close(); err != nil {
		return ClonedVoiceResult{}, err
	}
	rawURL := MergeProviderQuery(fishHTTPRoot(p)+"/model", p)
	respBody, status, err := doFishRequest(ctx, client, p, http.MethodPost, rawURL, mw.FormDataContentType(), "", buf.Bytes())
	if err != nil {
		return ClonedVoiceResult{}, err
	}
	if status < 200 || status >= 300 {
		return ClonedVoiceResult{}, fmt.Errorf("fish clone: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		ID    string `json:"_id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return ClonedVoiceResult{}, fmt.Errorf("fish clone: invalid JSON: %w", err)
	}
	if strings.TrimSpace(out.ID) == "" {
		return ClonedVoiceResult{}, fmt.Errorf("fish clone: response missing _id")
	}
	return ClonedVoiceResult{VendorVoiceID: out.ID, DisplayName: orString(out.Title, params.DisplayName)}, nil
}

// FishDesignVoice generates preview candidates via POST /v1/voice-design.
// Candidates are handle-less: only base64 audio is returned.
func FishDesignVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	prompt := strings.TrimSpace(params.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("design: prompt is required")
	}
	payload := map[string]any{"instruction": prompt}
	if lc := strings.TrimSpace(params.LangCode); lc != "" {
		payload["language"] = lc
	}
	if params.Count > 0 {
		payload["n"] = params.Count
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	rawURL := MergeProviderQuery(fishHTTPRoot(p)+"/v1/voice-design", p)
	respBody, status, err := doFishRequest(ctx, client, p, http.MethodPost, rawURL, "application/json", fishDesignModelHeader, b)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("fish design: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		Candidates []struct {
			AudioBase64 string `json:"audio_base64"`
			Text        string `json:"text"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("fish design: invalid JSON: %w", err)
	}
	candidates := make([]DesignCandidate, 0, len(out.Candidates))
	for _, c := range out.Candidates {
		if strings.TrimSpace(c.AudioBase64) == "" {
			continue
		}
		// Handle-less: no vendor id. The router keeps the audio to re-upload on save.
		candidates = append(candidates, DesignCandidate{
			Handle:      "",
			AudioBase64: strings.TrimSpace(c.AudioBase64),
			MediaType:   "audio/wav",
			Text:        c.Text,
		})
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("fish design: no preview candidates returned")
	}
	return candidates, nil
}

// FishSaveDesign persists a designed voice by re-uploading the preview audio as a
// model (Fish has no vendor-side save step for a design preview).
func FishSaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, preview SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error) {
	if len(preview.Audio) == 0 {
		return ClonedVoiceResult{}, fmt.Errorf("fish save design: preview audio is required (handle-less vendor)")
	}
	params := meta
	params.Samples = []VoiceSample{{Audio: preview.Audio, Transcription: preview.Transcription}}
	return FishCloneVoice(ctx, client, p, params)
}

// FishDeleteVoice removes a model via DELETE /model/{id}.
func FishDeleteVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, vendorVoiceID string) error {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return fmt.Errorf("delete: vendor voice id is required")
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/model/%s", fishHTTPRoot(p), vid), p)
	respBody, status, err := doFishRequest(ctx, client, p, http.MethodDelete, rawURL, "", "", nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("fish delete: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	return nil
}

// FishPollStatus reads model state from GET /model/{id}. "trained" → active.
func FishPollStatus(ctx context.Context, client *http.Client, p config.ResolvedProvider, vendorVoiceID string) (VoiceLifecycleStatus, error) {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return VoiceStatusActive, fmt.Errorf("poll: vendor voice id is required")
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/model/%s", fishHTTPRoot(p), vid), p)
	respBody, status, err := doFishRequest(ctx, client, p, http.MethodGet, rawURL, "", "", nil)
	if err != nil {
		return VoiceStatusTraining, err
	}
	if status < 200 || status >= 300 {
		return VoiceStatusTraining, fmt.Errorf("fish poll: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return VoiceStatusTraining, fmt.Errorf("fish poll: invalid JSON: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(out.State)) {
	case "trained":
		return VoiceStatusActive, nil
	case "failed":
		return VoiceStatusFailed, nil
	default: // created, training
		return VoiceStatusTraining, nil
	}
}

// doFishRequest performs a Fish HTTP call. modelHeader, when non-empty, is sent as
// the `model:` header (required for design/TTS).
func doFishRequest(ctx context.Context, client *http.Client, p config.ResolvedProvider, method, rawURL, contentType, modelHeader string, body []byte) ([]byte, int, error) {
	if client == nil {
		client = http.DefaultClient
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, 0, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if modelHeader != "" {
		req.Header.Set("model", modelHeader)
	}
	applyProviderHTTPAuth(req, p)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return respBody, resp.StatusCode, nil
}

func orString(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
