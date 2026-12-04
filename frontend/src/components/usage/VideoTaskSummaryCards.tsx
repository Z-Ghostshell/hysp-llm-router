import type { VideoTaskDuration, VideoTaskSummary } from '../../api/client'
import { formatDurationMs, formatPercent } from './usageFormat'

type Props = {
  summary: VideoTaskSummary | null
}

function pair(stats: VideoTaskDuration | undefined): string {
  if (!stats || stats.n === 0 || stats.p50_ms == null) return '—'
  const p95 = stats.p95_ms == null ? '—' : formatDurationMs(stats.p95_ms)
  return `${formatDurationMs(stats.p50_ms)} / ${p95}`
}

function Card({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="text-xs font-medium uppercase tracking-wider text-slate-500">{label}</div>
      <div className="mt-1 text-xl font-semibold tabular-nums text-slate-100">{value}</div>
      {sub ? <div className="mt-0.5 text-xs text-slate-500">{sub}</div> : null}
    </div>
  )
}

export default function VideoTaskSummaryCards({ summary }: Props) {
  const counts = summary?.counts ?? {}
  const success = counts.Success ?? 0
  const fail = counts.Fail ?? 0
  const finished = success + fail
  const successRate = finished > 0 ? success / finished : null
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6">
      <Card label="Queue p50 / p95" value={pair(summary?.queue_wait_ms)} sub="waiting before GPU" />
      <Card label="Run p50 / p95" value={pair(summary?.run_ms)} sub="GPU worker to finish" />
      <Card
        label="End-to-end p95"
        value={formatDurationMs(summary?.e2e_ms?.p95_ms)}
        sub="create plus queue plus run"
      />
      <Card
        label="Success"
        value={successRate == null ? '—' : formatPercent(successRate)}
        sub={finished > 0 ? `${success} ok / ${fail} failed` : 'no finished tasks'}
      />
      <Card
        label="Cold start"
        value={summary?.cold_start_rate == null ? '—' : formatPercent(summary.cold_start_rate)}
        sub="weights were not loaded"
      />
      <Card
        label="In progress"
        value={summary ? String(summary.open_count) : '—'}
        sub={
          summary?.oldest_queue_wait_ms != null
            ? `oldest queued ${formatDurationMs(summary.oldest_queue_wait_ms)}`
            : 'queueing or processing'
        }
      />
    </div>
  )
}
