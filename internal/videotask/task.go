package videotask

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	StatusQueueing   = "Queueing"
	StatusProcessing = "Processing"
	StatusSuccess    = "Success"
	StatusFail       = "Fail"
	StatusCancelled  = "Cancelled"
	StatusLost       = "Lost"

	TimingUpstream = "upstream"
	TimingObserved = "observed"
)

// Task is one MiniMax H3 video generation tracked from create until a terminal status.
type Task struct {
	ID            int64  `json:"id"`
	RequestID     string `json:"request_id,omitempty"`
	TaskID        string `json:"task_id"`
	ProviderID    string `json:"provider_id"`
	ProviderKind  string `json:"provider_kind,omitempty"`
	LogicalModel  string `json:"logical_model,omitempty"`
	UpstreamModel string `json:"upstream_model,omitempty"`
	AccountID     string `json:"account_id,omitempty"`
	APIKeyID      int64  `json:"api_key_id,omitempty"`

	Mode          string `json:"mode,omitempty"`
	Resolution    string `json:"resolution,omitempty"`
	Quality       string `json:"quality,omitempty"`
	DurationS     int64  `json:"duration_s,omitempty"`
	Ratio         string `json:"ratio,omitempty"`
	PromptChars   int    `json:"prompt_chars,omitempty"`
	RefImageCount int    `json:"ref_image_count,omitempty"`
	RefVideoCount int    `json:"ref_video_count,omitempty"`
	RefAudioCount int    `json:"ref_audio_count,omitempty"`
	HasFirstFrame bool   `json:"has_first_frame,omitempty"`
	HasLastFrame  bool   `json:"has_last_frame,omitempty"`

	CreatedAt          time.Time `json:"created_at"`
	CreateMs           int64     `json:"create_ms,omitempty"`
	CreateRetries      int       `json:"create_retries,omitempty"`
	RouterQueueWaitMs  int64     `json:"router_queue_wait_ms,omitempty"`
	UpstreamHeadersMs  int64     `json:"upstream_headers_ms,omitempty"`
	QueueAheadAtSubmit *int      `json:"queue_ahead_at_submit,omitempty"`

	Status               string     `json:"status"`
	UpstreamEnqueuedAt   *time.Time `json:"upstream_enqueued_at,omitempty"`
	UpstreamStartedAt    *time.Time `json:"upstream_started_at,omitempty"`
	UpstreamFinishedAt   *time.Time `json:"upstream_finished_at,omitempty"`
	ObservedProcessingAt *time.Time `json:"observed_processing_at,omitempty"`
	ObservedTerminalAt   *time.Time `json:"observed_terminal_at,omitempty"`

	QueueWaitMs  *int64 `json:"queue_wait_ms,omitempty"`
	RunMs        *int64 `json:"run_ms,omitempty"`
	E2EMs        *int64 `json:"e2e_ms,omitempty"`
	TimingSource string `json:"timing_source,omitempty"`

	FileID        string          `json:"file_id,omitempty"`
	VideoWidth    *int            `json:"video_width,omitempty"`
	VideoHeight   *int            `json:"video_height,omitempty"`
	OutputFrames  *int            `json:"output_frames,omitempty"`
	OutputSeconds *float64        `json:"output_seconds,omitempty"`
	GPUExecMs     *int64          `json:"gpu_exec_ms,omitempty"`
	PrepareMs     *int64          `json:"prepare_ms,omitempty"`
	ColdStart     *bool           `json:"cold_start,omitempty"`
	PeakVRAM      json.RawMessage `json:"peak_vram,omitempty"`
	ErrorMessage  string          `json:"error_message,omitempty"`
	MetricsJSON   json.RawMessage `json:"metrics_json,omitempty"`

	NextPollAt   time.Time  `json:"next_poll_at,omitempty"`
	LastPolledAt *time.Time `json:"last_polled_at,omitempty"`
	PollCount    int        `json:"poll_count"`
	PollErrors   int        `json:"poll_errors"`
}

// Snap is one upstream view of a task, from the batch or single query.
type Snap struct {
	Found         bool
	Status        string
	EnqueuedAt    *time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	FileID        string
	VideoWidth    *int
	VideoHeight   *int
	ErrorMessage  string
	MetricsJSON   json.RawMessage
	OutputFrames  *int
	OutputSeconds *float64
	GPUExecMs     *int64
	PrepareMs     *int64
	ColdStart     *bool
	PeakVRAM      json.RawMessage
}

func IsOpen(status string) bool {
	return status == StatusQueueing || status == StatusProcessing
}

func IsTerminal(status string) bool {
	switch status {
	case StatusSuccess, StatusFail, StatusCancelled, StatusLost:
		return true
	default:
		return false
	}
}

// ApplySnap folds one upstream observation into task. interval is the delay until the next poll
// when the task is still open. It reports whether this call is the transition into a terminal status.
func ApplySnap(task Task, snap Snap, now time.Time, interval time.Duration) (Task, bool) {
	task.PollCount++
	task.PollErrors = 0
	task.LastPolledAt = &now
	if snap.EnqueuedAt != nil {
		task.UpstreamEnqueuedAt = snap.EnqueuedAt
	}
	if snap.StartedAt != nil {
		task.UpstreamStartedAt = snap.StartedAt
	}
	if snap.FinishedAt != nil {
		task.UpstreamFinishedAt = snap.FinishedAt
	}
	copyMetrics(&task, snap)

	status := strings.TrimSpace(snap.Status)
	if status == "" {
		status = task.Status
	}
	wasOpen := IsOpen(task.Status)
	if status == StatusProcessing && task.ObservedProcessingAt == nil {
		t := now
		task.ObservedProcessingAt = &t
	}
	task.Status = status
	if !IsTerminal(status) {
		task.NextPollAt = now.Add(interval)
		return task, false
	}
	if !wasOpen && IsTerminal(task.Status) {
		return task, false
	}
	fillTiming(&task, now)
	return task, wasOpen
}

// MarkLost closes a task the tracker can no longer follow.
func MarkLost(task Task, now time.Time, reason string) Task {
	task.PollCount++
	task.PollErrors = 0
	task.LastPolledAt = &now
	task.Status = StatusLost
	if task.ErrorMessage == "" {
		task.ErrorMessage = reason
	}
	fillTiming(&task, now)
	return task
}

// Backoff keeps the task open and pushes the next poll out after a failed query.
func Backoff(task Task, now time.Time, interval, cap time.Duration) Task {
	task.PollCount++
	task.PollErrors++
	task.LastPolledAt = &now
	shift := interval
	for i := 1; i < task.PollErrors; i++ {
		if shift >= cap/2 {
			shift = cap
			break
		}
		shift *= 2
	}
	if shift > cap {
		shift = cap
	}
	task.NextPollAt = now.Add(shift)
	return task
}

// DeferPoll puts an open task back on the schedule without counting a poll.
func DeferPoll(task Task, now time.Time, interval time.Duration) Task {
	task.NextPollAt = now.Add(interval)
	return task
}

func fillTiming(task *Task, now time.Time) {
	if task.ObservedTerminalAt == nil {
		t := now
		task.ObservedTerminalAt = &t
	}
	if task.UpstreamEnqueuedAt != nil && task.UpstreamStartedAt != nil && task.UpstreamFinishedAt != nil {
		task.TimingSource = TimingUpstream
		qw := nonNegMs(task.UpstreamStartedAt.Sub(*task.UpstreamEnqueuedAt))
		run := nonNegMs(task.UpstreamFinishedAt.Sub(*task.UpstreamStartedAt))
		e2e := task.CreateMs + nonNegMs(task.UpstreamFinishedAt.Sub(*task.UpstreamEnqueuedAt))
		task.QueueWaitMs = &qw
		task.RunMs = &run
		task.E2EMs = &e2e
		return
	}
	task.TimingSource = TimingObserved
	if task.ObservedProcessingAt != nil {
		qw := nonNegMs(task.ObservedProcessingAt.Sub(task.CreatedAt))
		run := nonNegMs(now.Sub(*task.ObservedProcessingAt))
		task.QueueWaitMs = &qw
		task.RunMs = &run
	}
	e2e := task.CreateMs + nonNegMs(now.Sub(task.CreatedAt))
	task.E2EMs = &e2e
}

func copyMetrics(task *Task, snap Snap) {
	if snap.FileID != "" {
		task.FileID = snap.FileID
	}
	if snap.VideoWidth != nil {
		task.VideoWidth = snap.VideoWidth
	}
	if snap.VideoHeight != nil {
		task.VideoHeight = snap.VideoHeight
	}
	if snap.ErrorMessage != "" {
		task.ErrorMessage = snap.ErrorMessage
	}
	if len(snap.MetricsJSON) > 0 {
		task.MetricsJSON = snap.MetricsJSON
	}
	if snap.OutputFrames != nil {
		task.OutputFrames = snap.OutputFrames
	}
	if snap.OutputSeconds != nil {
		task.OutputSeconds = snap.OutputSeconds
	}
	if snap.GPUExecMs != nil {
		task.GPUExecMs = snap.GPUExecMs
	}
	if snap.PrepareMs != nil {
		task.PrepareMs = snap.PrepareMs
	}
	if snap.ColdStart != nil {
		task.ColdStart = snap.ColdStart
	}
	if len(snap.PeakVRAM) > 0 {
		task.PeakVRAM = snap.PeakVRAM
	}
}

func nonNegMs(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms < 0 {
		return 0
	}
	return ms
}

// CancelStamp marks a task cancelled at at. Queue and run split only when processing was observed.
func CancelStamp(task Task, at time.Time) Task {
	task.Status = StatusCancelled
	task.ObservedTerminalAt = &at
	task.TimingSource = TimingObserved
	if task.ObservedProcessingAt != nil {
		qw := nonNegMs(task.ObservedProcessingAt.Sub(task.CreatedAt))
		run := nonNegMs(at.Sub(*task.ObservedProcessingAt))
		task.QueueWaitMs = &qw
		task.RunMs = &run
	}
	e2e := task.CreateMs + nonNegMs(at.Sub(task.CreatedAt))
	task.E2EMs = &e2e
	return task
}
