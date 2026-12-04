package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
)

const minimaxCreateRetries = 6

var minimaxCreateRetryWait = 2 * time.Second

func publicOrigin(r *http.Request) string {
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if proto == "" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	return strings.TrimRight(proto+"://"+host, "/")
}

func rewriteMiniMaxContentURL(body []byte, origin string) []byte {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	fileID, _ := root["file_id"].(string)
	content, _ := root["content"].(map[string]any)
	if content == nil {
		return body
	}
	if fileID == "" {
		if u, ok := content["url"].(string); ok {
			if i := strings.LastIndex(u, "/v2/files/"); i >= 0 {
				fileID = strings.Trim(u[i+len("/v2/files/"):], "/")
			}
		}
	}
	if fileID == "" || origin == "" {
		return body
	}
	content["url"] = origin + "/v2/files/" + fileID
	root["content"] = content
	out, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return out
}

func (s *Server) handleMiniMaxVideoCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	meta := parseMiniMaxCreateMeta(body)
	logical, raw, err := s.engine.PrepareMiniMaxBody(body)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()

	var resp *http.Response
	retries := 0
	for attempt := 0; attempt < minimaxCreateRetries; attempt++ {
		if ctx.Err() != nil {
			s.jsonError(w, http.StatusGatewayTimeout, "upstream timeout")
			return
		}
		resp, err = s.engine.RouteMiniMax(ctx, logical, http.MethodPost, "v2/video_generation", raw, affinityKey)
		if err != nil {
			s.log.Warn("route minimax create", "error", err)
			s.writeRouteError(w, err)
			return
		}
		if resp.StatusCode != http.StatusTooManyRequests || attempt == minimaxCreateRetries-1 {
			retries = attempt
			break
		}
		upstream.DrainBody(resp)
		select {
		case <-ctx.Done():
			s.jsonError(w, http.StatusGatewayTimeout, "upstream timeout")
			return
		case <-time.After(minimaxCreateRetryWait):
		}
	}
	defer func() { _ = resp.Body.Close() }()
	upBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		s.submitMiniMaxVideoUsage(r, logical, meta, miniMaxCreateResult{}, retries, resp.Header.Get(router.HeaderRouteAffinity), http.StatusBadGateway, start)
		s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
		return
	}
	result := parseMiniMaxCreateResult(upBody)
	s.submitMiniMaxVideoUsage(r, logical, meta, result, retries, resp.Header.Get(router.HeaderRouteAffinity), resp.StatusCode, start)
	if miniMaxCreateSuccess(resp.StatusCode, result.BaseStatus) {
		s.registerMiniMaxTask(r, resp, logical, meta, result, retries, start)
	}
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(upBody)
}

type miniMaxCreateMeta struct {
	Duration      int64
	Resolution    string
	Quality       string
	Mode          string
	Ratio         string
	PromptChars   int
	RefImageCount int
	RefVideoCount int
	RefAudioCount int
	HasFirst      bool
	HasLast       bool
}

func parseMiniMaxCreateMeta(body []byte) miniMaxCreateMeta {
	meta := miniMaxCreateMeta{Duration: 5, Quality: "turbo", Mode: "t2v"}
	var req struct {
		Duration   *int   `json:"duration"`
		Resolution string `json:"resolution"`
		Quality    string `json:"quality"`
		Ratio      string `json:"ratio"`
		Content    []struct {
			Type string `json:"type"`
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return meta
	}
	if req.Duration != nil && *req.Duration > 0 {
		meta.Duration = int64(*req.Duration)
	}
	meta.Resolution = strings.TrimSpace(req.Resolution)
	meta.Ratio = strings.TrimSpace(req.Ratio)
	if q := strings.TrimSpace(req.Quality); q != "" {
		meta.Quality = q
	}
	hasRef, hasFrame := false, false
	for _, part := range req.Content {
		role := strings.ToLower(strings.TrimSpace(part.Role))
		typ := strings.ToLower(strings.TrimSpace(part.Type))
		if typ == "text" {
			meta.PromptChars += len(strings.TrimSpace(part.Text))
		}
		switch {
		case role == "reference_image":
			hasRef = true
			meta.RefImageCount++
		case role == "reference_video":
			hasRef = true
			meta.RefVideoCount++
		case role == "reference_audio":
			hasRef = true
			meta.RefAudioCount++
		case strings.HasPrefix(role, "reference_"):
			hasRef = true
		case role == "first_frame":
			hasFrame = true
			meta.HasFirst = true
		case role == "last_frame":
			hasFrame = true
			meta.HasLast = true
		case role == "" && (typ == "image_url" || typ == "image"):
			hasFrame = true
			meta.HasFirst = true
		}
	}
	switch {
	case hasRef:
		meta.Mode = "r2va"
	case hasFrame:
		meta.Mode = "i2va"
	}
	return meta
}

type miniMaxCreateResult struct {
	TaskID     string
	BaseStatus *int
	BaseMsg    string
	QueueAhead *int
}

func parseMiniMaxCreateResult(body []byte) miniMaxCreateResult {
	var root struct {
		TaskID     string `json:"task_id"`
		QueueAhead *int   `json:"queue_ahead"`
		BaseResp   struct {
			StatusCode *int   `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(body, &root); err != nil {
		return miniMaxCreateResult{}
	}
	return miniMaxCreateResult{
		TaskID:     strings.TrimSpace(root.TaskID),
		BaseStatus: root.BaseResp.StatusCode,
		BaseMsg:    strings.TrimSpace(root.BaseResp.StatusMsg),
		QueueAhead: root.QueueAhead,
	}
}

func miniMaxCreateSuccess(statusCode int, baseStatus *int) bool {
	return statusCode >= 200 && statusCode < 300 && baseStatus != nil && *baseStatus == 0
}

func miniMaxUsageMeta(meta miniMaxCreateMeta, result miniMaxCreateResult, retries int, provider string) map[string]any {
	out := map[string]any{
		"api":             "minimax_v2",
		"task_id":         result.TaskID,
		"mode":            meta.Mode,
		"resolution":      meta.Resolution,
		"quality":         meta.Quality,
		"duration":        meta.Duration,
		"ratio":           meta.Ratio,
		"prompt_chars":    meta.PromptChars,
		"ref_image_count": meta.RefImageCount,
		"ref_video_count": meta.RefVideoCount,
		"ref_audio_count": meta.RefAudioCount,
		"has_first_frame": meta.HasFirst,
		"has_last_frame":  meta.HasLast,
		"create_retries":  retries,
		"base_status_msg": result.BaseMsg,
		"provider":        provider,
	}
	if result.QueueAhead != nil {
		out["queue_ahead"] = *result.QueueAhead
	}
	if result.BaseStatus != nil {
		out["base_status_code"] = *result.BaseStatus
	}
	return out
}

func (s *Server) submitMiniMaxVideoUsage(r *http.Request, logical string, meta miniMaxCreateMeta, result miniMaxCreateResult, retries int, provider string, statusCode int, start time.Time) {
	sec := meta.Duration
	s.submitVideoUsage(r, videoUsageInput{
		LogicalModel: logical,
		Seconds:      &sec,
		StatusCode:   statusCode,
		Success:      miniMaxCreateSuccess(statusCode, result.BaseStatus),
		Start:        start,
		Meta:         miniMaxUsageMeta(meta, result, retries, provider),
	})
}

func (s *Server) registerMiniMaxTask(r *http.Request, resp *http.Response, logical string, meta miniMaxCreateMeta, result miniMaxCreateResult, retries int, start time.Time) {
	if s == nil || s.videoTasks == nil || result.TaskID == "" {
		return
	}
	provider := ""
	if resp != nil {
		provider = strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity))
	}
	task := videotask.Task{
		TaskID:             result.TaskID,
		ProviderID:         provider,
		LogicalModel:       logical,
		Mode:               meta.Mode,
		Resolution:         meta.Resolution,
		Quality:            meta.Quality,
		DurationS:          meta.Duration,
		Ratio:              meta.Ratio,
		PromptChars:        meta.PromptChars,
		RefImageCount:      meta.RefImageCount,
		RefVideoCount:      meta.RefVideoCount,
		RefAudioCount:      meta.RefAudioCount,
		HasFirstFrame:      meta.HasFirst,
		HasLastFrame:       meta.HasLast,
		CreatedAt:          start,
		CreateMs:           time.Since(start).Milliseconds(),
		CreateRetries:      retries,
		QueueAheadAtSubmit: result.QueueAhead,
		Status:             videotask.StatusQueueing,
	}
	if rl := router.RouteLogFrom(r.Context()); rl != nil {
		task.RequestID = rl.RequestID
		task.ProviderKind = rl.ProviderKind
		task.UpstreamModel = rl.UpstreamModel
		task.RouterQueueWaitMs = rl.QueueWaitMs
		task.UpstreamHeadersMs = rl.UpstreamHeadersMs
		if task.ProviderID == "" {
			task.ProviderID = rl.ProviderID
		}
	}
	s.videoTasks.Register(task)
}

func (s *Server) handleMiniMaxVideoQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		s.jsonError(w, http.StatusBadRequest, "missing task_id")
		return
	}
	logical := strings.TrimSpace(r.URL.Query().Get("model"))
	if logical == "" {
		var err error
		logical, err = s.engine.UniqueMiniMaxModel()
		if err != nil {
			s.jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	resp, err := s.engine.RouteMiniMax(ctx, logical, http.MethodGet, "v2/query/video_generation/"+taskID, nil, affinityKey)
	if err != nil {
		s.log.Warn("route minimax query", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	upBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
		return
	}
	copyHeader(w.Header(), resp.Header)
	w.Header().Del("Content-Length")
	w.Header().Del("Content-Encoding")
	if resp.StatusCode == http.StatusOK && bytes.Contains(upBody, []byte(`"url"`)) {
		upBody = rewriteMiniMaxContentURL(upBody, publicOrigin(r))
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(upBody)
}

func (s *Server) handleMiniMaxVideoDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		s.jsonError(w, http.StatusBadRequest, "missing task_id")
		return
	}
	logical := strings.TrimSpace(r.URL.Query().Get("model"))
	if logical == "" {
		var err error
		logical, err = s.engine.UniqueMiniMaxModel()
		if err != nil {
			s.jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	resp, err := s.engine.RouteMiniMax(ctx, logical, http.MethodDelete, "v2/video_generation/"+taskID, nil, affinityKey)
	if err != nil {
		s.log.Warn("route minimax delete", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && s.videoTasks != nil {
		s.videoTasks.MarkCancelled(strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)), taskID)
	}
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleMiniMaxVideoFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	fileID := strings.TrimSpace(r.PathValue("file_id"))
	if fileID == "" {
		s.jsonError(w, http.StatusBadRequest, "missing file_id")
		return
	}
	logical := strings.TrimSpace(r.URL.Query().Get("model"))
	if logical == "" {
		var err error
		logical, err = s.engine.UniqueMiniMaxModel()
		if err != nil {
			s.jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	resp, err := s.engine.RouteMiniMax(ctx, logical, http.MethodGet, "v2/files/"+fileID, nil, affinityKey)
	if err != nil {
		s.log.Warn("route minimax file", "error", err)
		s.writeRouteError(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
