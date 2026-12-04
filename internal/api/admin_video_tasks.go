package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
)

var (
	errBadLimit  = errors.New("limit must be a positive integer")
	errBadOffset = errors.New("offset must be a non-negative integer")
	errBadStatus = errors.New("status must be Queueing, Processing, Success, Fail, Cancelled, or Lost")
)

func (s *Server) handleVideoTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.videoTasks == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "video task tracking disabled")
		return
	}
	f, err := parseVideoTaskFilter(r)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := s.videoTasks.List(r.Context(), f)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

func (s *Server) handleVideoTaskSummary(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.videoTasks == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "video task tracking disabled")
		return
	}
	f, err := parseVideoTaskFilter(r)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	groupBy := strings.TrimSpace(r.URL.Query().Get("group_by"))
	if !videotask.ValidGroupBy(groupBy) {
		s.jsonError(w, http.StatusBadRequest, "group_by must be model, mode, resolution, or quality")
		return
	}
	sum, err := s.videoTasks.Summary(r.Context(), f, groupBy)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sum)
}

func parseVideoTaskFilter(r *http.Request) (videotask.ListFilter, error) {
	q := r.URL.Query()
	from, to, err := usage.ParseTimeRange(q.Get("from"), q.Get("to"), time.Now().UTC())
	if err != nil {
		return videotask.ListFilter{}, err
	}
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return videotask.ListFilter{}, errBadLimit
		}
		if n > 200 {
			n = 200
		}
		limit = n
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return videotask.ListFilter{}, errBadOffset
		}
		offset = n
	}
	status := strings.TrimSpace(q.Get("status"))
	if status != "" && !validVideoStatus(status) {
		return videotask.ListFilter{}, errBadStatus
	}
	model := strings.TrimSpace(q.Get("model"))
	if model == "" {
		model = strings.TrimSpace(q.Get("logical_model"))
	}
	provider := strings.TrimSpace(q.Get("provider"))
	if provider == "" {
		provider = strings.TrimSpace(q.Get("provider_id"))
	}
	return videotask.ListFilter{
		From:      from,
		To:        to,
		Model:     model,
		Provider:  provider,
		Status:    status,
		Mode:      strings.TrimSpace(q.Get("mode")),
		AccountID: strings.TrimSpace(q.Get("account_id")),
		Limit:     limit,
		Offset:    offset,
	}, nil
}

func validVideoStatus(s string) bool {
	switch s {
	case videotask.StatusQueueing, videotask.StatusProcessing, videotask.StatusSuccess, videotask.StatusFail, videotask.StatusCancelled, videotask.StatusLost:
		return true
	default:
		return false
	}
}
