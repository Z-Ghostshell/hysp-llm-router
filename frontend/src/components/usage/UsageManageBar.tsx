import { useState } from 'react'
import { Download, Trash2 } from 'lucide-react'
import type { DashboardApiEnv, UsageModality, UsageQueryParams } from '../../api/client'
import { deleteUsageRecords, exportUsageRecords } from '../../api/client'
import { formatDateTime } from './usageFormat'
import {
  USAGE_MANAGE_RANGE_SHORTCUTS,
  dateTimeLocalToRFC3339,
  daysAgoDateTimeLocal,
  type UsageManageRangeMode,
} from './usageManageConstants'

type Props = {
  routerBaseURL: string
  apiEnv: DashboardApiEnv
  modality: UsageModality
  onDone: () => void
}

function scopeLabel(mode: UsageManageRangeMode, customFrom: string, customTo: string): string {
  if (mode === 'all') return 'all records'
  if (mode === '1d' || mode === '7d' || mode === '30d') return `last ${mode}`
  const from = dateTimeLocalToRFC3339(customFrom)
  const to = dateTimeLocalToRFC3339(customTo)
  if (!from || !to) return 'custom range'
  return `${formatDateTime(from)} → ${formatDateTime(to)}`
}

function filterParams(
  mode: UsageManageRangeMode,
  customFrom: string,
  customTo: string,
  modality: UsageModality,
  apiEnv: DashboardApiEnv,
): UsageQueryParams {
  const base: UsageQueryParams = { apiEnv, modality }
  if (mode === 'all') {
    base.all = true
  } else if (mode === '1d' || mode === '7d' || mode === '30d') {
    base.from = `now-${mode}`
    base.to = 'now'
  } else {
    base.from = dateTimeLocalToRFC3339(customFrom)
    base.to = dateTimeLocalToRFC3339(customTo)
  }
  return base
}

type ConfirmState = { kind: 'export' } | { kind: 'delete' } | null

export default function UsageManageBar({ routerBaseURL, apiEnv, modality, onDone }: Props) {
  const initialRange = daysAgoDateTimeLocal(1)
  const [mode, setMode] = useState<UsageManageRangeMode>('1d')
  const [customFrom, setCustomFrom] = useState(initialRange.from)
  const [customTo, setCustomTo] = useState(initialRange.to)
  const [confirm, setConfirm] = useState<ConfirmState>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  const selectShortcut = (value: Exclude<UsageManageRangeMode, 'custom'>) => {
    setMode(value)
    if (value === 'all') return
    const days = value === '1d' ? 1 : value === '7d' ? 7 : 30
    const range = daysAgoDateTimeLocal(days)
    setCustomFrom(range.from)
    setCustomTo(range.to)
  }

  const runExport = async () => {
    setBusy(true)
    setErr(null)
    try {
      await exportUsageRecords(
        routerBaseURL,
        filterParams(mode, customFrom, customTo, modality, apiEnv),
      )
      setConfirm(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const runDelete = async () => {
    setBusy(true)
    setErr(null)
    try {
      await deleteUsageRecords(
        routerBaseURL,
        filterParams(mode, customFrom, customTo, modality, apiEnv),
      )
      setConfirm(null)
      onDone()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const onConfirm = () => {
    if (!confirm) return
    if (confirm.kind === 'export') void runExport()
    else void runDelete()
  }

  const rangeDisabled = mode === 'all'

  return (
    <div>
      <div className="flex flex-wrap items-end gap-3">
        <div>
          <label
            className="font-mono text-[10px] font-medium uppercase tracking-wider text-slate-500"
            htmlFor="usage-manage-from"
          >
            From
          </label>
          <input
            id="usage-manage-from"
            type="datetime-local"
            disabled={busy || rangeDisabled}
            value={customFrom}
            onChange={(e) => {
              setMode('custom')
              setCustomFrom(e.target.value)
            }}
            className="mt-1 block rounded-md border border-slate-600/60 bg-slate-950/60 px-2 py-1 text-xs text-slate-200 disabled:cursor-not-allowed disabled:opacity-50"
          />
        </div>
        <div>
          <label
            className="font-mono text-[10px] font-medium uppercase tracking-wider text-slate-500"
            htmlFor="usage-manage-to"
          >
            To
          </label>
          <input
            id="usage-manage-to"
            type="datetime-local"
            disabled={busy || rangeDisabled}
            value={customTo}
            onChange={(e) => {
              setMode('custom')
              setCustomTo(e.target.value)
            }}
            className="mt-1 block rounded-md border border-slate-600/60 bg-slate-950/60 px-2 py-1 text-xs text-slate-200 disabled:cursor-not-allowed disabled:opacity-50"
          />
        </div>
        <div>
          <label className="font-mono text-[10px] font-medium uppercase tracking-wider text-slate-500">
            Shortcut
          </label>
          <div className="mt-1 flex gap-1">
            {USAGE_MANAGE_RANGE_SHORTCUTS.map((s) => (
              <button
                key={s.value}
                type="button"
                disabled={busy}
                onClick={() => selectShortcut(s.value)}
                className={`rounded-md border px-2.5 py-1 text-xs font-medium transition-colors disabled:opacity-50 ${
                  mode === s.value
                    ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
                    : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
                }`}
              >
                {s.label}
              </button>
            ))}
          </div>
        </div>
      </div>

      <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-slate-700/50 pt-3">
        <button
          type="button"
          disabled={busy}
          onClick={() => setConfirm({ kind: 'export' })}
          className="inline-flex items-center gap-1.5 rounded-md border border-cyan-500/30 px-2.5 py-1 text-xs text-cyan-200 hover:bg-cyan-950/40 disabled:opacity-50"
        >
          <Download className="h-3.5 w-3.5" />
          Export
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => setConfirm({ kind: 'delete' })}
          className="inline-flex items-center gap-1.5 rounded-md border border-rose-500/30 px-2.5 py-1 text-xs text-rose-200 hover:bg-rose-950/30 disabled:opacity-50"
        >
          <Trash2 className="h-3.5 w-3.5" />
          Delete
        </button>
      </div>

      {err ? <p className="mt-2 text-xs text-rose-300">{err}</p> : null}

      {confirm ? (
        <div className="mt-3 rounded-lg border border-slate-600/50 bg-slate-950/60 p-3 text-sm">
          <p className="text-slate-200">
            {confirm.kind === 'export' ? 'Export' : 'Delete'}{' '}
            <span className="font-mono text-cyan-300/90">
              {scopeLabel(mode, customFrom, customTo)}
            </span>
            ?
          </p>
          {confirm.kind === 'delete' ? (
            <p className="mt-1 text-xs text-rose-300/90">This cannot be undone.</p>
          ) : null}
          <div className="mt-3 flex gap-2">
            <button
              type="button"
              disabled={busy}
              onClick={onConfirm}
              className={`rounded-md px-3 py-1 text-xs font-medium disabled:opacity-50 ${
                confirm.kind === 'delete'
                  ? 'border border-rose-500/40 bg-rose-950/50 text-rose-100'
                  : 'border border-cyan-500/40 bg-cyan-950/50 text-cyan-100'
              }`}
            >
              {busy ? 'Working…' : 'Confirm'}
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setConfirm(null)}
              className="rounded-md border border-slate-600 px-3 py-1 text-xs text-slate-400 hover:text-slate-200 disabled:opacity-50"
            >
              Cancel
            </button>
          </div>
        </div>
      ) : null}
    </div>
  )
}
