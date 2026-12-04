package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// SystemVoice is a vendor-side catalog voice (premade / public / workspace system),
// distinct from router-owned llm_voices custom clones.
type SystemVoice struct {
	VendorVoiceID string   `json:"vendor_voice_id"`
	DisplayName   string   `json:"display_name"`
	Description   string   `json:"description,omitempty"`
	Category      string   `json:"category,omitempty"`
	Languages     []string `json:"languages,omitempty"`
	Gender        string   `json:"gender,omitempty"`
	PreviewURL    string   `json:"preview_url,omitempty"`
}

const (
	systemVoiceListPageSize = 100
	// Cap multi-page fetches so a misbehaving vendor cannot blow up the portal.
	systemVoiceListMaxPages = 5
)

// ElevenLabsListSystemVoices lists premade/default voices via GET /v1/voices.
// Filters to category=premade (built-in system voices); cloned/generated are omitted.
func ElevenLabsListSystemVoices(ctx context.Context, client *http.Client, p config.ResolvedProvider) ([]SystemVoice, error) {
	rawURL := MergeProviderQuery(elevenHTTPRoot(p)+"/v1/voices", p)
	respBody, status, err := doElevenJSON(ctx, client, p, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("elevenlabs list voices: HTTP %d: %s", status, bytes.TrimSpace(respBody))
	}
	var wrap struct {
		Voices []struct {
			VoiceID     string            `json:"voice_id"`
			Name        string            `json:"name"`
			Description string            `json:"description"`
			Category    string            `json:"category"`
			PreviewURL  string            `json:"preview_url"`
			Labels      map[string]string `json:"labels"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(respBody, &wrap); err != nil {
		return nil, fmt.Errorf("elevenlabs list voices: invalid JSON: %w", err)
	}
	out := make([]SystemVoice, 0, len(wrap.Voices))
	for _, v := range wrap.Voices {
		cat := strings.ToLower(strings.TrimSpace(v.Category))
		// Premade = ElevenLabs built-in system voices. Skip clones/designs owned by the key.
		if cat != "" && cat != "premade" {
			continue
		}
		id := strings.TrimSpace(v.VoiceID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = id
		}
		sv := SystemVoice{
			VendorVoiceID: id,
			DisplayName:   name,
			Description:   strings.TrimSpace(v.Description),
			Category:      orString(cat, "premade"),
			PreviewURL:    strings.TrimSpace(v.PreviewURL),
		}
		if v.Labels != nil {
			sv.Gender = strings.TrimSpace(v.Labels["gender"])
			if lang := strings.TrimSpace(v.Labels["language"]); lang != "" {
				sv.Languages = []string{lang}
			}
			if accent := strings.TrimSpace(v.Labels["accent"]); accent != "" && sv.Description == "" {
				sv.Description = accent
			}
		}
		out = append(out, sv)
	}
	return out, nil
}

// FishListSystemVoices lists public TTS models via GET /model (self=false).
func FishListSystemVoices(ctx context.Context, client *http.Client, p config.ResolvedProvider) ([]SystemVoice, error) {
	out := make([]SystemVoice, 0, systemVoiceListPageSize)
	for page := 1; page <= systemVoiceListMaxPages; page++ {
		u, err := url.Parse(MergeProviderQuery(fishHTTPRoot(p)+"/model", p))
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("page_size", strconv.Itoa(systemVoiceListPageSize))
		q.Set("page_number", strconv.Itoa(page))
		q.Set("self", "false")
		q.Set("sort_by", "score")
		u.RawQuery = q.Encode()

		respBody, status, err := doFishRequest(ctx, client, p, http.MethodGet, u.String(), "", "", nil)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("fish list models: HTTP %d: %s", status, bytes.TrimSpace(respBody))
		}
		var wrap struct {
			Items []struct {
				ID          string   `json:"_id"`
				Type        string   `json:"type"`
				Title       string   `json:"title"`
				Description string   `json:"description"`
				Languages   []string `json:"languages"`
				Tags        []string `json:"tags"`
			} `json:"items"`
			HasMore *bool `json:"has_more"`
		}
		if err := json.Unmarshal(respBody, &wrap); err != nil {
			return nil, fmt.Errorf("fish list models: invalid JSON: %w", err)
		}
		for _, m := range wrap.Items {
			if t := strings.ToLower(strings.TrimSpace(m.Type)); t != "" && t != "tts" {
				continue
			}
			id := strings.TrimSpace(m.ID)
			if id == "" {
				continue
			}
			name := strings.TrimSpace(m.Title)
			if name == "" {
				name = id
			}
			out = append(out, SystemVoice{
				VendorVoiceID: id,
				DisplayName:   name,
				Description:   strings.TrimSpace(m.Description),
				Category:      "public",
				Languages:     m.Languages,
			})
		}
		if wrap.HasMore == nil || !*wrap.HasMore || len(wrap.Items) == 0 {
			break
		}
	}
	return out, nil
}

// InworldListSystemVoices lists voices via GET /voices/v1/voices (workspace catalog).
func InworldListSystemVoices(ctx context.Context, client *http.Client, p config.ResolvedProvider) ([]SystemVoice, error) {
	listed, err := FetchInworldVoiceList(ctx, client, p, nil)
	if err != nil {
		return nil, err
	}
	out := make([]SystemVoice, 0, len(listed))
	for _, v := range listed {
		id := strings.TrimSpace(v.VoiceID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(v.DisplayName)
		if name == "" {
			name = id
		}
		out = append(out, SystemVoice{
			VendorVoiceID: id,
			DisplayName:   name,
			Description:   strings.TrimSpace(v.Description),
			Category:      "system",
		})
	}
	return out, nil
}

// ListSystemVoicesForVendor dispatches to the vendor list implementation.
func ListSystemVoicesForVendor(ctx context.Context, client *http.Client, vendor string, p config.ResolvedProvider) ([]SystemVoice, error) {
	switch strings.ToLower(strings.TrimSpace(vendor)) {
	case config.VoiceVendorInworld:
		return InworldListSystemVoices(ctx, client, p)
	case config.VoiceVendorElevenLabs:
		return ElevenLabsListSystemVoices(ctx, client, p)
	case config.VoiceVendorFish:
		return FishListSystemVoices(ctx, client, p)
	default:
		return nil, fmt.Errorf("unknown voice vendor %q", vendor)
	}
}
