import { BellRing, CheckCircle2, Loader2, RefreshCw, ShieldAlert } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import {
  fetchAlerts,
  getStoredAdminKey,
  type AlertEvent,
  type AlertsState,
  type FiringAlert,
} from '../api/client'
import { ALERT_POLL_MS, ruleTitle, severityTone } from '../components/alerts/alertFormat'
import PeersPanel from '../components/peers/PeersPanel'
import { formatDateTime, rangePresetToQuery } from '../components/usage/usageFormat'

type RangePreset = '1h' | '24h' | '7d'

const RANGES: { value: RangePreset; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
]

const HISTORY_LIMIT = 200

export default function AlertsPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [state, setState] = useState<AlertsState | null>(null)
  const [range, setRange] = useState<RangePreset>('24h')
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)

  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''

  const load = useCallback(async () => {
    const { from, to } = rangePresetToQuery(range)
    try {
      setState(await fetchAlerts(routerBaseURL, { apiEnv, from, to, limit: HISTORY_LIMIT }))
      setErr(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setState(null)
    } finally {
      setLoading(false)
    }
  }, [routerBaseURL, apiEnv, range])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void load()
    const id = window.setInterval(() => void load(), ALERT_POLL_MS)
    return () => window.clearInterval(id)
  }, [load])

  const rulesByID = useMemo(
    () => new Map((state?.rules ?? []).map((r) => [r.id, r])),
    [state?.rules],
  )

  return (
    <div className="animate-fade-in mx-auto max-w-6xl space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-slate-100">
            <BellRing className="h-5 w-5 text-amber-400" />
            Alerts
          </h1>
          <p className="mt-1 text-sm text-slate-500">
            Evaluated inside the router over its own quota and peer telemetry. The rule catalog is
            fixed; thresholds come from{' '}
            <code className="text-cyan-500/90">observability.alerts</code>.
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
          Set an <strong>admin API key</strong> under <strong>Settings</strong> to read alerts.
        </div>
      ) : null}

      {err ? <div className="text-sm text-amber-300/90">{err}</div> : null}

      {loading && !state ? (
        <div className="flex items-center gap-2 py-8 text-sm text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
          Loading alerts…
        </div>
      ) : state ? (
        <>
          {!state.enabled ? (
            <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
              Alert evaluation is off. It reads the quota sampler, so it needs{' '}
              <code className="text-cyan-500/90">observability.quota_sampling.enabled: true</code>{' '}
              and <code className="text-cyan-500/90">observability.alerts.enabled: true</code>.
            </div>
          ) : (
            <>
              <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 font-mono text-[11px] text-slate-600">
                <span>instance {state.instance_id || '—'}</span>
                <span>every {state.interval}</span>
                <span>
                  evaluated {state.evaluated_at ? formatDateTime(state.evaluated_at) : 'not yet'}
                </span>
                {!state.history_available ? <span>history needs a database</span> : null}
              </div>

              {state.firing.length === 0 ? (
                <div className="flex items-center gap-2 rounded-xl border border-emerald-500/20 bg-emerald-950/20 p-4 text-sm text-emerald-200/90">
                  <CheckCircle2 className="h-4 w-4" />
                  Nothing is firing.
                </div>
              ) : (
                <ul className="space-y-2">
                  {state.firing.map((a) => (
                    <FiringCard
                      key={`${a.rule_id}:${a.subject}`}
                      alert={a}
                      description={rulesByID.get(a.rule_id)?.description}
                    />
                  ))}
                </ul>
              )}
            </>
          )}

          <PeersPanel />

          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-sm font-medium text-slate-300">Transitions</h2>
              <div className="flex gap-1">
                {RANGES.map((r) => (
                  <button
                    key={r.value}
                    type="button"
                    onClick={() => setRange(r.value)}
                    className={`rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ${
                      range === r.value
                        ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
                        : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
                    }`}
                  >
                    {r.label}
                  </button>
                ))}
              </div>
            </div>
            <HistoryTable events={state.history ?? []} available={state.history_available} />
          </div>

          {state.rules.length > 0 ? (
            <details className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
              <summary className="cursor-pointer text-sm font-medium text-slate-300">
                Rule catalog ({state.rules.length})
              </summary>
              <ul className="mt-3 space-y-2">
                {state.rules.map((r) => {
                  const tone = severityTone(r.severity)
                  return (
                    <li key={r.id} className="text-sm">
                      <div className="flex flex-wrap items-baseline gap-2">
                        <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone.dot}`} />
                        <span className="font-mono text-xs text-slate-200">{r.id}</span>
                        <span className={`text-[11px] ${tone.text}`}>{r.severity}</span>
                        <span className="font-mono text-[11px] text-slate-600">
                          {r.subject_kind} · {formatFor(r.for_seconds)}
                        </span>
                      </div>
                      <p className="mt-0.5 pl-4 text-xs text-slate-500">{r.description}</p>
                    </li>
                  )
                })}
              </ul>
            </details>
          ) : null}
        </>
      ) : null}
    </div>
  )
}

function FiringCard({ alert, description }: { alert: FiringAlert; description?: string }) {
  const tone = severityTone(alert.severity)
  return (
    <li className={`rounded-xl border p-3 ${tone.border} ${tone.bg}`}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div className="flex items-center gap-2">
          <ShieldAlert className={`h-4 w-4 shrink-0 ${tone.text}`} />
          <span className={`text-sm font-medium ${tone.text}`}>{ruleTitle(alert.rule_id)}</span>
          <span className="font-mono text-xs text-slate-400">{alert.subject}</span>
        </div>
        <span className="font-mono text-[11px] text-slate-500">
          firing {alert.active_for} · since {formatDateTime(alert.since)}
        </span>
      </div>
      <p className="mt-1 text-sm text-slate-300">{alert.summary}</p>
      {description ? <p className="mt-1 text-xs text-slate-500">{description}</p> : null}
    </li>
  )
}

function HistoryTable({ events, available }: { events: AlertEvent[]; available: boolean }) {
  if (!available) {
    return (
      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
        Transition history is kept in Postgres. Set{' '}
        <code className="text-cyan-500/90">database.dsn_env</code> to record it; alerts still fire
        and are logged without it.
      </div>
    )
  }
  if (events.length === 0) {
    return (
      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
        No transitions in this range.
      </div>
    )
  }
  return (
    <div className="overflow-x-auto rounded-xl border border-cyan-500/15 bg-slate-900/50">
      <table className="w-full min-w-[48rem] text-left text-sm">
        <thead className="border-b border-cyan-500/10 text-[11px] uppercase tracking-wider text-slate-500">
          <tr>
            <th className="px-3 py-2 font-medium">When</th>
            <th className="px-3 py-2 font-medium">State</th>
            <th className="px-3 py-2 font-medium">Rule</th>
            <th className="px-3 py-2 font-medium">Subject</th>
            <th className="px-3 py-2 font-medium">Detail</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-800/70">
          {events.map((e, i) => {
            const tone = severityTone(e.severity)
            const resolved = e.state === 'resolved'
            return (
              <tr key={`${e.at}:${e.rule_id}:${e.subject}:${i}`} className="align-top">
                <td className="whitespace-nowrap px-3 py-2 font-mono text-[11px] text-slate-500">
                  {formatDateTime(e.at)}
                </td>
                <td className="px-3 py-2 text-xs">
                  <span className={resolved ? 'text-emerald-300/90' : tone.text}>{e.state}</span>
                </td>
                <td className="px-3 py-2 font-mono text-[11px] text-slate-300">{e.rule_id}</td>
                <td className="px-3 py-2 font-mono text-[11px] text-slate-400">{e.subject}</td>
                <td className="px-3 py-2 text-xs text-slate-400">{e.summary}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function formatFor(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return 'immediate'
  if (seconds < 60) return `for ${seconds.toFixed(0)}s`
  return `for ${Math.round(seconds / 60)}m`
}
