package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) quotaSamplingDisabled(w http.ResponseWriter) {
	s.jsonError(w, http.StatusServiceUnavailable, "quota sampling disabled")
}

// handleAdminQuotas returns the live state of every rate-limit window. It reads
// the sampler's in-memory snapshot, so it works with no database.
func (s *Server) handleAdminQuotas(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.quotaStats == nil {
		s.quotaSamplingDisabled(w)
		return
	}
	scope, err := parseQuotaScope(r.URL.Query().Get("scope"))
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	snap := s.quotaStats.Snapshot()
	quotas := snap.Quotas
	if key := strings.TrimSpace(r.URL.Query().Get("quota_key")); key != "" {
		filtered := make([]quotastats.QuotaState, 0, 1)
		for _, q := range quotas {
			if q.QuotaKey == key {
				filtered = append(filtered, q)
			}
		}
		quotas = filtered
	}
	rows := make([]map[string]any, 0, len(quotas))
	for _, q := range quotas {
		rows = append(rows, quotaStateJSON(q, scope, snap.InstanceID))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"at":                    snap.At.UTC().Format(time.RFC3339),
		"instance_id":           snap.InstanceID,
		"interval":              snap.Interval,
		"scope":                 scope,
		"persisted":             snap.Persisted,
		"samples_dropped_total": snap.Dropped,
		"quotas":                rows,
	})
}

// Quota view scopes. The window values a router enforces already include what
// peers reported, so `local` and `fleet` differ in attribution, not in totals.
const (
	scopeLocal = "local"
	scopeFleet = "fleet"
)

func parseQuotaScope(s string) (string, error) {
	switch strings.TrimSpace(strings.ToLower(s)) {
	case "", scopeLocal:
		return scopeLocal, nil
	case scopeFleet:
		return scopeFleet, nil
	default:
		return "", fmt.Errorf("invalid scope %q (want local or fleet)", s)
	}
}

// quotaStateJSON adds the derived utilizations to the raw state so every client
// computes them the same way. With scope=fleet it also attributes the window to
// the instances that spent it, which is the question a shared quota raises:
// whether a full window is this router's traffic or someone else's.
func quotaStateJSON(q quotastats.QuotaState, scope, instanceID string) map[string]any {
	raw, err := json.Marshal(q)
	if err != nil {
		return map[string]any{"quota_key": q.QuotaKey}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"quota_key": q.QuotaKey}
	}
	out["rpm_utilization"] = q.RPMUtilization()
	out["tpm_utilization"] = q.TPMUtilization()
	out["utilization"] = q.Utilization()
	if scope == scopeFleet {
		byInstance := map[string]quotastats.PeerUsage{
			instanceID: {RPM: q.LocalRPMInWindow, TPM: q.LocalTPMInWindow},
		}
		for id, u := range q.Peers {
			byInstance[id] = u
		}
		out["by_instance"] = byInstance
	}
	return out
}

// handleAdminQuotaMeta reports whether history is available and its bounds.
func (s *Server) handleAdminQuotaMeta(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	rec := s.quotaRecorder()
	meta, err := rec.QueryMeta(r.Context())
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := map[string]any{
		"enabled":   meta.Enabled,
		"row_count": meta.RowCount,
		"sampling":  s.quotaStats != nil,
	}
	if meta.Earliest != nil {
		out["earliest"] = meta.Earliest.UTC().Format(time.RFC3339)
	}
	if meta.Latest != nil {
		out["latest"] = meta.Latest.UTC().Format(time.RFC3339)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// handleAdminQuotaTimeseries returns bucketed quota history from Postgres. The
// response shape mirrors GET /v1/admin/usage/timeseries so the dashboard can
// reuse its range picker and chart plumbing.
func (s *Server) handleAdminQuotaTimeseries(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	rec := s.quotaRecorder()
	if rec == nil {
		s.quotaSamplingDisabled(w)
		return
	}
	from, to, err := usage.ParseTimeRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now().UTC())
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	bucket, err := quotastats.ParseBucket(r.URL.Query().Get("bucket"), from, to)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	points, err := rec.QueryTimeseries(r.Context(), quotastats.TimeseriesFilters{
		From:       from,
		To:         to,
		QuotaKey:   strings.TrimSpace(r.URL.Query().Get("quota_key")),
		InstanceID: strings.TrimSpace(r.URL.Query().Get("instance_id")),
	}, bucket)
	if err != nil {
		if errors.Is(err, quotastats.ErrSamplingDisabled) {
			s.quotaSamplingDisabled(w)
			return
		}
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	serialized := make([]map[string]any, 0, len(points))
	for _, p := range points {
		serialized = append(serialized, map[string]any{
			"t":                   p.T.UTC().Format(time.RFC3339),
			"samples":             p.Samples,
			"rpm_limit":           p.RPMLimit,
			"rpm_effective_limit": p.RPMEffectiveLimit,
			"rpm_in_window_avg":   p.RPMInWindowAvg,
			"rpm_in_window_max":   p.RPMInWindowMax,
			"tpm_limit":           p.TPMLimit,
			"tpm_effective_limit": p.TPMEffectiveLimit,
			"tpm_in_window_avg":   p.TPMInWindowAvg,
			"tpm_in_window_max":   p.TPMInWindowMax,
			// The same windows split by who spent them, so a chart can stack this
			// instance's traffic under the rest of the fleet's.
			"local_rpm_in_window_avg": p.LocalRPMAvg,
			"peer_rpm_in_window_avg":  p.PeerRPMAvg,
			"local_tpm_in_window_avg": p.LocalTPMAvg,
			"peer_tpm_in_window_avg":  p.PeerTPMAvg,
			"active_max":              p.ActiveMax,
			"waiting_max":             p.WaitingMax,
			"eta_seconds_max":         p.ETASecondsMax,
			"breaker_open":            p.BreakerOpen,
			"rejected_total":          p.RejectedTotal,
			"rpm_throttled_total":     p.RPMThrottledTotal,
			"tpm_throttled_total":     p.TPMThrottledTotal,
			"queue_abandoned_total":   p.QueueAbandonedTotal,
			"breaker_trips_total":     p.BreakerTripsTotal,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"bucket": bucket,
		"range": map[string]string{
			"from": from.Format(time.RFC3339),
			"to":   to.Format(time.RFC3339),
		},
		"quota_key": strings.TrimSpace(r.URL.Query().Get("quota_key")),
		"points":    serialized,
	})
}

func (s *Server) quotaRecorder() *quotastats.Recorder {
	if s.quotaStats == nil {
		return nil
	}
	return s.quotaStats.Recorder()
}
