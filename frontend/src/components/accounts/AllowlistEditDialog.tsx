import { useEffect, useMemo, useState } from 'react'
import { AlertCircle, Check, Loader2, Plus, Search } from 'lucide-react'
import { fetchAdminOverview, type DashboardApiEnv } from '../../api/client'
import {
  appendAllowlistPattern,
  modelAllowedByPatterns,
  parseAllowlistInput,
} from '../../lib/allowlist'
import Modal from '../ui/Modal'

type Props = {
  open: boolean
  accountId: string | null
  value: string
  onChange: (value: string) => void
  routerBaseURL: string
  apiEnv: DashboardApiEnv
  busy?: boolean
  onConfirm: () => void
  onCancel: () => void
}

export default function AllowlistEditDialog({
  open,
  accountId,
  value,
  onChange,
  routerBaseURL,
  apiEnv,
  busy = false,
  onConfirm,
  onCancel,
}: Props) {
  const [models, setModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const [modelsErr, setModelsErr] = useState<string | null>(null)
  const [filter, setFilter] = useState('')

  useEffect(() => {
    if (!open) return
    let cancelled = false
    // eslint-disable-next-line react-hooks/set-state-in-effect -- fetch on open
    setModelsLoading(true)
    setModelsErr(null)
    void fetchAdminOverview(routerBaseURL, { apiEnv })
      .then((overview) => {
        if (!cancelled) {
          setModels([...overview.models].sort())
        }
      })
      .catch((e) => {
        if (!cancelled) {
          setModelsErr(e instanceof Error ? e.message : String(e))
          setModels([])
        }
      })
      .finally(() => {
        if (!cancelled) setModelsLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, routerBaseURL, apiEnv])

  const patterns = useMemo(() => parseAllowlistInput(value), [value])
  const allowAll = patterns.length === 0

  const filteredModels = useMemo(() => {
    const q = filter.trim().toLowerCase()
    if (!q) return models
    return models.filter((id) => id.toLowerCase().includes(q))
  }, [filter, models])

  const allowedCount = useMemo(() => {
    if (allowAll) return models.length
    return models.filter((id) => modelAllowedByPatterns(patterns, id)).length
  }, [allowAll, models, patterns])

  const confirmClass = 'border border-cyan-500/40 bg-cyan-950/50 text-cyan-100'

  const handleCancel = () => {
    setFilter('')
    onCancel()
  }

  const handleConfirm = () => {
    setFilter('')
    onConfirm()
  }

  return (
    <Modal open={open} title="Edit model allowlist" onClose={handleCancel} maxWidth="xl">
      {accountId ? (
        <p className="mb-3 text-sm text-slate-400">
          Account <code className="font-mono text-cyan-300">{accountId}</code>. Comma-separated
          globs; leave empty for all models.
        </p>
      ) : null}

      <label htmlFor="allowlist-edit-field" className="text-xs font-medium text-slate-500">
        Model allowlist
      </label>
      <input
        id="allowlist-edit-field"
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="gpt-4*, claude-*"
        disabled={busy}
        className="mt-1 w-full rounded-md border border-slate-600 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 disabled:opacity-50"
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !busy) handleConfirm()
        }}
      />

      <div className="mt-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-xs font-medium text-slate-500">
            Configured models
            {models.length > 0 ? (
              <span className="ml-1 font-normal text-slate-600">
                ({allowedCount}/{models.length} allowed)
              </span>
            ) : null}
          </h3>
          <div className="relative min-w-[10rem] flex-1 sm:max-w-xs">
            <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-500" />
            <input
              type="search"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Filter models…"
              disabled={busy || modelsLoading}
              className="w-full rounded-md border border-slate-700 bg-slate-950 py-1.5 pl-7 pr-2 text-xs text-slate-200 placeholder:text-slate-600 disabled:opacity-50"
            />
          </div>
        </div>

        {modelsLoading ? (
          <div className="mt-2 flex items-center gap-2 py-6 text-xs text-slate-500">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            Loading model catalog…
          </div>
        ) : modelsErr ? (
          <div className="mt-2 flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-950/20 p-2 text-xs text-amber-200">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            Could not load models: {modelsErr}
          </div>
        ) : models.length === 0 ? (
          <p className="mt-2 py-4 text-xs text-slate-600">No models configured on this router.</p>
        ) : (
          <ul className="mt-2 max-h-56 overflow-y-auto rounded-md border border-slate-700/60 bg-slate-950/60">
            {filteredModels.length === 0 ? (
              <li className="px-3 py-4 text-center text-xs text-slate-600">
                No models match filter.
              </li>
            ) : (
              filteredModels.map((id) => {
                const allowed = allowAll || modelAllowedByPatterns(patterns, id)
                const inList = patterns.includes(id)
                return (
                  <li
                    key={id}
                    className="flex items-center justify-between gap-2 border-b border-slate-800/80 px-3 py-1.5 last:border-b-0"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        className={`inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full ${
                          allowed
                            ? 'bg-emerald-950/60 text-emerald-400'
                            : 'bg-slate-800 text-slate-600'
                        }`}
                        title={allowed ? 'Allowed by current patterns' : 'Not matched'}
                      >
                        {allowed ? <Check className="h-2.5 w-2.5" /> : null}
                      </span>
                      <span className="truncate font-mono text-xs text-slate-300">{id}</span>
                    </div>
                    {!inList ? (
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => onChange(appendAllowlistPattern(value, id))}
                        className="inline-flex shrink-0 items-center gap-0.5 rounded border border-slate-600 px-1.5 py-0.5 text-[10px] text-slate-400 hover:bg-slate-800 hover:text-slate-200 disabled:opacity-50"
                        title="Add literal model id to allowlist"
                      >
                        <Plus className="h-2.5 w-2.5" />
                        Add
                      </button>
                    ) : (
                      <span className="shrink-0 text-[10px] text-slate-600">in list</span>
                    )}
                  </li>
                )
              })
            )}
          </ul>
        )}

        {allowAll && models.length > 0 ? (
          <p className="mt-2 text-[11px] text-slate-600">
            Empty allowlist allows all configured models. Add patterns above to restrict access.
          </p>
        ) : null}
      </div>

      <div className="mt-4 flex justify-end gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={handleCancel}
          className="rounded-md border border-slate-600 px-3 py-1.5 text-xs text-slate-400 hover:text-slate-200 disabled:opacity-50"
        >
          Cancel
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={handleConfirm}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium disabled:opacity-50 ${confirmClass}`}
        >
          {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
          {busy ? 'Working…' : 'Save'}
        </button>
      </div>
    </Modal>
  )
}
