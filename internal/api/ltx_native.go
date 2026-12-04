package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// handleLTXNative serves POST /v1/native/ltx/{operation} — transparent proxy to Lightricks LTX (JSON in, vendor response out).
func (s *Server) handleLTXNative(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	suffix := strings.TrimPrefix(r.URL.Path, "/v1/native/ltx/")
	suffix = strings.Trim(suffix, "/")
	if suffix == "" || strings.Contains(suffix, "/") {
		s.jsonError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := router.AllowedLTXNativeSegments[suffix]; !ok {
		s.jsonError(w, http.StatusNotFound, "unknown LTX operation")
		return
	}

	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	fields := parseLTXUsageFields(body)

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	resp, err := s.engine.RouteLTX(ctx, suffix, body, affinityKey)
	if err != nil {
		s.log.Warn("route ltx", "segment", suffix, "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	s.submitVideoUsage(r, videoUsageInput{
		LogicalModel: fields.Model,
		Seconds:      fields.Duration,
		StatusCode:   resp.StatusCode,
		Success:      resp.StatusCode >= 200 && resp.StatusCode < 300,
		Start:        start,
		Meta:         ltxUsageMeta(suffix, fields),
	})
}

type ltxUsageFields struct {
	Model      string
	Duration   *int64
	Resolution string
	FPS        *int
}

func parseLTXUsageFields(body []byte) ltxUsageFields {
	var req struct {
		Model      string `json:"model"`
		Duration   *int   `json:"duration"`
		Resolution string `json:"resolution"`
		FPS        *int   `json:"fps"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return ltxUsageFields{}
	}
	out := ltxUsageFields{
		Model:      strings.TrimSpace(req.Model),
		Resolution: strings.TrimSpace(req.Resolution),
		FPS:        req.FPS,
	}
	if req.Duration != nil && *req.Duration >= 0 {
		v := int64(*req.Duration)
		out.Duration = &v
	}
	return out
}

func ltxUsageMeta(op string, fields ltxUsageFields) map[string]any {
	meta := map[string]any{
		"api":        "ltx_native",
		"op":         op,
		"resolution": fields.Resolution,
	}
	if fields.FPS != nil {
		meta["fps"] = *fields.FPS
	}
	if fields.Duration != nil {
		meta["duration"] = *fields.Duration
	}
	return meta
}
