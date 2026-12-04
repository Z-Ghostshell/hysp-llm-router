package videotask

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Memory is an in-process Store for tests and for running the tracker without Postgres.
type Memory struct {
	mu    sync.Mutex
	next  int64
	byID  map[int64]Task
	order []int64
}

func NewMemory() *Memory {
	return &Memory{byID: map[int64]Task{}}
}

func (m *Memory) InsertIgnore(_ context.Context, tasks []Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, existing := range m.byID {
		seen[existing.ProviderID+"\x00"+existing.TaskID] = true
	}
	for _, task := range tasks {
		key := task.ProviderID + "\x00" + task.TaskID
		if seen[key] || task.TaskID == "" {
			continue
		}
		seen[key] = true
		m.next++
		task.ID = m.next
		m.byID[task.ID] = task
		m.order = append(m.order, task.ID)
	}
	return nil
}

func (m *Memory) ClaimDue(_ context.Context, now time.Time, limit int, leaseUntil time.Time) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		return nil, nil
	}
	var due []Task
	for _, id := range m.order {
		task := m.byID[id]
		if !IsOpen(task.Status) || task.NextPollAt.After(now) {
			continue
		}
		due = append(due, task)
	}
	sort.Slice(due, func(i, j int) bool { return due[i].NextPollAt.Before(due[j].NextPollAt) })
	if len(due) > limit {
		due = due[:limit]
	}
	out := make([]Task, len(due))
	for i, task := range due {
		task.NextPollAt = leaseUntil
		m.byID[task.ID] = task
		out[i] = task
	}
	return out, nil
}

func (m *Memory) Save(_ context.Context, tasks []Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, task := range tasks {
		cur, ok := m.byID[task.ID]
		if !ok || !IsOpen(cur.Status) {
			continue
		}
		m.byID[task.ID] = task
	}
	return nil
}

func (m *Memory) MarkCancelled(_ context.Context, providerID, taskID string, at time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, task := range m.byID {
		if task.TaskID != taskID || !IsOpen(task.Status) {
			continue
		}
		if providerID != "" && task.ProviderID != providerID {
			continue
		}
		m.byID[id] = CancelStamp(task, at)
		n++
	}
	return n, nil
}

func (m *Memory) List(_ context.Context, f ListFilter) (ListPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var matched []Task
	for _, id := range m.order {
		task := m.byID[id]
		if !liveMatch(task, f) || !windowMatch(task, f) || !statusMatch(task, f) {
			continue
		}
		matched = append(matched, task)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].ID > matched[j].ID
		}
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})
	total := int64(len(matched))
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > len(matched) {
		offset = len(matched)
	}
	matched = matched[offset:]
	if len(matched) > limit {
		matched = matched[:limit]
	}
	if matched == nil {
		matched = []Task{}
	}
	return ListPage{Tasks: matched, Total: total}, nil
}

func (m *Memory) Summary(_ context.Context, f ListFilter, groupBy string) (Summary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := make([]Task, 0, len(m.byID))
	for _, task := range m.byID {
		tasks = append(tasks, task)
	}
	return summarize(tasks, f, groupBy, time.Now()), nil
}

func (m *Memory) OpenCount(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, task := range m.byID {
		if IsOpen(task.Status) {
			n++
		}
	}
	return n, nil
}

func (m *Memory) Get(providerID, taskID string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, task := range m.byID {
		if task.ProviderID == providerID && task.TaskID == taskID {
			return task, true
		}
	}
	return Task{}, false
}
