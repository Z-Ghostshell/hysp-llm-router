package videotask

import (
	"encoding/json"
	"strings"
	"time"
)

// BatchView is a parsed POST /v1/tasks/query body.
type BatchView struct {
	ByID    map[string]Snap
	Missing map[string]bool
}

func ParseBatch(body []byte) (BatchView, error) {
	var raw struct {
		Tasks   []json.RawMessage `json:"tasks"`
		Missing []string          `json:"missing"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return BatchView{}, err
	}
	out := BatchView{ByID: map[string]Snap{}, Missing: map[string]bool{}}
	for _, id := range raw.Missing {
		id = strings.TrimSpace(id)
		if id != "" {
			out.Missing[id] = true
		}
	}
	for _, item := range raw.Tasks {
		snap, id, err := parseTaskJSON(item)
		if err != nil || id == "" {
			continue
		}
		snap.Found = true
		out.ByID[id] = snap
	}
	return out, nil
}

// ParseQuery parses a single GET /v2/query/video_generation response.
func ParseQuery(body []byte) (Snap, error) {
	snap, _, err := parseTaskJSON(body)
	if err != nil {
		return Snap{}, err
	}
	snap.Found = true
	return snap, nil
}

func parseTaskJSON(body []byte) (Snap, string, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return Snap{}, "", err
	}
	snap := Snap{Status: stringField(root, "status")}
	id := stringField(root, "task_id")
	snap.EnqueuedAt = parseTime(stringField(root, "enqueued_at"))
	snap.StartedAt = parseTime(stringField(root, "started_at"))
	snap.FinishedAt = parseTime(stringField(root, "finished_at"))
	snap.FileID = stringField(root, "file_id")
	if n, ok := intField(root, "video_width"); ok {
		snap.VideoWidth = &n
	}
	if n, ok := intField(root, "video_height"); ok {
		snap.VideoHeight = &n
	}
	snap.ErrorMessage = errorField(root["error"])
	if metrics, ok := root["metrics"]; ok && metrics != nil {
		if raw, err := json.Marshal(metrics); err == nil && string(raw) != "null" {
			snap.MetricsJSON = raw
			applyMetrics(&snap, raw)
		}
	}
	return snap, id, nil
}

func applyMetrics(snap *Snap, raw json.RawMessage) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	if f, ok := floatField(m, "elapsed_s"); ok {
		ms := int64(f * 1000)
		snap.GPUExecMs = &ms
	}
	if f, ok := floatField(m, "prepare_s"); ok {
		ms := int64(f * 1000)
		snap.PrepareMs = &ms
	}
	if b, ok := m["cold_start"].(bool); ok {
		snap.ColdStart = &b
	}
	if f, ok := floatField(m, "length"); ok {
		n := int(f)
		snap.OutputFrames = &n
	}
	if f, ok := floatField(m, "seconds"); ok {
		snap.OutputSeconds = &f
	}
	if v, ok := m["peak_vram"]; ok && v != nil {
		if b, err := json.Marshal(v); err == nil {
			snap.PeakVRAM = b
		}
	}
}

func parseTime(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func intField(m map[string]any, key string) (int, bool) {
	f, ok := floatField(m, key)
	if !ok {
		return 0, false
	}
	return int(f), true
}

func floatField(m map[string]any, key string) (float64, bool) {
	switch n := m[key].(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func errorField(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case map[string]any:
		return stringField(t, "message")
	default:
		return ""
	}
}
