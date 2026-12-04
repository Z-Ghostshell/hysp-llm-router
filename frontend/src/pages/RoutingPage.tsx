import { GitBranch, Loader2, RefreshCw, RotateCcw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import {
  deleteRoutingPin,
  fetchRouting,
  getStoredAdminKey,
  putRoutingPin,
  type RoutingCandidate,
  type RoutingRow,
} from '../api/client'
import ConfirmDialog from '../components/ui/ConfirmDialog'
import Toast from '../components/ui/Toast'
import { useToast } from '../hooks/useToast'

function candidateKey(c: RoutingCandidate): string {
  return `${c.provider}\0${c.kind ?? ''}`
}

function candidateLabel(c: RoutingCandidate): string {
  const kind = c.kind?.trim()
  const quota = c.quota?.trim()
  return [c.provider, kind ? `kind ${kind}` : null, quota ? quota : null]
    .filter(Boolean)
    .join(' · ')
}

function sameCandidate(a: RoutingCandidate, b: RoutingCandidate): boolean {
  return candidateKey(a) === candidateKey(b)
}

type Pending =
  { kind: 'pin'; row: RoutingRow; candidate: RoutingCandidate } | { kind: 'reset'; row: RoutingRow }

export default function RoutingPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''
  const { message, showToast } = useToast(2500)
  const [rows, setRows] = useState<RoutingRow[]>([])
  const [note, setNote] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)
  const [pending, setPending] = useState<Pending | null>(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      const snap = await fetchRouting(routerBaseURL, { apiEnv })
      setRows(snap.models ?? [])
      setNote(snap.note ?? null)
      setErr(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setRows([])
    } finally {
      setLoading(false)
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void load()
  }, [load])

  const confirmPending = async () => {
    if (!pending) return
    setBusy(true)
    try {
      if (pending.kind === 'reset') {
        await deleteRoutingPin(routerBaseURL, pending.row.model, { apiEnv })
        showToast(`Cleared pin on ${pending.row.model}`)
      } else {
        await putRoutingPin(
          routerBaseURL,
          pending.row.model,
          { provider: pending.candidate.provider, kind: pending.candidate.kind },
          { apiEnv },
        )
        showToast(`Pinned ${pending.row.model} → ${pending.candidate.provider}`)
      }
      setPending(null)
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="animate-fade-in mx-auto max-w-6xl space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-slate-100">
            <GitBranch className="h-5 w-5 text-amber-400" />
            Routing
          </h1>
          <p className="mt-1 max-w-2xl text-sm text-slate-500">
            Candidate accounts for models with <code className="text-slate-400">strategy: pin</code>
            . The YAML first account is the default. Switching is an in-memory pin for this router
            process — a restart restores the YAML default. Round-robin pools are not listed.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void load()}
          className="flex items-center gap-1.5 rounded-md border border-cyan-500/30 px-2.5 py-1.5 text-xs text-cyan-200 hover:bg-cyan-950/40"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          Refresh
        </button>
      </div>

      {!hasAdminKey ? (
        <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
          Set an <strong>admin API key</strong> under <strong>Settings</strong> to change routing
          pins.
        </div>
      ) : null}

      {note ? <p className="font-mono text-[11px] text-slate-600">{note}</p> : null}

      {err ? <div className="text-sm text-amber-300/90">{err}</div> : null}

      {loading && rows.length === 0 && !err ? (
        <div className="flex items-center gap-2 py-8 text-sm text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
          Loading routing…
        </div>
      ) : rows.length === 0 && !loading ? (
        <p className="rounded-xl border border-slate-700/40 p-4 text-sm text-slate-500">
          No pin-strategy models on this router.
        </p>
      ) : (
        <ul className="space-y-3">
          {rows.map((row) => (
            <li
              key={`${row.section}/${row.model}`}
              className="rounded-xl border border-slate-700/40 bg-slate-900/40 p-4"
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-sm text-slate-100">{row.model}</span>
                <span className="rounded border border-slate-600/60 px-1.5 py-0.5 font-mono text-[10px] text-slate-400">
                  {row.strategy}
                </span>
                {row.pinned ? (
                  <span className="rounded border border-amber-500/40 bg-amber-950/40 px-1.5 py-0.5 text-[10px] font-medium text-amber-100">
                    Temporary override · resets on restart
                  </span>
                ) : (
                  <span className="text-[10px] text-slate-600">YAML default</span>
                )}
              </div>
              <fieldset className="mt-3 space-y-1.5" disabled={!hasAdminKey || busy}>
                <legend className="sr-only">Candidate provider for {row.model}</legend>
                {row.candidates.map((c, i) => {
                  const id = `route-${row.section}-${i}-${row.model.replace(/[^a-zA-Z0-9._-]/g, '_')}`
                  const selected = sameCandidate(c, row.active)
                  const isDefault = sameCandidate(c, row.yaml_default)
                  return (
                    <label
                      key={id}
                      htmlFor={id}
                      className={`flex cursor-pointer items-start gap-2 rounded-md border px-2.5 py-2 text-xs ${
                        selected
                          ? 'border-cyan-500/40 bg-cyan-950/30 text-cyan-100'
                          : 'border-transparent text-slate-400 hover:border-slate-700 hover:text-slate-200'
                      }`}
                    >
                      <input
                        id={id}
                        type="radio"
                        name={`route-${row.section}-${row.model}`}
                        className="mt-0.5"
                        checked={selected}
                        onChange={() => {
                          if (selected) return
                          if (isDefault && row.pinned) {
                            setPending({ kind: 'reset', row })
                            return
                          }
                          setPending({ kind: 'pin', row, candidate: c })
                        }}
                      />
                      <span>
                        <span className="font-mono">{candidateLabel(c)}</span>
                        {isDefault ? (
                          <span className="ml-2 text-[10px] uppercase tracking-wide text-slate-500">
                            default
                          </span>
                        ) : null}
                      </span>
                    </label>
                  )
                })}
              </fieldset>
              {row.pinned ? (
                <button
                  type="button"
                  disabled={!hasAdminKey || busy}
                  onClick={() => setPending({ kind: 'reset', row })}
                  className="mt-3 inline-flex items-center gap-1.5 rounded-md border border-slate-600 px-2.5 py-1 text-[11px] text-slate-400 hover:text-slate-200 disabled:opacity-50"
                >
                  <RotateCcw className="h-3 w-3" />
                  Reset to YAML default
                </button>
              ) : null}
            </li>
          ))}
        </ul>
      )}

      <ConfirmDialog
        open={pending !== null}
        title={pending?.kind === 'reset' ? 'Clear routing pin?' : 'Switch provider?'}
        message={
          pending?.kind === 'reset' ? (
            <span>
              Drop the in-memory pin on <code className="text-cyan-300">{pending.row.model}</code>.
              New requests use the YAML default (
              <code className="text-cyan-300">{pending.row.yaml_default.provider}</code>).
            </span>
          ) : pending?.kind === 'pin' ? (
            <span>
              Pin <code className="text-cyan-300">{pending.row.model}</code> to{' '}
              <code className="text-cyan-300">{pending.candidate.provider}</code>. This is temporary
              and resets if the router process restarts.
            </span>
          ) : (
            ''
          )
        }
        confirmLabel={pending?.kind === 'reset' ? 'Clear pin' : 'Switch'}
        variant={pending?.kind === 'reset' ? 'default' : 'danger'}
        busy={busy}
        onConfirm={() => void confirmPending()}
        onCancel={() => {
          if (!busy) setPending(null)
        }}
      />
      <Toast message={message} />
    </div>
  )
}
