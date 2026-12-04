package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// ElevenLabs voice-management adapter (clone via IVC + PVC, design, save, delete,
// status polling). ElevenLabs has no vendor workspace in the URL — the API key is
// the workspace — so workspaceID args are ignored here.
//
// Docs: https://elevenlabs.io/docs/api-reference

func elevenHTTPRoot(p config.ResolvedProvider) string {
	root := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if root == "" {
		root = "https://api.elevenlabs.io"
	}
	return root
}

// elevenClonePlainFields excludes files; each returns a form field pair.
func writeMultipartField(mw *multipart.Writer, name, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return mw.WriteField(name, value)
}

// ElevenLabsCloneVoice creates an instant voice clone (IVC) via POST /v1/voices/add.
func ElevenLabsCloneVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, params CloneVoiceParams) (ClonedVoiceResult, error) {
	if len(params.Samples) == 0 {
		return ClonedVoiceResult{}, fmt.Errorf("clone: at least one audio sample is required")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := writeMultipartField(mw, "name", params.DisplayName); err != nil {
		return ClonedVoiceResult{}, err
	}
	_ = writeMultipartField(mw, "description", params.Description)
	if labels := elevenLabelsJSON(params); labels != "" {
		_ = writeMultipartField(mw, "labels", labels)
	}
	for i, s := range params.Samples {
		if len(s.Audio) == 0 {
			continue
		}
		fw, err := mw.CreateFormFile("files", fmt.Sprintf("sample-%d", i))
		if err != nil {
			return ClonedVoiceResult{}, err
		}
		if _, err := fw.Write(s.Audio); err != nil {
			return ClonedVoiceResult{}, err
		}
	}
	if err := mw.Close(); err != nil {
		return ClonedVoiceResult{}, err
	}
	rawURL := MergeProviderQuery(elevenHTTPRoot(p)+"/v1/voices/add", p)
	respBody, status, err := doElevenMultipart(ctx, client, p, rawURL, mw.FormDataContentType(), buf.Bytes())
	if err != nil {
		return ClonedVoiceResult{}, err
	}
	if status < 200 || status >= 300 {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs clone: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		VoiceID string `json:"voice_id"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs clone: invalid JSON: %w", err)
	}
	if strings.TrimSpace(out.VoiceID) == "" {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs clone: response missing voice_id")
	}
	return ClonedVoiceResult{VendorVoiceID: out.VoiceID, DisplayName: params.DisplayName}, nil
}

// elevenLabelsJSON maps tags into ElevenLabs' free-form labels object.
func elevenLabelsJSON(params CloneVoiceParams) string {
	if len(params.Tags) == 0 {
		return ""
	}
	labels := make(map[string]string, len(params.Tags))
	for i, t := range params.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		labels["tag_"+strconv.Itoa(i)] = t
	}
	if len(labels) == 0 {
		return ""
	}
	b, _ := json.Marshal(labels)
	return string(b)
}

// ElevenLabsDesignVoice generates preview candidates via POST /v1/text-to-voice/design.
func ElevenLabsDesignVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	prompt := strings.TrimSpace(params.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("design: prompt is required")
	}
	payload := map[string]any{"voice_description": prompt}
	rawURL := MergeProviderQuery(elevenHTTPRoot(p)+"/v1/text-to-voice/design", p)
	respBody, status, err := doElevenJSON(ctx, client, p, http.MethodPost, rawURL, payload)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("elevenlabs design: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		Previews []struct {
			GeneratedVoiceID string `json:"generated_voice_id"`
			AudioBase64      string `json:"audio_base_64"`
			MediaType        string `json:"media_type"`
		} `json:"previews"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("elevenlabs design: invalid JSON: %w", err)
	}
	candidates := make([]DesignCandidate, 0, len(out.Previews))
	for _, pv := range out.Previews {
		if strings.TrimSpace(pv.GeneratedVoiceID) == "" {
			continue
		}
		mt := strings.TrimSpace(pv.MediaType)
		if mt == "" {
			mt = "audio/mpeg"
		}
		candidates = append(candidates, DesignCandidate{
			Handle:      strings.TrimSpace(pv.GeneratedVoiceID),
			AudioBase64: strings.TrimSpace(pv.AudioBase64),
			MediaType:   mt,
			Text:        out.Text,
		})
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("elevenlabs design: no preview candidates returned")
	}
	return candidates, nil
}

// ElevenLabsSaveDesign materializes a design preview via POST /v1/text-to-voice
// using the generated_voice_id handle. Returns the permanent voice_id.
func ElevenLabsSaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, generatedVoiceID string, meta CloneVoiceParams) (ClonedVoiceResult, error) {
	gid := strings.TrimSpace(generatedVoiceID)
	if gid == "" {
		return ClonedVoiceResult{}, fmt.Errorf("save design: generated voice id is required")
	}
	payload := map[string]any{
		"voice_name":         strings.TrimSpace(meta.DisplayName),
		"generated_voice_id": gid,
	}
	if d := strings.TrimSpace(meta.Description); d != "" {
		payload["voice_description"] = d
	}
	rawURL := MergeProviderQuery(elevenHTTPRoot(p)+"/v1/text-to-voice", p)
	respBody, status, err := doElevenJSON(ctx, client, p, http.MethodPost, rawURL, payload)
	if err != nil {
		return ClonedVoiceResult{}, err
	}
	if status < 200 || status >= 300 {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs save design: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		VoiceID string `json:"voice_id"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs save design: invalid JSON: %w", err)
	}
	if strings.TrimSpace(out.VoiceID) == "" {
		return ClonedVoiceResult{}, fmt.Errorf("elevenlabs save design: response missing voice_id")
	}
	return ClonedVoiceResult{VendorVoiceID: out.VoiceID, DisplayName: meta.DisplayName}, nil
}

// ElevenLabsDeleteVoice removes a voice via DELETE /v1/voices/{voice_id}.
func ElevenLabsDeleteVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, vendorVoiceID string) error {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return fmt.Errorf("delete: vendor voice id is required")
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/v1/voices/%s", elevenHTTPRoot(p), vid), p)
	respBody, status, err := doElevenJSON(ctx, client, p, http.MethodDelete, rawURL, nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("elevenlabs delete: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	return nil
}

// ElevenLabsPollStatus reads fine_tuning state from GET /v1/voices/{voice_id}.
// IVC voices have no fine-tuning and report active.
func ElevenLabsPollStatus(ctx context.Context, client *http.Client, p config.ResolvedProvider, vendorVoiceID string) (VoiceLifecycleStatus, error) {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return VoiceStatusActive, fmt.Errorf("poll: vendor voice id is required")
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/v1/voices/%s", elevenHTTPRoot(p), vid), p)
	respBody, status, err := doElevenJSON(ctx, client, p, http.MethodGet, rawURL, nil)
	if err != nil {
		return VoiceStatusTraining, err
	}
	if status < 200 || status >= 300 {
		return VoiceStatusTraining, fmt.Errorf("elevenlabs poll: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		FineTuning struct {
			State map[string]string `json:"state"`
		} `json:"fine_tuning"`
		FineTuningState string `json:"fine_tuning_state"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return VoiceStatusTraining, fmt.Errorf("elevenlabs poll: invalid JSON: %w", err)
	}
	// Aggregate any per-model states plus the flat field. "fine_tuned" → active.
	states := []string{out.FineTuningState}
	for _, v := range out.FineTuning.State {
		states = append(states, v)
	}
	var sawPending bool
	for _, st := range states {
		switch strings.ToLower(strings.TrimSpace(st)) {
		case "failed":
			return VoiceStatusFailed, nil
		case "fine_tuning", "not_started", "queued", "pending", "training":
			sawPending = true
		}
	}
	if sawPending {
		return VoiceStatusTraining, nil
	}
	return VoiceStatusActive, nil
}

func doElevenJSON(ctx context.Context, client *http.Client, p config.ResolvedProvider, method, rawURL string, payload any) ([]byte, int, error) {
	if client == nil {
		client = http.DefaultClient
	}
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, 0, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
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

func doElevenMultipart(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL, contentType string, body []byte) ([]byte, int, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", contentType)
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
