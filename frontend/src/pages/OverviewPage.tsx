import { useCallback, useEffect, useState } from 'react'
import { AlertCircle, CheckCircle2, Loader2 } from 'lucide-react'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import { fetchAdminOverview, fetchHealth, getStoredAdminKey } from '../api/client'
import PeersPanel from '../components/peers/PeersPanel'

export default function OverviewPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [health, setHealth] = useState<{ ok: boolean; text: string; status: number } | null>(null)
  const [overview, setOverview] = useState<{
    models: string[]
    version: string
  } | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    setLoading(true)
    setErr(null)
    try {
      const h = await fetchHealth(routerBaseURL)
      setHealth(h)
      const hasKey = getStoredAdminKey(apiEnv).trim() !== ''
      if (hasKey) {
        const o = await fetchAdminOverview(routerBaseURL, { apiEnv })
        setOverview({ models: o.models, version: o.version })
      } else {
        setOverview(null)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setOverview(null)
    } finally {
      setLoading(false)
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // Client-side data fetch; state updates are async after awaits.
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void load()
  }, [load])

  return (
    <div className="animate-fade-in mx-auto max-w-3xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Overview</h1>
        <p className="mt-1 text-sm text-slate-500">
          Liveness and configured models (admin key required for model list).
        </p>
      </div>

      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-medium text-slate-300">Health</h2>
          <button
            type="button"
            onClick={() => void load()}
            className="rounded-md border border-cyan-500/30 px-2 py-1 text-xs text-cyan-200 hover:bg-cyan-950/40"
          >
            Refresh
          </button>
        </div>
        {loading && !health ? (
          <div className="mt-3 flex items-center gap-2 text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            Checking…
          </div>
        ) : health ? (
          <div className="mt-3 flex items-center gap-2 text-sm">
            {health.ok ? (
              <CheckCircle2 className="h-4 w-4 text-emerald-400" />
            ) : (
              <AlertCircle className="h-4 w-4 text-amber-400" />
            )}
            <span className="text-slate-200">{health.text || '(empty body)'}</span>
            <span className="font-mono text-xs text-slate-500">HTTP {health.status}</span>
          </div>
        ) : null}
      </div>

      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-300">Admin overview</h2>
        {getStoredAdminKey(apiEnv).trim() === '' ? (
          <p className="mt-3 text-sm text-slate-500">
            Set an <strong>admin API key</strong> under <strong>Settings</strong> when{' '}
            <code className="text-cyan-500/90">admin_api_key_env</code> is configured on the router.
          </p>
        ) : loading ? (
          <div className="mt-3 flex items-center gap-2 text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading…
          </div>
        ) : err ? (
          <p className="mt-3 text-sm text-amber-300/90">{err}</p>
        ) : overview ? (
          <div className="mt-3 space-y-2">
            <p className="font-mono text-xs text-slate-500">version: {overview.version || '—'}</p>
            <p className="text-sm text-slate-400">
              Models ({overview.models.length}):{' '}
              <span className="text-slate-200">
                {overview.models.length ? overview.models.sort().join(', ') : 'none'}
              </span>
            </p>
          </div>
        ) : null}
      </div>

      {getStoredAdminKey(apiEnv).trim() === '' ? null : <PeersPanel />}
    </div>
  )
}
