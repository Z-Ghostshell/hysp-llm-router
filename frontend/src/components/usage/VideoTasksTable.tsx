import { Fragment, useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import type { VideoTaskRow } from '../../api/client'
import { formatDateTime, formatDurationMs } from './usageFormat'

type Props = {
  tasks: VideoTaskRow[]
  total: number
  limit: number
  offset: number
  onPageChange: (offset: number) => void
}

function statusClass(status: string): string {
  switch (status) {
    case 'Success':
      return 'text-emerald-300'
    case 'Fail':
      return 'text-rose-300'
    case 'Processing':
      return 'text-cyan-300'
    case 'Cancelled':
      return 'text-amber-300'
    case 'Lost':
      return 'text-slate-500'
    default:
      return 'text-slate-300'
  }
}

function peakVram(value: unknown): string {
  if (value == null) return '—'
  if (typeof value === 'object' && value !== null && 'memory_used_mib' in value) {
    const mib = (value as { memory_used_mib?: unknown }).memory_used_mib
    if (typeof mib === 'number') return `${Math.round(mib)} MiB`
  }
  return '—'
}

function spec(task: VideoTaskRow): string {
  const parts = [task.resolution, task.quality, task.duration_s ? `${task.duration_s}s` : '']
  return parts.filter(Boolean).join(' · ') || '—'
}

export default function VideoTasksTable({ tasks, total, limit, offset, onPageChange }: Props) {
  const [open, setOpen] = useState<number | null>(null)
  return (
    <div>
      <div className="overflow-x-auto rounded-xl border border-slate-700/80">
        <table className="w-full min-w-[72rem] text-left text-xs text-slate-300">
          <thead className="border-b border-slate-700 bg-slate-900/80 text-[10px] uppercase tracking-wider text-slate-500">
            <tr>
              <th className="px-2 py-2" />
              <th className="px-2 py-2">Created</th>
              <th className="px-2 py-2">Model</th>
              <th className="px-2 py-2">Mode</th>
              <th className="px-2 py-2">Spec</th>
              <th className="px-2 py-2">Status</th>
              <th className="px-2 py-2">Queue</th>
              <th className="px-2 py-2">Run</th>
              <th className="px-2 py-2">End-to-end</th>
              <th className="px-2 py-2">GPU</th>
              <th className="px-2 py-2">Cold</th>
              <th className="px-2 py-2">Peak VRAM</th>
              <th className="px-2 py-2">Account</th>
              <th className="px-2 py-2">Polls</th>
            </tr>
          </thead>
          <tbody>
            {tasks.length === 0 ? (
              <tr>
                <td colSpan={14} className="px-3 py-8 text-center text-slate-500">
                  No tracked video tasks in this range.
                </td>
              </tr>
            ) : (
              tasks.map((task) => (
                <Fragment key={task.id}>
                  <tr className="border-b border-slate-800/80">
                    <td className="px-2 py-2">
                      <button
                        type="button"
                        aria-label="Show task detail"
                        onClick={() => setOpen(open === task.id ? null : task.id)}
                        className="text-slate-500 hover:text-slate-200"
                      >
                        {open === task.id ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                      </button>
                    </td>
                    <td className="px-2 py-2 whitespace-nowrap">
                      {formatDateTime(task.created_at)}
                    </td>
                    <td className="max-w-[9rem] truncate px-2 py-2" title={task.logical_model}>
                      {task.logical_model || '—'}
                    </td>
                    <td className="px-2 py-2">{task.mode || '—'}</td>
                    <td className="px-2 py-2 whitespace-nowrap">{spec(task)}</td>
                    <td className={`px-2 py-2 font-medium ${statusClass(task.status)}`}>
                      {task.status}
                    </td>
                    <td className="px-2 py-2 font-mono tabular-nums">
                      {formatDurationMs(task.queue_wait_ms)}
                    </td>
                    <td className="px-2 py-2 font-mono tabular-nums">
                      {formatDurationMs(task.run_ms)}
                    </td>
                    <td className="px-2 py-2 font-mono tabular-nums">
                      {formatDurationMs(task.e2e_ms)}
                    </td>
                    <td className="px-2 py-2 font-mono tabular-nums">
                      {formatDurationMs(task.gpu_exec_ms)}
                    </td>
                    <td className="px-2 py-2">
                      {task.cold_start == null ? '—' : task.cold_start ? 'yes' : 'no'}
                    </td>
                    <td className="px-2 py-2">{peakVram(task.peak_vram)}</td>
                    <td className="max-w-[8rem] truncate px-2 py-2" title={task.account_id}>
                      {task.account_id || '—'}
                    </td>
                    <td className="px-2 py-2 tabular-nums">{task.poll_count}</td>
                  </tr>
                  {open === task.id ? (
                    <tr className="border-b border-slate-800/80 bg-slate-950/50">
                      <td colSpan={14} className="px-3 py-3">
                        <div className="font-mono text-[10px] text-slate-500">
                          task_id: {task.task_id}
                          {task.provider_id ? ` · provider: ${task.provider_id}` : ''}
                          {task.timing_source ? ` · timing: ${task.timing_source}` : ''}
                          {task.queue_ahead_at_submit != null
                            ? ` · queue ahead at submit: ${task.queue_ahead_at_submit}`
                            : ''}
                          {task.create_retries ? ` · create retries: ${task.create_retries}` : ''}
                        </div>
                        {task.error_message ? (
                          <div className="mt-2 text-xs text-rose-300">{task.error_message}</div>
                        ) : null}
                        {task.metrics_json != null ? (
                          <pre className="mt-2 max-h-48 overflow-auto rounded border border-slate-700 bg-slate-950 p-2 text-[10px] text-slate-400">
                            {JSON.stringify(task.metrics_json, null, 2)}
                          </pre>
                        ) : (
                          <div className="mt-2 text-[10px] text-slate-600">No metrics yet.</div>
                        )}
                      </td>
                    </tr>
                  ) : null}
                </Fragment>
              ))
            )}
          </tbody>
        </table>
      </div>
      <div className="mt-3 flex items-center justify-end gap-2 text-xs text-slate-400">
        <span className="tabular-nums">
          {total === 0 ? '0' : `${offset + 1}–${Math.min(offset + tasks.length, total)}`} of {total}
        </span>
        <button
          type="button"
          disabled={offset <= 0}
          onClick={() => onPageChange(Math.max(0, offset - limit))}
          className="inline-flex h-7 items-center rounded border border-slate-600 px-2.5 text-xs text-slate-400 hover:border-slate-500 hover:text-slate-200 disabled:opacity-40"
        >
          Prev
        </button>
        <button
          type="button"
          disabled={offset + limit >= total}
          onClick={() => onPageChange(offset + limit)}
          className="inline-flex h-7 items-center rounded border border-slate-600 px-2.5 text-xs text-slate-400 hover:border-slate-500 hover:text-slate-200 disabled:opacity-40"
        >
          Next
        </button>
      </div>
    </div>
  )
}
