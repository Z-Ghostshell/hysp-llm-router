package api

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// handleOCR serves POST /v1/ocr — transparent proxy to Azure Mistral Document AI OCR.
func (s *Server) handleOCR(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteOCR(ctx, body, affinityKey)
	if err != nil {
		s.log.Warn("route ocr", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
