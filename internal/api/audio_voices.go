package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

type speechVoiceJSON struct {
	Object      string `json:"object"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
}

type speechVoicesListJSON struct {
	Object string            `json:"object"`
	Model  string            `json:"model"`
	Data   []speechVoiceJSON `json:"data"`
}

// handleAudioVoicesOrRegistry dispatches GET /v1/audio/voices.
// When ?model= is set, always serve the logical-model speech catalog (YAML /
// Inworld adapter) — including when the voice registry is configured. Ghost TTS
// and agent UIs rely on this for OpenAI TTS voice pickers. Without ?model=, fall
// through to the cloned/custom voice registry when enabled.
func (s *Server) handleAudioVoicesOrRegistry(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.URL.Query().Get("model")) != "" {
		s.handleAudioVoices(w, r)
		return
	}
	if s.voices != nil {
		s.handleVoicesList(w, r)
		return
	}
	s.handleAudioVoices(w, r)
}

// handleAudioVoices serves GET /v1/audio/voices?model=<logical>.
// Static voices come from YAML speech_voices / speech_voices_profile.
// When speech_voices_adapter is inworld (from YAML [{adapter: inworld}]), proxies to Inworld list-voices API.
func (s *Server) handleAudioVoices(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	mid := strings.TrimSpace(r.URL.Query().Get("model"))
	if mid == "" {
		s.jsonError(w, http.StatusBadRequest, "missing required query parameter: model")
		return
	}
	m, ok := s.idx.Models[mid]
	if !ok {
		s.jsonError(w, http.StatusNotFound, "unknown model")
		return
	}
	var data []speechVoiceJSON
	switch strings.TrimSpace(m.SpeechVoicesAdapter) {
	case "inworld":
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
		defer cancel()
		rp, hasIW := config.FirstInworldProvider(m, s.idx)
		if !hasIW {
			s.jsonError(w, http.StatusInternalServerError, "model has no inworld routing provider")
			return
		}
		raw, err := upstream.FetchInworldVoiceList(ctx, s.engine.HTTPClient(), rp, m.SpeechVoicesAdapterLanguages)
		if err != nil {
			if s.log != nil {
				s.log.Warn("list inworld voices", "error", err)
			}
			s.jsonError(w, http.StatusBadGateway, err.Error())
			return
		}
		data = speechVoicesFromInworldListed(raw)
	default:
		data = speechVoicesFromModel(m)
	}
	if g := strings.TrimSpace(r.URL.Query().Get("group")); g != "" {
		filtered := make([]speechVoiceJSON, 0, len(data))
		for _, v := range data {
			if strings.EqualFold(v.Group, g) {
				filtered = append(filtered, v)
			}
		}
		data = filtered
	}
	out := speechVoicesListJSON{
		Object: "list",
		Model:  mid,
		Data:   data,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func speechVoicesFromModel(m config.Model) []speechVoiceJSON {
	if len(m.SpeechVoices) == 0 {
		return []speechVoiceJSON{}
	}
	out := make([]speechVoiceJSON, 0, len(m.SpeechVoices))
	for _, v := range m.SpeechVoices {
		item := speechVoiceJSON{
			Object: "audio.voice",
			ID:     v.ID,
			Name:   v.Name,
		}
		if v.Description != "" {
			item.Description = v.Description
		}
		if v.Group != "" {
			item.Group = v.Group
		}
		out = append(out, item)
	}
	return out
}

func speechVoicesFromInworldListed(in []upstream.InworldListedVoice) []speechVoiceJSON {
	out := make([]speechVoiceJSON, 0, len(in))
	for _, v := range in {
		item := speechVoiceJSON{
			Object: "audio.voice",
			ID:     strings.TrimSpace(v.VoiceID),
			Name:   strings.TrimSpace(v.DisplayName),
		}
		if item.Name == "" {
			item.Name = item.ID
		}
		if d := strings.TrimSpace(v.Description); d != "" {
			item.Description = d
		}
		out = append(out, item)
	}
	return out
}
