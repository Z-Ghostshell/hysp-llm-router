package videotask

import (
	"sort"
	"time"
)

func summarize(tasks []Task, f ListFilter, groupBy string, now time.Time) Summary {
	out := Summary{Counts: map[string]int64{}}
	var queue, run, e2e, gpu []float64
	var coldN, coldYes int64
	grouped := map[string][]Task{}
	var oldest *time.Time
	for _, task := range tasks {
		if !liveMatch(task, f) {
			continue
		}
		if IsOpen(task.Status) {
			out.OpenCount++
		}
		if task.Status == StatusQueueing {
			enqueued := task.CreatedAt
			if task.UpstreamEnqueuedAt != nil {
				enqueued = *task.UpstreamEnqueuedAt
			}
			if oldest == nil || enqueued.Before(*oldest) {
				t := enqueued
				oldest = &t
			}
		}
		if !windowMatch(task, f) || !statusMatch(task, f) {
			continue
		}
		out.Counts[task.Status]++
		if groupBy != "" {
			grouped[groupValue(task, groupBy)] = append(grouped[groupValue(task, groupBy)], task)
		}
		if !IsTerminal(task.Status) {
			continue
		}
		queue = appendDur(queue, task.QueueWaitMs)
		run = appendDur(run, task.RunMs)
		e2e = appendDur(e2e, task.E2EMs)
		gpu = appendDur(gpu, task.GPUExecMs)
		if task.ColdStart != nil {
			coldN++
			if *task.ColdStart {
				coldYes++
			}
		}
	}
	out.QueueWait = durationStats(queue)
	out.Run = durationStats(run)
	out.E2E = durationStats(e2e)
	out.GPUExec = durationStats(gpu)
	out.ColdStartRate = rate(coldYes, coldN)
	if oldest != nil {
		ms := nonNegMs(now.Sub(*oldest))
		out.OldestQueueWaitMs = &ms
	}
	if groupBy != "" {
		keys := make([]string, 0, len(grouped))
		for k := range grouped {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out.Groups = append(out.Groups, summarizeGroup(k, grouped[k]))
		}
	}
	return out
}

func summarizeGroup(key string, tasks []Task) SummaryGroup {
	g := SummaryGroup{Key: key, Counts: map[string]int64{}}
	var queue, run, e2e, gpu []float64
	var coldN, coldYes int64
	for _, task := range tasks {
		g.Counts[task.Status]++
		if !IsTerminal(task.Status) {
			continue
		}
		queue = appendDur(queue, task.QueueWaitMs)
		run = appendDur(run, task.RunMs)
		e2e = appendDur(e2e, task.E2EMs)
		gpu = appendDur(gpu, task.GPUExecMs)
		if task.ColdStart != nil {
			coldN++
			if *task.ColdStart {
				coldYes++
			}
		}
	}
	g.QueueWait = durationStats(queue)
	g.Run = durationStats(run)
	g.E2E = durationStats(e2e)
	g.GPUExec = durationStats(gpu)
	g.ColdStartRate = rate(coldYes, coldN)
	return g
}

func liveMatch(task Task, f ListFilter) bool {
	if f.Model != "" && task.LogicalModel != f.Model {
		return false
	}
	if f.Provider != "" && task.ProviderID != f.Provider {
		return false
	}
	if f.Mode != "" && task.Mode != f.Mode {
		return false
	}
	if f.AccountID != "" && task.AccountID != f.AccountID {
		return false
	}
	return true
}

func windowMatch(task Task, f ListFilter) bool {
	if !f.From.IsZero() && task.CreatedAt.Before(f.From) {
		return false
	}
	if !f.To.IsZero() && !task.CreatedAt.Before(f.To) {
		return false
	}
	return true
}

func statusMatch(task Task, f ListFilter) bool {
	return f.Status == "" || task.Status == f.Status
}

func groupValue(task Task, groupBy string) string {
	switch groupBy {
	case "model":
		return task.LogicalModel
	case "mode":
		return task.Mode
	case "resolution":
		return task.Resolution
	case "quality":
		return task.Quality
	default:
		return ""
	}
}

func ValidGroupBy(s string) bool {
	switch s {
	case "", "model", "mode", "resolution", "quality":
		return true
	default:
		return false
	}
}

func appendDur(dst []float64, v *int64) []float64 {
	if v == nil {
		return dst
	}
	return append(dst, float64(*v))
}

func durationStats(samples []float64) DurationStats {
	out := DurationStats{N: int64(len(samples))}
	if len(samples) == 0 {
		return out
	}
	sort.Float64s(samples)
	var sum float64
	for _, n := range samples {
		sum += n
	}
	avg := sum / float64(len(samples))
	p50 := percentile(samples, 0.50)
	p95 := percentile(samples, 0.95)
	max := samples[len(samples)-1]
	out.Avg = &avg
	out.P50 = &p50
	out.P95 = &p95
	out.Max = &max
	return out
}

// percentile is the continuous percentile used by percentile_cont (rank on [0, n-1]).
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 1 {
		return sorted[0]
	}
	rank := p * float64(len(sorted)-1)
	lo := int(rank)
	hi := lo + 1
	if hi >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	frac := rank - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func rate(yes, n int64) *float64 {
	if n == 0 {
		return nil
	}
	r := float64(yes) / float64(n)
	return &r
}
