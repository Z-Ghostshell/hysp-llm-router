package upstream

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// This file implements Inworld voice-management calls (clone, design, publish)
// used by the consolidated voice registry. Unlike the TTS passthrough adapters,
// these return normalized Go structs because the router owns the registry row
// rather than proxying the vendor response to the client.

// VoiceSample is one audio sample for cloning.
type VoiceSample struct {
	// Audio is the raw audio bytes (any container Inworld accepts).
	Audio []byte
	// Transcription is the optional transcript of the sample.
	Transcription string
}

// CloneVoiceParams is the vendor-agnostic input to a clone call.
type CloneVoiceParams struct {
	DisplayName           string
	LangCode              string
	Description           string
	Tags                  []string
	Samples               []VoiceSample
	RemoveBackgroundNoise bool
}

// ClonedVoiceResult is the normalized result of a clone call.
type ClonedVoiceResult struct {
	VendorVoiceID string
	DisplayName   string
}

// DesignVoiceParams is the vendor-agnostic input to a design call.
type DesignVoiceParams struct {
	Prompt   string
	LangCode string
	// Count is the desired number of preview candidates (vendor may cap it).
	Count int
}

// DesignCandidate is one design preview. Handle is either a vendor-side voice id
// (Inworld, ElevenLabs) or empty when only audio is returned (Fish); AudioBase64
// carries the preview audio for playback and, for handle-less vendors, for save.
type DesignCandidate struct {
	// Handle is the vendor voice id for the preview, when the vendor issues one.
	Handle string
	// AudioBase64 is the preview audio, base64-encoded.
	AudioBase64 string
	MediaType   string
	// Text is the spoken preview text, when returned.
	Text string
}

func inworldWorkspaceRoot(p config.ResolvedProvider, workspaceID string) string {
	return fmt.Sprintf("%s/voices/v1/workspaces/%s", inworldHTTPRoot(p), strings.TrimSpace(workspaceID))
}

func doInworldJSON(ctx context.Context, client *http.Client, p config.ResolvedProvider, method, rawURL string, payload any) ([]byte, int, error) {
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

// InworldCloneVoice calls Inworld voices:clone in the given workspace.
func InworldCloneVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID string, params CloneVoiceParams) (ClonedVoiceResult, error) {
	if len(params.Samples) == 0 {
		return ClonedVoiceResult{}, fmt.Errorf("clone: at least one audio sample is required")
	}
	type iwSample struct {
		AudioData     string `json:"audioData"`
		Transcription string `json:"transcription,omitempty"`
	}
	samples := make([]iwSample, 0, len(params.Samples))
	for _, s := range params.Samples {
		if len(s.Audio) == 0 {
			continue
		}
		samples = append(samples, iwSample{
			AudioData:     base64.StdEncoding.EncodeToString(s.Audio),
			Transcription: strings.TrimSpace(s.Transcription),
		})
	}
	if len(samples) == 0 {
		return ClonedVoiceResult{}, fmt.Errorf("clone: all samples were empty")
	}
	payload := map[string]any{
		"displayName":           strings.TrimSpace(params.DisplayName),
		"voiceSamples":          samples,
		"removeBackgroundNoise": params.RemoveBackgroundNoise,
	}
	if lc := strings.TrimSpace(params.LangCode); lc != "" {
		payload["langCode"] = lc
	}
	if d := strings.TrimSpace(params.Description); d != "" {
		payload["description"] = d
	}
	if len(params.Tags) > 0 {
		payload["tags"] = params.Tags
	}
	rawURL := MergeProviderQuery(inworldWorkspaceRoot(p, workspaceID)+"/voices:clone", p)
	respBody, status, err := doInworldJSON(ctx, client, p, http.MethodPost, rawURL, payload)
	if err != nil {
		return ClonedVoiceResult{}, err
	}
	if status < 200 || status >= 300 {
		return ClonedVoiceResult{}, fmt.Errorf("inworld clone: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var out struct {
		VoiceID     string `json:"voiceId"`
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return ClonedVoiceResult{}, fmt.Errorf("inworld clone: invalid JSON response: %w", err)
	}
	vid := strings.TrimSpace(out.VoiceID)
	if vid == "" {
		vid = strings.TrimSpace(out.Name)
	}
	if vid == "" {
		return ClonedVoiceResult{}, fmt.Errorf("inworld clone: response missing voiceId")
	}
	name := strings.TrimSpace(out.DisplayName)
	if name == "" {
		name = strings.TrimSpace(params.DisplayName)
	}
	return ClonedVoiceResult{VendorVoiceID: vid, DisplayName: name}, nil
}

// InworldDesignVoice calls Inworld voices:design and returns preview candidates.
func InworldDesignVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	prompt := strings.TrimSpace(params.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("design: prompt is required")
	}
	payload := map[string]any{"designPrompt": prompt}
	if lc := strings.TrimSpace(params.LangCode); lc != "" {
		payload["langCode"] = lc
	}
	rawURL := MergeProviderQuery(inworldHTTPRoot(p)+"/voices/v1/voices:design", p)
	respBody, status, err := doInworldJSON(ctx, client, p, http.MethodPost, rawURL, payload)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("inworld design: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	// Inworld returns draft previews, each with a real voiceId and preview audio.
	var out struct {
		Voices []struct {
			VoiceID      string `json:"voiceId"`
			AudioContent string `json:"audioContent"`
			MediaType    string `json:"mediaType"`
		} `json:"voices"`
		Previews []struct {
			VoiceID      string `json:"voiceId"`
			AudioContent string `json:"audioContent"`
			MediaType    string `json:"mediaType"`
		} `json:"previews"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("inworld design: invalid JSON response: %w", err)
	}
	rows := out.Voices
	if len(rows) == 0 {
		rows = out.Previews
	}
	candidates := make([]DesignCandidate, 0, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.VoiceID) == "" {
			continue
		}
		mt := strings.TrimSpace(r.MediaType)
		if mt == "" {
			mt = "audio/mpeg"
		}
		candidates = append(candidates, DesignCandidate{
			Handle:      strings.TrimSpace(r.VoiceID),
			AudioBase64: strings.TrimSpace(r.AudioContent),
			MediaType:   mt,
		})
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("inworld design: no preview candidates returned")
	}
	return candidates, nil
}

// InworldPublishVoice promotes a design draft (by vendor voice id) into a permanent
// library voice. Metadata only; no audio re-upload.
func InworldPublishVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, vendorVoiceID string, params CloneVoiceParams) (ClonedVoiceResult, error) {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return ClonedVoiceResult{}, fmt.Errorf("publish: vendor voice id is required")
	}
	payload := map[string]any{}
	if n := strings.TrimSpace(params.DisplayName); n != "" {
		payload["displayName"] = n
	}
	if d := strings.TrimSpace(params.Description); d != "" {
		payload["description"] = d
	}
	if len(params.Tags) > 0 {
		payload["tags"] = params.Tags
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/voices/v1/voices/%s:publish", inworldHTTPRoot(p), vid), p)
	respBody, status, err := doInworldJSON(ctx, client, p, http.MethodPost, rawURL, payload)
	if err != nil {
		return ClonedVoiceResult{}, err
	}
	if status < 200 || status >= 300 {
		return ClonedVoiceResult{}, fmt.Errorf("inworld publish: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	name := strings.TrimSpace(params.DisplayName)
	var out struct {
		VoiceID     string `json:"voiceId"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(respBody, &out); err == nil {
		if strings.TrimSpace(out.VoiceID) != "" {
			vid = strings.TrimSpace(out.VoiceID)
		}
		if strings.TrimSpace(out.DisplayName) != "" {
			name = strings.TrimSpace(out.DisplayName)
		}
	}
	return ClonedVoiceResult{VendorVoiceID: vid, DisplayName: name}, nil
}

// InworldDeleteVoice deletes a voice from an Inworld workspace (best-effort cleanup).
func InworldDeleteVoice(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID, vendorVoiceID string) error {
	vid := strings.TrimSpace(vendorVoiceID)
	if vid == "" {
		return fmt.Errorf("delete: vendor voice id is required")
	}
	rawURL := MergeProviderQuery(fmt.Sprintf("%s/voices/%s", inworldWorkspaceRoot(p, workspaceID), vid), p)
	respBody, status, err := doInworldJSON(ctx, client, p, http.MethodDelete, rawURL, nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("inworld delete: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	return nil
}
