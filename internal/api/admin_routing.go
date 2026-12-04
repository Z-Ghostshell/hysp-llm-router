package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func (s *Server) handleAdminRoutingList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.engine == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "router engine unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ephemeral": true,
		"note":      "pins are in-process only; a restart returns each model to its YAML default",
		"models":    s.engine.RoutingSnapshot(),
	})
}

type routingPinBody struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
}

func (s *Server) handleAdminRoutingPut(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.engine == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "router engine unavailable")
		return
	}
	model := strings.TrimSpace(r.PathValue("model"))
	if model == "" {
		s.jsonError(w, http.StatusBadRequest, "missing model")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var body routingPinBody
	if err := json.Unmarshal(raw, &body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.engine.SetPin(model, body.Provider, body.Kind); err != nil {
		s.writeRoutingErr(w, err)
		return
	}
	s.writeRoutingModel(w, model)
}

func (s *Server) handleAdminRoutingDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.engine == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "router engine unavailable")
		return
	}
	model := strings.TrimSpace(r.PathValue("model"))
	if model == "" {
		s.jsonError(w, http.StatusBadRequest, "missing model")
		return
	}
	if err := s.engine.ClearPin(model); err != nil {
		s.writeRoutingErr(w, err)
		return
	}
	s.writeRoutingModel(w, model)
}

func (s *Server) writeRoutingErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, router.ErrUnknownModel):
		s.jsonError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, router.ErrPinNotCandidate), errors.Is(err, router.ErrNotPinStrategy):
		s.jsonError(w, http.StatusBadRequest, err.Error())
	default:
		s.jsonError(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) writeRoutingModel(w http.ResponseWriter, model string) {
	var found *router.RoutingRow
	for _, row := range s.engine.RoutingSnapshot() {
		if row.Model == model {
			cp := row
			found = &cp
			break
		}
	}
	if found == nil {
		// Single-account model with no pin: still acknowledge the clear.
		mrOK := false
		if _, ok := s.idx.Models[model]; ok {
			mrOK = true
		}
		if _, ok := s.idx.EmbeddingModels[model]; ok {
			mrOK = true
		}
		if !mrOK {
			s.jsonError(w, http.StatusNotFound, "unknown model "+model)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"model": model, "pinned": false})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(found)
}
