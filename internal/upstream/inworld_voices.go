package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// InworldListedVoice is one row from GET /voices/v1/voices.
type InworldListedVoice struct {
	VoiceID     string `json:"voiceId"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
}

func inworldListVoicesURL(p config.ResolvedProvider, languages []string) string {
	root := MergeProviderQuery(inworldHTTPRoot(p)+"/voices/v1/voices", p)
	u, err := url.Parse(root)
	if err != nil {
		return root
	}
	q := u.Query()
	for _, l := range languages {
		l = strings.TrimSpace(l)
		if l != "" {
			q.Add("languages", l)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// FetchInworldVoiceList calls Inworld GET /voices/v1/voices (list voices in workspace).
func FetchInworldVoiceList(ctx context.Context, client *http.Client, p config.ResolvedProvider, languages []string) ([]InworldListedVoice, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, inworldListVoicesURL(p, languages), nil)
	if err != nil {
		return nil, err
	}
	applyProviderHTTPAuth(req, p)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("inworld list voices: HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	var wrap struct {
		Voices []InworldListedVoice `json:"voices"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, fmt.Errorf("inworld list voices: invalid JSON: %w", err)
	}
	return wrap.Voices, nil
}
