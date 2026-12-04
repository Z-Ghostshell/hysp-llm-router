import { useCallback, useEffect, useMemo, useState } from 'react'
import { AlertCircle, Loader2, Radio } from 'lucide-react'
import { Link } from 'react-router-dom'
import { fetchRealtimeModels } from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import DashboardSelect from '../components/DashboardSelect'
import RealtimeConsole from '../components/RealtimeConsole'

const DEFAULT_REALTIME_MODEL = 'gpt-realtime-1.5'
const RT_FALLBACK_IDS = ['gpt-realtime-1.5', 'gpt-realtime-1.5-mini'] as const

function pickRtForIds(ids: string[], cur: string): string {
  if (ids.length) {
    return ids.includes(cur) ? cur : ids[0]!
  }
  return cur || DEFAULT_REALTIME_MODEL
}

export default function RealtimePage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [rtModel, setRtModel] = useState(DEFAULT_REALTIME_MODEL)
  const [modelIds, setModelIds] = useState<string[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)
  const [modelsLoading, setModelsLoading] = useState(false)

  const rtModelOptions = useMemo(() => {
    if (!modelIds.length) {
      return [...RT_FALLBACK_IDS] as string[]
    }
    return modelIds
  }, [modelIds])

  const loadModels = useCallback(async () => {
    setModelsLoading(true)
    setModelsErr(null)
    try {
      const list = await fetchRealtimeModels(routerBaseURL, { apiEnv })
      const ids = list.data.map((d) => d.id).sort()
      setModelIds(ids)
      if (ids.length) {
        setRtModel((c) => pickRtForIds(ids, c))
      }
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setModelIds((prev) => (prev.length ? prev : ['gpt-realtime-1.5', 'gpt-realtime-1.5-mini']))
    } finally {
      setModelsLoading(false)
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / env change
    void loadModels()
  }, [loadModels])

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Realtime API</h1>
        <p className="mt-1 text-sm text-slate-500">
          WebSocket to <code className="text-violet-500/80">/v1/realtime</code>. OpenAI Realtime
          models use subprotocol <code className="text-violet-500/80">realtime</code>;{' '}
          <code className="text-violet-500/80">gemini-live-*</code> (Vertex Live) use the default
          WebSocket handshake with no subprotocol. Model ids are loaded from{' '}
          <code className="text-violet-500/80">GET /v1/models?capability=realtime</code> (same auth
          as <code className="text-violet-500/80">/v1/models</code>). Set the inbound router key in{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          .
        </p>
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2">
        <button
          type="button"
          onClick={() => void loadModels()}
          disabled={modelsLoading}
          className="inline-flex items-center gap-1.5 rounded-md border border-violet-500/30 px-2.5 py-1.5 text-xs text-violet-200 hover:bg-violet-950/40 disabled:opacity-50"
        >
          {modelsLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
          Refresh models
        </button>
      </div>

      {modelsErr ? (
        <p className="flex items-start gap-2 text-xs text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          {modelsErr} (using fallback list below.)
        </p>
      ) : null}

      <div className="rounded-xl border border-violet-500/15 bg-slate-900/50 p-4">
        <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
          <Radio className="h-4 w-4 text-violet-400/90" />
          Model
        </h2>
        <p className="mt-0.5 text-xs text-slate-500">
          Only Realtime (WebSocket) model IDs are listed here. Same choices as in{' '}
          <code className="text-slate-500">config.yaml</code>.
        </p>
        <label className="mt-2 block text-xs font-medium text-slate-500" htmlFor="rt-model-sel">
          RealTime model
        </label>
        <div className="mt-1 max-w-md">
          <DashboardSelect
            id="rt-model-sel"
            value={rtModel}
            onChange={setRtModel}
            options={rtModelOptions.map((id) => ({ value: id, label: id }))}
            className="focus:border-violet-500/50"
          />
        </div>
      </div>
      <RealtimeConsole
        key={`${rtModel}-${routerBaseURL}-${apiEnv}`}
        selectedModel={rtModel}
        routerBaseURL={routerBaseURL}
        apiEnv={apiEnv}
      />
    </div>
  )
}
