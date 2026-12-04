package videotask

import (
	"context"
	"time"
)

// ListFilter selects tracked tasks. Zero From/To means no time bound.
// Model, Provider, Mode, and AccountID also apply to the live open-task stats.
// Status and the time window apply only to the completed-task list and duration stats.
type ListFilter struct {
	From      time.Time
	To        time.Time
	Model     string
	Provider  string
	Status    string
	Mode      string
	AccountID string
	Limit     int
	Offset    int
}

// ListPage is one page of tasks plus the unpaged total.
type ListPage struct {
	Tasks []Task `json:"tasks"`
	Total int64  `json:"total"`
}

// DurationStats is a distribution over a millisecond column. N is the number of non-null samples.
type DurationStats struct {
	Avg *float64 `json:"avg_ms,omitempty"`
	P50 *float64 `json:"p50_ms,omitempty"`
	P95 *float64 `json:"p95_ms,omitempty"`
	Max *float64 `json:"max_ms,omitempty"`
	N   int64    `json:"n"`
}

// SummaryGroup is duration stats for one group_by value.
type SummaryGroup struct {
	Key           string           `json:"key"`
	Counts        map[string]int64 `json:"counts"`
	QueueWait     DurationStats    `json:"queue_wait_ms"`
	Run           DurationStats    `json:"run_ms"`
	E2E           DurationStats    `json:"e2e_ms"`
	GPUExec       DurationStats    `json:"gpu_exec_ms"`
	ColdStartRate *float64         `json:"cold_start_rate,omitempty"`
}

// Summary aggregates terminal durations and the live backlog.
type Summary struct {
	Counts            map[string]int64 `json:"counts"`
	QueueWait         DurationStats    `json:"queue_wait_ms"`
	Run               DurationStats    `json:"run_ms"`
	E2E               DurationStats    `json:"e2e_ms"`
	GPUExec           DurationStats    `json:"gpu_exec_ms"`
	ColdStartRate     *float64         `json:"cold_start_rate,omitempty"`
	OpenCount         int64            `json:"open_count"`
	OldestQueueWaitMs *int64           `json:"oldest_queue_wait_ms,omitempty"`
	Groups            []SummaryGroup   `json:"groups,omitempty"`
}

// Store persists tracked video tasks.
type Store interface {
	InsertIgnore(ctx context.Context, tasks []Task) error
	ClaimDue(ctx context.Context, now time.Time, limit int, leaseUntil time.Time) ([]Task, error)
	Save(ctx context.Context, tasks []Task) error
	MarkCancelled(ctx context.Context, providerID, taskID string, at time.Time) (int64, error)
	List(ctx context.Context, f ListFilter) (ListPage, error)
	Summary(ctx context.Context, f ListFilter, groupBy string) (Summary, error)
	OpenCount(ctx context.Context) (int64, error)
}
