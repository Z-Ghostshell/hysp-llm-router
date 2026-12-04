package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/alerts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

// handleAdminAlerts returns what is firing now plus recent transitions. The two
// are served together because the question is almost always "is anything wrong,
// and has it been flapping".
func (s *Server) handleAdminAlerts(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	state := s.alerts.State()
	if state.InstanceID == "" {
		state.InstanceID = s.cfg.InstanceID("")
	}
	out := map[string]any{
		"enabled":      state.Enabled,
		"instance_id":  state.InstanceID,
		"interval":     state.Interval,
		"evaluated_at": nil,
		"firing":       state.Firing,
		"rules":        ruleCatalogJSON(),
	}
	if !state.EvaluatedAt.IsZero() {
		out["evaluated_at"] = state.EvaluatedAt.Format(time.RFC3339)
	}

	events, err := s.alertHistory(r)
	switch {
	case errors.Is(err, alerts.ErrHistoryUnavailable):
		out["history_available"] = false
		out["history"] = []alerts.Event{}
	case err != nil:
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	default:
		out["history_available"] = true
		out["history"] = events
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// alertHistory reads recent transitions, honouring the same range parameters as
// the usage and quota timeseries so the dashboard can reuse its range picker.
func (s *Server) alertHistory(r *http.Request) ([]alerts.Event, error) {
	// Parameters are validated before the store is consulted, so a typo is
	// reported the same way whether or not history happens to be available.
	q := r.URL.Query()
	from, to, err := usage.ParseTimeRange(q.Get("from"), q.Get("to"), time.Now().UTC())
	if err != nil {
		return nil, err
	}
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return nil, errors.New("limit must be a positive integer")
		}
	}
	store := s.alerts.Store()
	if store == nil {
		return nil, alerts.ErrHistoryUnavailable
	}
	return store.QueryEvents(r.Context(), alerts.EventFilters{
		From:       from,
		To:         to,
		RuleID:     q.Get("rule_id"),
		Subject:    q.Get("subject"),
		InstanceID: q.Get("instance_id"),
		Limit:      limit,
	})
}

// ruleCatalogJSON exposes the fixed catalog so a UI can explain an alert without
// hardcoding the rules, and so an operator can see what is watched at all.
func ruleCatalogJSON() []map[string]any {
	cat := alerts.Catalog()
	out := make([]map[string]any, 0, len(cat))
	for _, r := range cat {
		out = append(out, map[string]any{
			"id":           r.ID,
			"severity":     r.Severity,
			"subject_kind": r.SubjectKind,
			"for_seconds":  r.ForSeconds(),
			"description":  r.Description,
		})
	}
	return out
}
