package videotask

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var videoDurationBuckets = []float64{5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200, 14400}

var (
	queueWaitSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "hysp_llm_router_video_queue_wait_seconds",
		Help:    "MiniMax H3 time spent Queueing before the GPU worker starts.",
		Buckets: videoDurationBuckets,
	}, []string{"model", "provider", "mode", "quality", "status"})
	runSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "hysp_llm_router_video_run_seconds",
		Help:    "MiniMax H3 time from worker start to a terminal status.",
		Buckets: videoDurationBuckets,
	}, []string{"model", "provider", "mode", "quality", "status"})
	e2eSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "hysp_llm_router_video_e2e_seconds",
		Help:    "MiniMax H3 create request plus upstream queue and execution.",
		Buckets: videoDurationBuckets,
	}, []string{"model", "provider", "mode", "quality", "status"})
	terminalTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "hysp_llm_router_video_tasks_terminal_total",
		Help: "MiniMax H3 tasks that reached a terminal status.",
	}, []string{"status"})
	tasksTracked = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "hysp_llm_router_video_tasks_tracked",
		Help: "MiniMax H3 tasks still Queueing or Processing.",
	})
	pollsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "hysp_llm_router_video_task_polls_total",
		Help: "Upstream task polls issued by the video task tracker.",
	}, []string{"mode", "result"})
	tasksDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "hysp_llm_router_video_tasks_dropped_total",
		Help: "Video tasks dropped because the register channel was full.",
	})
)

func observeTerminal(task Task) {
	labels := prometheus.Labels{
		"model":    task.LogicalModel,
		"provider": task.ProviderID,
		"mode":     task.Mode,
		"quality":  task.Quality,
		"status":   task.Status,
	}
	if task.QueueWaitMs != nil {
		queueWaitSeconds.With(labels).Observe(float64(*task.QueueWaitMs) / 1000)
	}
	if task.RunMs != nil {
		runSeconds.With(labels).Observe(float64(*task.RunMs) / 1000)
	}
	if task.E2EMs != nil {
		e2eSeconds.With(labels).Observe(float64(*task.E2EMs) / 1000)
	}
	terminalTotal.WithLabelValues(task.Status).Inc()
}
