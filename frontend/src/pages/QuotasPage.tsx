import { AlertTriangle, Gauge, Loader2, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import {
  fetchQuotaSamplingMeta,
  fetchQuotaTimeseries,
  fetchQuotas,
  getStoredAdminKey,
  type QuotaSamplingMeta,
  type QuotaScope,
  type QuotaSnapshot,
  type QuotaTimeseries,
} from '../api/client'
import QuotaTrendChart from '../components/quotas/QuotaTrendChart'
import QuotaUsageTable from '../components/quotas/QuotaUsageTable'
import {
  QUOTA_WARN_UTILIZATION,
  quotaMatchesFilter,
  sortQuotasByPressure,
} from '../components/quotas/quotaFormat'
import { formatDateTime, formatPercent, rangePresetToQuery } from '../components/usage/usageFormat'
import { isImeComposing } from '../utils/ime'

/** Live snapshot poll interval. Matches the router's default sample interval. */
const LIVE_POLL_MS = 10_000

type RangePreset = '1h' | '24h' | '7d'

type HistoryState = {
  quotaKey: string
  series?: QuotaTimeseries
  err?: string
}

const RANGES: { value: RangePreset; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
]

const SCOPES: { value: QuotaScope; label: string; hint: string }[] = [
  { value: 'local', label: 'This instance', hint: 'Windows as this router enforces them' },
  {
    value: 'fleet',
    label: 'Fleet',
    hint: 'Same windows, attributed to the instance that spent them',
  },
]

export default function QuotasPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [snapshot, setSnapshot] = useState<QuotaSnapshot | null>(null)
  const [meta, setMeta] = useState<QuotaSamplingMeta | null>(null)
  const [selected, setSelected] = useState<string | null>(null)
  const [filter, setFilter] = useState('')
  const [scope, setScope] = useState<QuotaScope>('local')
  const [range, setRange] = useState<RangePreset>('1h')
  const [history, setHistory] = useState<HistoryState | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)

  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''

  const loadLive = useCallback(async () => {
    try {
      const [snap, m] = await Promise.all([
        fetchQuotas(routerBaseURL, { apiEnv, scope }),
        fetchQuotaSamplingMeta(routerBaseURL, { apiEnv }).catch(() => null),
      ])
      setSnapshot(snap)
      if (m) setMeta(m)
      setErr(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setSnapshot(null)
    } finally {
      setLoading(false)
    }
  }, [routerBaseURL, apiEnv, scope])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void loadLive()
    const id = window.setInterval(() => void loadLive(), LIVE_POLL_MS)
    return () => window.clearInterval(id)
  }, [loadLive])

  useEffect(() => {
    if (!selected) return
    let cancelled = false
    const { from, to } = rangePresetToQuery(range)
    void (async () => {
      try {
        const ts = await fetchQuotaTimeseries(routerBaseURL, {
          quota_key: selected,
          from,
          to,
          apiEnv,
        })
        if (!cancelled) setHistory({ quotaKey: selected, series: ts })
      } catch (e) {
        if (!cancelled) {
          setHistory({ quotaKey: selected, err: e instanceof Error ? e.message : String(e) })
        }
      }
    })()
    return () => {
      cancelled = true
    }
  }, [selected, range, routerBaseURL, apiEnv])

  const quotas = useMemo(() => {
    const rows = (snapshot?.quotas ?? []).filter((q) => quotaMatchesFilter(q, filter))
    return sortQuotasByPressure(rows)
  }, [snapshot, filter])

  const pressured = useMemo(
    () => (snapshot?.quotas ?? []).filter((q) => q.utilization >= QUOTA_WARN_UTILIZATION),
    [snapshot],
  )

  // Drop history belonging to a previously selected quota rather than drawing it
  // under the new heading while the next request is in flight.
  const shown = history && history.quotaKey === selected ? history : null

  return (
    <div className="animate-fade-in mx-auto max-w-7xl space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-slate-100">
            <Gauge className="h-5 w-5 text-cyan-400" />
            Quotas
          </h1>
          <p className="mt-1 text-sm text-slate-500">
            Live rate-limit windows keyed by quota. Several routing rows can share one window when
            they draw on the same upstream quota.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void loadLive()}
          className="flex items-center gap-1.5 rounded-md border border-cyan-500/30 px-2.5 py-1.5 text-xs text-cyan-200 hover:bg-cyan-950/40"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          Refresh
        </button>
      </div>

      {!hasAdminKey ? (
        <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
          Set an <strong>admin API key</strong> under <strong>Settings</strong> when{' '}
          <code className="text-cyan-500/90">admin_api_key_env</code> is configured on the router.
        </div>
      ) : null}

      {err ? (
        <div className="flex items-start gap-2 rounded-xl border border-amber-500/25 bg-amber-950/20 p-3 text-sm text-amber-200/90">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <div>{err}</div>
            <div className="mt-1 text-xs text-amber-200/60">
              Quota sampling requires <code>observability.quota_sampling.enabled: true</code> on the
              router.
            </div>
          </div>
        </div>
      ) : null}

      {loading && !snapshot ? (
        <div className="flex items-center gap-2 py-8 text-sm text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
          Loading quotas…
        </div>
      ) : snapshot ? (
        <>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <StatCard label="Quotas tracked" value={String(snapshot.quotas.length)} />
            <StatCard
              label={`Above ${formatPercent(QUOTA_WARN_UTILIZATION)}`}
              value={String(pressured.length)}
              tone={pressured.length > 0 ? 'warn' : undefined}
            />
            <StatCard label="Instance" value={snapshot.instance_id || '—'} mono />
            <StatCard
              label="History"
              value={snapshot.persisted ? (meta?.row_count?.toLocaleString() ?? 'on') : 'live only'}
              tone={snapshot.persisted ? undefined : 'muted'}
            />
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <input
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              onKeyDown={(e) => {
                // Enter only clears; a CJK candidate confirm must not count as one.
                if (e.key !== 'Enter' || isImeComposing(e)) return
                e.preventDefault()
                setFilter('')
              }}
              placeholder="Filter by quota key, model or provider"
              className="w-72 rounded-md border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 text-sm text-slate-200 placeholder:text-slate-600 focus:border-cyan-500/45 focus:outline-none"
            />
            <div className="flex gap-1">
              {SCOPES.map((s) => (
                <button
                  key={s.value}
                  type="button"
                  title={s.hint}
                  onClick={() => setScope(s.value)}
                  className={`rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ${
                    scope === s.value
                      ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
                      : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
                  }`}
                >
                  {s.label}
                </button>
              ))}
            </div>
            <span className="font-mono text-[11px] text-slate-600">
              sampled {snapshot.at ? formatDateTime(snapshot.at) : '—'} · every{' '}
              {snapshot.interval || '—'}
              {snapshot.samples_dropped_total > 0
                ? ` · ${snapshot.samples_dropped_total.toLocaleString()} samples dropped`
                : ''}
            </span>
          </div>

          <QuotaUsageTable
            quotas={quotas}
            selected={selected}
            onSelect={setSelected}
            instanceID={snapshot.instance_id}
          />

          {selected ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-medium text-slate-300">Selected quota history</h2>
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
              {shown?.err ? (
                <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4 text-sm text-slate-500">
                  {shown.err}
                </div>
              ) : (
                <QuotaTrendChart
                  quotaKey={selected}
                  bucket={shown?.series?.bucket ?? '—'}
                  points={shown?.series?.points ?? []}
                />
              )}
            </div>
          ) : (
            <p className="text-xs text-slate-600">Select a quota row to see its history.</p>
          )}
        </>
      ) : null}
    </div>
  )
}

function StatCard({
  label,
  value,
  tone,
  mono,
}: {
  label: string
  value: string
  tone?: 'warn' | 'muted'
  mono?: boolean
}) {
  const valueTone =
    tone === 'warn' ? 'text-amber-300' : tone === 'muted' ? 'text-slate-500' : 'text-slate-100'
  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-3">
      <div className="text-[11px] uppercase tracking-wider text-slate-500">{label}</div>
      <div className={`mt-1 truncate text-lg ${mono ? 'font-mono text-base' : ''} ${valueTone}`}>
        {value}
      </div>
    </div>
  )
}
