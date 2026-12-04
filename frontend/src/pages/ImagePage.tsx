import { useCallback, useEffect, useMemo, useState } from 'react'
import { AlertCircle, Image as ImageIcon, Loader2, Play, Sparkles } from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  type DashboardApiEnv,
  type ModelsListResponse,
  fetchRouterModels,
  getStoredRouterApiKey,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import DashboardSelect from '../components/DashboardSelect'

type ModelRow = ModelsListResponse['data'][number]

type ImageSurfaceTab = 'openai' | 'gemini'

const OPENAI_IMAGE_FALLBACK_IDS = ['dall-e-3', 'dall-e-2', 'gpt-image-2'] as const

function rowHasCapability(row: ModelRow, cap: string): boolean {
  return (row.capabilities ?? []).includes(cap)
}

function hasInboundApi(row: ModelRow, id: string): boolean {
  return (row.inbound_client_apis ?? []).some((a) => a.id === id)
}

function authHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  const k = getStoredRouterApiKey(apiEnv).trim()
  if (k) {
    headers.Authorization = `Bearer ${k}`
  }
  return headers
}

function defaultOpenAIImageBody(model: string): string {
  return JSON.stringify(
    {
      model,
      prompt: 'A simple red circle on a white background.',
      n: 1,
      size: '1024x1024',
    },
    null,
    2,
  )
}

function setOpenAIImageModelInJson(jsonText: string, model: string): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultOpenAIImageBody(model)
  }
}

function defaultGeminiImageGenerateBody(): string {
  return JSON.stringify(
    {
      contents: [
        {
          role: 'user',
          parts: [{ text: 'A simple watercolor of a kayak on calm water at dawn.' }],
        },
      ],
      generationConfig: {
        responseModalities: ['TEXT', 'IMAGE'],
      },
    },
    null,
    2,
  )
}

function tryParseOpenAiImagePreview(parsed: unknown): string | null {
  if (!parsed || typeof parsed !== 'object') return null
  const d = (parsed as { data?: unknown }).data
  if (!Array.isArray(d) || !d[0]) return null
  const first = d[0] as { url?: unknown; b64_json?: unknown }
  if (
    typeof first.url === 'string' &&
    (first.url.startsWith('http://') || first.url.startsWith('https://'))
  ) {
    return first.url
  }
  if (typeof first.b64_json === 'string' && first.b64_json.length > 0) {
    return `data:image/png;base64,${first.b64_json}`
  }
  return null
}

function walkGeminiInlineData(v: unknown): string | null {
  if (!v || typeof v !== 'object') return null
  const maybe = v as { inlineData?: { mimeType?: unknown; data?: unknown } }
  if (
    maybe.inlineData &&
    typeof maybe.inlineData.mimeType === 'string' &&
    typeof maybe.inlineData.data === 'string'
  ) {
    return `data:${maybe.inlineData.mimeType};base64,${maybe.inlineData.data}`
  }
  for (const x of Object.values(v as Record<string, unknown>)) {
    if (Array.isArray(x)) {
      for (const item of x) {
        const r = walkGeminiInlineData(item)
        if (r) return r
      }
    } else if (x && typeof x === 'object') {
      const r = walkGeminiInlineData(x)
      if (r) return r
    }
  }
  return null
}

export default function ImagePage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [surfaceTab, setSurfaceTab] = useState<ImageSurfaceTab>('openai')

  const [imageRows, setImageRows] = useState<ModelRow[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)

  const openaiImageModels = useMemo(
    () => imageRows.filter((r) => hasInboundApi(r, 'openai_images')),
    [imageRows],
  )
  const geminiImageModels = useMemo(
    () =>
      imageRows.filter((r) => hasInboundApi(r, 'gemini_native') && rowHasCapability(r, 'image')),
    [imageRows],
  )

  const loadModels = useCallback(async () => {
    setModelsErr(null)
    try {
      const list = await fetchRouterModels(routerBaseURL, { capability: 'image', apiEnv })
      setImageRows([...list.data].sort((a, b) => a.id.localeCompare(b.id)))
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setImageRows([])
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- load on mount / env
    void loadModels()
  }, [loadModels])

  const originOrBase =
    routerBaseURL || (typeof window !== 'undefined' ? window.location.origin : '')

  /* --- OpenAI POST /images --- */
  const openaiPick = openaiImageModels[0]?.id ?? OPENAI_IMAGE_FALLBACK_IDS[0]!
  const [openaiModel, setOpenaiModel] = useState(openaiPick)
  const validOpenaiModel = openaiImageModels.some((r) => r.id === openaiModel)
    ? openaiModel
    : openaiPick

  const [openaiBody, setOpenaiBody] = useState(() => defaultOpenAIImageBody(openaiPick))
  const [openaiBodySyncedModel, setOpenaiBodySyncedModel] = useState(validOpenaiModel)

  if (validOpenaiModel !== openaiBodySyncedModel) {
    setOpenaiBodySyncedModel(validOpenaiModel)
    let next = defaultOpenAIImageBody(validOpenaiModel)
    try {
      const j = JSON.parse(openaiBody) as Record<string, unknown>
      const cur = typeof j.model === 'string' ? j.model : ''
      if (cur === validOpenaiModel) next = openaiBody
    } catch {
      /* use default */
    }
    if (next !== openaiBody) setOpenaiBody(next)
  }

  const [openaiSending, setOpenaiSending] = useState(false)
  const [openaiHttpStatus, setOpenaiHttpStatus] = useState<number | null>(null)
  const [openaiResponseText, setOpenaiResponseText] = useState('')
  const [openaiErr, setOpenaiErr] = useState<string | null>(null)

  const openaiPreviewSrc = useMemo(() => {
    try {
      return tryParseOpenAiImagePreview(JSON.parse(openaiResponseText) as unknown)
    } catch {
      return null
    }
  }, [openaiResponseText])

  async function sendOpenAIImage() {
    setOpenaiSending(true)
    setOpenaiErr(null)
    setOpenaiResponseText('')
    setOpenaiHttpStatus(null)
    const base = originOrBase.replace(/\/$/, '')
    let payload: object
    try {
      payload = JSON.parse(openaiBody) as object
    } catch (e) {
      setOpenaiErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setOpenaiSending(false)
      return
    }
    try {
      const res = await fetch(`${base}/images`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setOpenaiHttpStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setOpenaiResponseText(JSON.stringify(j, null, 2))
      } catch {
        setOpenaiResponseText(t)
      }
      if (!res.ok) {
        setOpenaiErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      setOpenaiErr(e instanceof Error ? e.message : String(e))
    } finally {
      setOpenaiSending(false)
    }
  }

  /* --- Gemini POST /v1beta/models/{model}:generateContent --- */
  const geminiPick = geminiImageModels[0]?.id ?? 'gemini-3.1-flash-image'
  const [geminiModel, setGeminiModel] = useState(geminiPick)
  const validGeminiModel = geminiImageModels.some((r) => r.id === geminiModel)
    ? geminiModel
    : geminiPick

  const [geminiBody, setGeminiBody] = useState(defaultGeminiImageGenerateBody)

  const [geminiSending, setGeminiSending] = useState(false)
  const [geminiHttpStatus, setGeminiHttpStatus] = useState<number | null>(null)
  const [geminiResponseText, setGeminiResponseText] = useState('')
  const [geminiErr, setGeminiErr] = useState<string | null>(null)

  const geminiPreviewSrc = useMemo(() => {
    try {
      return walkGeminiInlineData(JSON.parse(geminiResponseText) as unknown)
    } catch {
      return null
    }
  }, [geminiResponseText])

  async function sendGeminiGenerate() {
    setGeminiSending(true)
    setGeminiErr(null)
    setGeminiResponseText('')
    setGeminiHttpStatus(null)
    const base = originOrBase.replace(/\/$/, '')
    let payload: object
    try {
      payload = JSON.parse(geminiBody) as object
    } catch (e) {
      setGeminiErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setGeminiSending(false)
      return
    }
    try {
      const pathSeg = `${encodeURIComponent(validGeminiModel)}:generateContent`
      const res = await fetch(`${base}/v1beta/models/${pathSeg}`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setGeminiHttpStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setGeminiResponseText(JSON.stringify(j, null, 2))
      } catch {
        setGeminiResponseText(t)
      }
      if (!res.ok) {
        setGeminiErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      setGeminiErr(e instanceof Error ? e.message : String(e))
    } finally {
      setGeminiSending(false)
    }
  }

  const openaiOptions =
    openaiImageModels.length > 0
      ? openaiImageModels.map((r) => ({ value: r.id, label: r.id }))
      : [...OPENAI_IMAGE_FALLBACK_IDS].map((id) => ({ value: id, label: id }))

  const geminiOptions =
    geminiImageModels.length > 0
      ? geminiImageModels.map((r) => ({ value: r.id, label: r.id }))
      : [{ value: geminiPick, label: geminiPick }]

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Image</h1>
        <p className="mt-1 text-sm text-slate-500">
          Router surfaces for still-image generation: OpenAI-shaped{' '}
          <code className="text-amber-400/80">POST /images</code> (see{' '}
          <a
            className="text-amber-300/90 hover:underline"
            href="https://developers.openai.com/api/reference/resources/images"
            target="_blank"
            rel="noreferrer"
          >
            OpenAI Images API
          </a>
          ) and Gemini native{' '}
          <code className="text-violet-400/80">POST /v1beta/models/&lt;id&gt;:generateContent</code>{' '}
          (
          <a
            className="text-violet-300/90 hover:underline"
            href="https://ai.google.dev/gemini-api/docs/image-generation#rest"
            target="_blank"
            rel="noreferrer"
          >
            Gemini image generation REST
          </a>
          ). API keys:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          . Models:{' '}
          <Link className="text-slate-300/90 hover:underline" to="../models">
            Models
          </Link>
          (capability <code className="text-slate-500">image</code>).
        </p>
      </div>

      <div
        className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
        role="tablist"
        aria-label="Image API surface"
      >
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'openai'}
          onClick={() => setSurfaceTab('openai')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'openai'
              ? 'border-amber-500/50 bg-amber-950/35 text-amber-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <ImageIcon className="h-4 w-4 shrink-0" />
          OpenAI Image API
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'gemini'}
          onClick={() => setSurfaceTab('gemini')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'gemini'
              ? 'border-violet-500/50 bg-violet-950/30 text-violet-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Sparkles className="h-4 w-4 shrink-0" />
          Gemini native image API
        </button>
      </div>

      {modelsErr ? (
        <p className="flex items-start gap-2 text-xs text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          Could not load image models: {modelsErr}. Fallback ids may not match your router.
        </p>
      ) : null}

      {surfaceTab === 'openai' ? (
        <div className="space-y-6" role="tabpanel">
          <div className="rounded-xl border border-amber-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-amber-200/95">OpenAI Images · POST /images</h2>
            <p className="mt-2 text-xs text-slate-500">
              Maps to upstream OpenAI <code className="text-slate-400">/v1/images/generations</code>{' '}
              for models that advertise <code className="text-slate-400">openai_images</code>.
              Request schema matches{' '}
              <a
                className="text-amber-300/85 hover:underline"
                href="https://platform.openai.com/docs/api-reference/images/create"
                target="_blank"
                rel="noreferrer"
              >
                Images create
              </a>
              .
            </p>
            <div className="mt-3 max-w-md">
              <label className="text-xs font-medium text-slate-500" htmlFor="dash-openai-img-model">
                Model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="dash-openai-img-model"
                  value={validOpenaiModel}
                  onChange={(id) => {
                    setOpenaiModel(id)
                    setOpenaiBody((b) => setOpenAIImageModelInJson(b, id))
                  }}
                  options={openaiOptions}
                  className="focus:border-amber-500/50"
                />
              </div>
            </div>
            <p className="mt-2 font-mono text-[11px] text-slate-500">{originOrBase}/images</p>
            <label
              className="mt-3 block text-xs font-medium text-slate-500"
              htmlFor="dash-openai-img-body"
            >
              JSON body
            </label>
            <textarea
              id="dash-openai-img-body"
              value={openaiBody}
              onChange={(e) => setOpenaiBody(e.target.value)}
              rows={14}
              spellCheck={false}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-amber-500/50 focus:outline-none"
            />
            <div className="mt-3 flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => void sendOpenAIImage()}
                disabled={openaiSending}
                className="inline-flex items-center gap-2 rounded-md border border-amber-500/40 bg-amber-950/25 px-4 py-2 text-sm font-medium text-amber-100 hover:bg-amber-900/35 disabled:opacity-50"
              >
                {openaiSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() => setOpenaiBody(defaultOpenAIImageBody(validOpenaiModel))}
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Reset template
              </button>
            </div>
          </div>

          <div className="rounded-xl border border-amber-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {openaiErr ? <p className="mt-2 text-sm text-amber-300/90">{openaiErr}</p> : null}
            {openaiHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {openaiHttpStatus}</p>
            ) : null}
            {openaiPreviewSrc ? (
              <img
                src={openaiPreviewSrc}
                alt=""
                className="mt-3 max-h-80 w-auto max-w-full rounded-md border border-amber-500/25 bg-slate-950"
              />
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {openaiResponseText || (openaiSending ? '…' : '—')}
            </pre>
          </div>
        </div>
      ) : null}

      {surfaceTab === 'gemini' ? (
        <div className="space-y-6" role="tabpanel">
          <div className="rounded-xl border border-violet-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-violet-200/95">
              Gemini native · POST /v1beta/models/&lt;logicalModel&gt;:generateContent
            </h2>
            <p className="mt-2 text-xs text-slate-500">
              Body follows the{' '}
              <a
                className="text-violet-300/90 hover:underline"
                href="https://ai.google.dev/gemini-api/docs/image-generation#rest"
                target="_blank"
                rel="noreferrer"
              >
                Gemini image generation
              </a>{' '}
              REST shape (for example{' '}
              <code className="text-slate-400">generationConfig.responseModalities</code>). Pick a
              logical model listed for <code className="text-slate-400">gemini_native</code> with
              the <code className="text-slate-400">image</code> capability.
            </p>
            <div className="mt-3 max-w-md">
              <label className="text-xs font-medium text-slate-500" htmlFor="dash-gemini-img-model">
                Logical model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="dash-gemini-img-model"
                  value={validGeminiModel}
                  onChange={setGeminiModel}
                  options={geminiOptions}
                  className="focus:border-violet-500/50"
                />
              </div>
            </div>
            <p className="mt-2 font-mono text-[11px] text-slate-500">
              POST {originOrBase}/v1beta/models/{validGeminiModel}:generateContent
            </p>
            <label
              className="mt-3 block text-xs font-medium text-slate-500"
              htmlFor="dash-gemini-img-body"
            >
              JSON body
            </label>
            <textarea
              id="dash-gemini-img-body"
              value={geminiBody}
              onChange={(e) => setGeminiBody(e.target.value)}
              rows={14}
              spellCheck={false}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-violet-500/50 focus:outline-none"
            />
            <div className="mt-3 flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => void sendGeminiGenerate()}
                disabled={geminiSending}
                className="inline-flex items-center gap-2 rounded-md border border-violet-500/40 bg-violet-950/25 px-4 py-2 text-sm font-medium text-violet-100 hover:bg-violet-900/35 disabled:opacity-50"
              >
                {geminiSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() => setGeminiBody(defaultGeminiImageGenerateBody())}
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Reset template
              </button>
            </div>
          </div>

          <div className="rounded-xl border border-violet-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {geminiErr ? <p className="mt-2 text-sm text-amber-300/90">{geminiErr}</p> : null}
            {geminiHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {geminiHttpStatus}</p>
            ) : null}
            {geminiPreviewSrc ? (
              <img
                src={geminiPreviewSrc}
                alt=""
                className="mt-3 max-h-80 w-auto max-w-full rounded-md border border-violet-500/25 bg-slate-950"
              />
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {geminiResponseText || (geminiSending ? '…' : '—')}
            </pre>
          </div>
        </div>
      ) : null}
    </div>
  )
}
