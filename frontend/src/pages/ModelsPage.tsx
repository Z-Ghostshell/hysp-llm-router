import { useCallback, useEffect, useState } from 'react'
import { AlertCircle, LayoutList, Loader2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  fetchEmbeddingModels,
  fetchRealtimeModels,
  fetchRouterModels,
  type InboundClientAPI,
  type ModelsListResponse,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import { ttsModelBadges } from '../utils/audioSurfaces'

type ModelRow = ModelsListResponse['data'][number]

function sortModelRows(rows: ModelRow[]): ModelRow[] {
  return [...rows].sort((a, b) => a.id.localeCompare(b.id))
}

function inboundApiChipClass(id: string): string {
  switch (id) {
    case 'openai_chat':
      return 'border-cyan-500/35 bg-cyan-950/50 text-cyan-200/95'
    case 'openai_responses':
      return 'border-teal-500/35 bg-teal-950/45 text-teal-100/90'
    case 'anthropic_messages':
      return 'border-amber-500/35 bg-amber-950/40 text-amber-100/90'
    case 'gemini_native':
      return 'border-sky-500/35 bg-sky-950/45 text-sky-100/90'
    case 'openai_realtime':
      return 'border-violet-500/35 bg-violet-950/45 text-violet-100/90'
    case 'openai_audio_speech':
      return 'border-orange-500/35 bg-orange-950/45 text-orange-100/90'
    case 'openai_audio_transcriptions':
      return 'border-amber-500/35 bg-amber-950/40 text-amber-100/90'
    case 'openai_embeddings':
      return 'border-indigo-500/35 bg-indigo-950/45 text-indigo-100/90'
    case 'openai_embeddings_vertex':
      return 'border-emerald-500/35 bg-emerald-950/40 text-emerald-100/90'
    case 'openai_videos':
      return 'border-rose-500/35 bg-rose-950/45 text-rose-100/90'
    case 'ltx_native':
      return 'border-pink-500/35 bg-pink-950/40 text-pink-100/90'
    case 'mistral_ocr':
      return 'border-lime-500/35 bg-lime-950/45 text-lime-100/90'
    default:
      return 'border-slate-500/35 bg-slate-800/60 text-slate-200/90'
  }
}

function inputModalityBadges(row: ModelRow): string[] {
  const mods = new Set(row.input_modalities ?? [])
  const badges: string[] = []
  if (mods.has('image')) {
    badges.push('Vision')
  }
  if (mods.has('audio')) {
    badges.push('Audio')
  }
  if (mods.has('video')) {
    badges.push('Video')
  }
  return badges
}

function modelFeatureBadges(row: ModelRow): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const b of [...inputModalityBadges(row), ...ttsModelBadges(row)]) {
    if (seen.has(b)) continue
    seen.add(b)
    out.push(b)
  }
  return out
}

function ModelFeatureBadges({ row }: { row: ModelRow }) {
  const badges = modelFeatureBadges(row)
  if (badges.length === 0) {
    return null
  }
  return (
    <span className="inline-flex shrink-0 gap-1">
      {badges.map((badge) => (
        <span
          key={badge}
          className="rounded border border-cyan-500/30 bg-cyan-950/45 px-1.5 py-0.5 text-[10px] font-medium leading-tight text-cyan-100/90"
        >
          {badge}
        </span>
      ))}
    </span>
  )
}

function InboundApiChips({ apis }: { apis: InboundClientAPI[] | undefined }) {
  if (!apis?.length) {
    return null
  }
  return (
    <div className="mt-1.5 flex flex-wrap gap-1">
      {apis.map((a) => (
        <span
          key={a.id}
          title={a.label}
          className={`inline-block max-w-full truncate rounded border px-1.5 py-0.5 text-[10px] font-medium leading-tight ${inboundApiChipClass(a.id)}`}
        >
          {a.label}
        </span>
      ))}
    </div>
  )
}

function ModelCatalogBlock({
  title,
  pathLine,
  rows,
  borderClass,
  titleClass,
  footerNote,
}: {
  title: string
  pathLine: string
  rows: ModelRow[]
  borderClass: string
  titleClass: string
  /** Optional hint below the path line (e.g. chat client styles). */
  footerNote?: string
}) {
  return (
    <div className={`rounded-xl border bg-slate-900/50 p-4 ${borderClass}`}>
      <h3 className={`text-sm font-medium ${titleClass}`}>{title}</h3>
      <p className="mt-0.5 font-mono text-[11px] text-slate-500">{pathLine}</p>
      {footerNote ? (
        <p className="mt-1.5 text-[11px] leading-snug text-slate-500">{footerNote}</p>
      ) : null}
      {rows.length === 0 ? (
        <p className="mt-3 text-xs text-slate-500">No models in this catalog yet.</p>
      ) : (
        <ul className="mt-3 divide-y divide-slate-800/80 rounded-lg border border-slate-700/40">
          {rows.map((m) => (
            <li key={m.id} className="px-3 py-2 text-xs">
              <div className="flex items-center gap-2">
                <span className="min-w-0 font-mono text-slate-200">{m.id}</span>
                <ModelFeatureBadges row={m} />
              </div>
              <InboundApiChips apis={m.inbound_client_apis} />
              {((m.accounts?.length ?? 0) > 0 || (m.capabilities?.length ?? 0) > 0) && (
                <div className="mt-0.5 text-[11px] text-slate-500">
                  {(m.accounts?.length ?? 0) > 0 ? (
                    <span>accounts: {(m.accounts ?? []).join(', ')}</span>
                  ) : null}
                  {(m.accounts?.length ?? 0) > 0 && (m.capabilities?.length ?? 0) > 0
                    ? ' · '
                    : null}
                  {(m.capabilities?.length ?? 0) > 0 ? (
                    <span>{(m.capabilities ?? []).join(', ')}</span>
                  ) : null}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function hasCapability(row: ModelRow, cap: string): boolean {
  return (row.capabilities ?? []).includes(cap)
}

/** Chat (HTTP) catalog: text + chat-audio (gpt-audio*); omit image/video and pure-audio tools (TTS/STT). */
function chatOnlyRows(rows: ModelRow[]): ModelRow[] {
  return rows.filter(
    (m) =>
      !hasCapability(m, 'image') &&
      !hasCapability(m, 'video') &&
      !(hasCapability(m, 'audio') && !hasCapability(m, 'chat')),
  )
}

export default function ModelsPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [chatCatalog, setChatCatalog] = useState<ModelRow[]>([])
  const [imageCatalog, setImageCatalog] = useState<ModelRow[]>([])
  const [audioCatalog, setAudioCatalog] = useState<ModelRow[]>([])
  const [videoCatalog, setVideoCatalog] = useState<ModelRow[]>([])
  const [ocrCatalog, setOcrCatalog] = useState<ModelRow[]>([])
  const [embedCatalog, setEmbedCatalog] = useState<ModelRow[]>([])
  const [realtimeCatalog, setRealtimeCatalog] = useState<ModelRow[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)
  const [modelsLoading, setModelsLoading] = useState(false)

  const loadModels = useCallback(async () => {
    setModelsLoading(true)
    setModelsErr(null)
    try {
      const list = await fetchRouterModels(routerBaseURL, { capability: 'chat', apiEnv })
      setChatCatalog(sortModelRows(chatOnlyRows(list.data)))
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setChatCatalog([])
    }
    try {
      const img = await fetchRouterModels(routerBaseURL, { capability: 'image', apiEnv })
      setImageCatalog(sortModelRows(img.data))
    } catch {
      setImageCatalog([])
    }
    try {
      const aud = await fetchRouterModels(routerBaseURL, { capability: 'audio', apiEnv })
      setAudioCatalog(sortModelRows(aud.data))
    } catch {
      setAudioCatalog([])
    }
    try {
      const vid = await fetchRouterModels(routerBaseURL, { capability: 'video', apiEnv })
      setVideoCatalog(sortModelRows(vid.data))
    } catch {
      setVideoCatalog([])
    }
    try {
      const ocr = await fetchRouterModels(routerBaseURL, { capability: 'ocr', apiEnv })
      setOcrCatalog(sortModelRows(ocr.data))
    } catch {
      setOcrCatalog([])
    }
    try {
      const em = await fetchEmbeddingModels(routerBaseURL, { apiEnv })
      setEmbedCatalog(sortModelRows(em.data))
    } catch {
      setEmbedCatalog([])
    }
    try {
      const rt = await fetchRealtimeModels(routerBaseURL, { apiEnv })
      setRealtimeCatalog(sortModelRows(rt.data))
    } catch {
      setRealtimeCatalog([])
    } finally {
      setModelsLoading(false)
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / env change
    void loadModels()
  }, [loadModels])

  const origin = routerBaseURL || window.location.origin

  return (
    <div className="animate-fade-in mx-auto max-w-6xl space-y-4">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Models</h1>
        <p className="mt-1 text-sm text-slate-500">
          Router model catalogs for{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../chat">
            Chat
          </Link>{' '}
          (HTTP),{' '}
          <Link className="text-emerald-400/90 hover:underline" to="../audio">
            Audio
          </Link>{' '}
          (TTS/STT),{' '}
          <Link className="text-rose-400/90 hover:underline" to="../video">
            Video
          </Link>
          ,{' '}
          <Link className="text-lime-400/90 hover:underline" to="../ocr">
            OCR
          </Link>
          , and{' '}
          <Link className="text-violet-400/90 hover:underline" to="../realtime">
            Realtime
          </Link>
          . Inbound auth:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          .
        </p>
      </div>

      <div className="rounded-xl border border-slate-600/40 bg-slate-900/50 p-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
              <LayoutList className="h-4 w-4 text-slate-400" />
              Catalogs
            </h2>
            <p className="mt-0.5 text-xs text-slate-500">
              Fetches use the same router API key as other dashboard pages.
            </p>
          </div>
          <button
            type="button"
            onClick={() => void loadModels()}
            disabled={modelsLoading}
            className="inline-flex items-center gap-1.5 rounded-md border border-cyan-500/30 px-2.5 py-1.5 text-xs text-cyan-200 hover:bg-cyan-950/40 disabled:opacity-50"
          >
            {modelsLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
            Refresh catalogs
          </button>
        </div>
        {modelsErr ? (
          <p className="mt-3 flex items-start gap-2 text-xs text-amber-300/90">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            {modelsErr} (chat list may be empty until the request succeeds.)
          </p>
        ) : null}
      </div>

      <div className="grid gap-4 lg:grid-cols-3">
        <ModelCatalogBlock
          title="Chat (HTTP)"
          pathLine={`${origin}/v1/models?capability=chat`}
          rows={chatCatalog}
          borderClass="border-cyan-500/15"
          titleClass="text-cyan-200/95"
          footerNote="OpenAI-compatible POST /v1/chat/completions and POST /v1/responses (openai providers), Anthropic Messages, and Gemini native :generateContent. Lists text chat models plus chat-audio (gpt-audio-*). Image, video, and speech/STT-only models appear in the catalogs below."
        />
        <ModelCatalogBlock
          title="Realtime (WebSocket)"
          pathLine={`${origin}/v1/models?capability=realtime`}
          rows={realtimeCatalog}
          borderClass="border-violet-500/15"
          titleClass="text-violet-200/95"
        />
        <ModelCatalogBlock
          title="Embeddings"
          pathLine={`${origin}/v1/models?capability=embedding`}
          rows={embedCatalog}
          borderClass="border-indigo-500/15"
          titleClass="text-indigo-200/95"
        />
      </div>

      <div className="grid gap-4 lg:grid-cols-2 xl:grid-cols-4">
        <ModelCatalogBlock
          title="Image"
          pathLine={`${origin}/v1/models?capability=image`}
          rows={imageCatalog}
          borderClass="border-fuchsia-500/15"
          titleClass="text-fuchsia-200/95"
          footerNote="Image generation (e.g. Gemini Flash Image) via Gemini native :generateContent. Listed models also have the chat capability; they are split out here for visibility."
        />
        <ModelCatalogBlock
          title="Audio"
          pathLine={`${origin}/v1/models?capability=audio`}
          rows={audioCatalog}
          borderClass="border-orange-500/15"
          titleClass="text-orange-200/95"
          footerNote="Speech APIs on openai routing: POST /v1/audio/speech (TTS), POST /v1/audio/transcriptions (STT), and chat-audio models (e.g. gpt-audio-*). Instruct badge marks TTS models that accept a free-form delivery prompt (Volcengine Ark / gpt-4o-*-tts)."
        />
        <ModelCatalogBlock
          title="Video"
          pathLine={`${origin}/v1/models?capability=video`}
          rows={videoCatalog}
          borderClass="border-rose-500/15"
          titleClass="text-rose-200/95"
          footerNote="Video-capable logical models (Veo, LTX, etc.). Try requests on the Video page: OpenAI /v1/videos, LTX /v1/native/ltx/…, and Gemini predictLongRunning / fetchPredictOperation."
        />
        <ModelCatalogBlock
          title="OCR"
          pathLine={`${origin}/v1/models?capability=ocr`}
          rows={ocrCatalog}
          borderClass="border-lime-500/15"
          titleClass="text-lime-200/95"
          footerNote="Document AI OCR (e.g. mistral-ocr-4-0) via POST /v1/ocr. Upload PDF or images on the OCR page."
        />
      </div>
    </div>
  )
}
