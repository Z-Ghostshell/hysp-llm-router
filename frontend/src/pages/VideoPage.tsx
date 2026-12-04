import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertCircle,
  Clapperboard,
  Download,
  Film,
  Images,
  Loader2,
  Play,
  Terminal,
  X,
} from 'lucide-react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  type DashboardApiEnv,
  type ModelsListResponse,
  fetchRouterModels,
  getStoredRouterApiKey,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import ChatVisionImagePanel from '../components/ChatVisionImagePanel'
import DashboardSelect, { type DashboardSelectOption } from '../components/DashboardSelect'
import { useChatMediaSlot } from '../hooks/useChatMediaSlot'
import { readChatMediaFile, validateChatMediaFile } from '../utils/chatSurfaces'

type ModelRow = ModelsListResponse['data'][number]

type VideoSurfaceTab = 'openai' | 'ltx' | 'veo' | 'h3'

function isVideoSurfaceTab(v: string | null): v is VideoSurfaceTab {
  return v === 'openai' || v === 'ltx' || v === 'veo' || v === 'h3'
}

type H3ModeId = 't2v' | 'i2va' | 'r2va'

/** nexus RTX 4070 Ti SUPER 16GB, turbo 5s clip. `oom` = CUDA OOM on that mode. */
type H3ModeRun =
  { status: 'ok'; clipSeconds: number; wallSeconds: number; peakVramGb: number } | { status: 'oom' }

type H3Canvas = {
  id: string
  aspect: string
  note?: string
  runs?: Partial<Record<H3ModeId, H3ModeRun>>
}

const H3_DEFAULT_RESOLUTION = '864x480'
const H3_DURATIONS = [4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15] as const
const H3_DEFAULT_DURATION = 5
const H3_SWEEP_CLIP_SECONDS = 5
const H3_MODE_ORDER: H3ModeId[] = ['t2v', 'i2va', 'r2va']
const H3_MODE_LABEL: Record<H3ModeId, string> = {
  t2v: 'T2V',
  i2va: 'I2VA',
  r2va: 'R2VA',
}

function h3Run(wallSeconds: number, peakVramGb: number): H3ModeRun {
  return { status: 'ok', clipSeconds: H3_SWEEP_CLIP_SECONDS, wallSeconds, peakVramGb }
}

function h3ModeFromRole(role: H3ImageRole): H3ModeId {
  if (role === 'i2va') return 'i2va'
  if (role === 'reference_image') return 'r2va'
  return 't2v'
}

function h3RunBadge(mode: H3ModeId, run: H3ModeRun | undefined): string | undefined {
  if (!run) return undefined
  const name = H3_MODE_LABEL[mode]
  if (run.status === 'oom') return `${name} 16GB OOM`
  return `${name} ~${run.wallSeconds}s`
}

function h3RunHint(mode: H3ModeId, run: H3ModeRun | undefined): string {
  const name = H3_MODE_LABEL[mode]
  if (!run) return `${name}: not timed`
  if (run.status === 'oom') return `${name}: 16GB OOM`
  return `${name}: ${run.clipSeconds}s clip · ~${run.wallSeconds}s · peak ~${run.peakVramGb}GB`
}

/**
 * Official Comfy grid + 4:3 / 1:1 / 3:4. Times are turbo 5s through the h3-api HTTP API on nexus 16GB
 * (2026-12-03: torch cu130, int8_convrot DiT, SageAttention). Modes alternate per canvas, so each run
 * includes swapping between the FL2VA and Ref2VA DiT.
 */
const H3_LOCAL_CANVASES: H3Canvas[] = [
  {
    id: '736x416',
    aspect: '16:9',
    note: '0.3 MP',
    runs: { t2v: h3Run(36, 15.18), i2va: h3Run(44, 15.21), r2va: h3Run(32, 15.21) },
  },
  {
    id: '864x480',
    aspect: '16:9',
    note: '480P',
    runs: { t2v: h3Run(64, 15.18), i2va: h3Run(64, 15.21), r2va: h3Run(44, 15.21) },
  },
  {
    id: '960x544',
    aspect: '16:9',
    note: '0.5 MP',
    runs: { t2v: h3Run(72, 15.19), i2va: h3Run(80, 15.22), r2va: h3Run(48, 15.21) },
  },
  {
    id: '1056x608',
    aspect: '16:9',
    note: '0.6 MP',
    runs: { t2v: h3Run(97, 15.18), i2va: h3Run(109, 15.2), r2va: h3Run(60, 15.21) },
  },
  {
    id: '1152x640',
    aspect: '16:9',
    note: '0.7 MP',
    runs: { t2v: h3Run(108, 15.15), i2va: h3Run(125, 15.21), r2va: h3Run(68, 15.21) },
  },
  {
    id: '1216x672',
    aspect: '16:9',
    note: '0.8 MP',
    runs: { t2v: h3Run(129, 15.17), i2va: h3Run(145, 15.2), r2va: h3Run(80, 15.18) },
  },
  {
    id: '1280x736',
    aspect: '16:9',
    note: '0.9 MP',
    runs: { t2v: h3Run(153, 15.08), i2va: h3Run(178, 15.2), r2va: h3Run(92, 15.09) },
  },
  {
    id: '1344x768',
    aspect: '16:9',
    note: 'native',
    runs: { t2v: h3Run(169, 15.21), i2va: h3Run(197, 15.19), r2va: h3Run(100, 15.16) },
  },
  {
    id: '416x736',
    aspect: '9:16',
    note: '0.3 MP',
    runs: { t2v: h3Run(44, 15.19), i2va: h3Run(44, 15.21), r2va: h3Run(32, 15.17) },
  },
  {
    id: '480x864',
    aspect: '9:16',
    note: '480P',
    runs: { t2v: h3Run(64, 15.18), i2va: h3Run(64, 15.24), r2va: h3Run(44, 15.18) },
  },
  {
    id: '544x960',
    aspect: '9:16',
    note: '0.5 MP',
    runs: { t2v: h3Run(72, 15.18), i2va: h3Run(76, 15.18), r2va: h3Run(48, 15.21) },
  },
  {
    id: '608x1056',
    aspect: '9:16',
    note: '0.6 MP',
    runs: { t2v: h3Run(97, 15.18), i2va: h3Run(109, 15.2), r2va: h3Run(60, 15.24) },
  },
  {
    id: '640x1152',
    aspect: '9:16',
    note: '0.7 MP',
    runs: { t2v: h3Run(108, 15.19), i2va: h3Run(125, 15.21), r2va: h3Run(68, 15.16) },
  },
  {
    id: '672x1216',
    aspect: '9:16',
    note: '0.8 MP',
    runs: { t2v: h3Run(129, 15.17), i2va: h3Run(145, 15.2), r2va: h3Run(80, 15.18) },
  },
  {
    id: '736x1280',
    aspect: '9:16',
    note: '0.9 MP',
    runs: { t2v: h3Run(152, 15.08), i2va: h3Run(178, 15.2), r2va: h3Run(92, 15.09) },
  },
  {
    id: '768x1344',
    aspect: '9:16',
    note: 'native',
    runs: { t2v: h3Run(169, 15.21), i2va: h3Run(197, 15.19), r2va: h3Run(104, 15.16) },
  },
  {
    id: '640x640',
    aspect: '1:1',
    runs: { t2v: h3Run(56, 15.19), i2va: h3Run(56, 15.21), r2va: h3Run(36, 15.21) },
  },
  {
    id: '640x480',
    aspect: '4:3',
    runs: { t2v: h3Run(48, 15.17), i2va: h3Run(44, 15.21), r2va: h3Run(32, 15.17) },
  },
  {
    id: '480x640',
    aspect: '3:4',
    runs: { t2v: h3Run(48, 15.17), i2va: h3Run(44, 15.21), r2va: h3Run(36, 15.21) },
  },
]

function h3CanvasOption(canvas: H3Canvas): DashboardSelectOption {
  const bits = [canvas.id, canvas.aspect]
  if (canvas.note) bits.push(canvas.note)
  if (canvas.id === H3_DEFAULT_RESOLUTION) bits.push('default')
  const badges = H3_MODE_ORDER.map((mode) => h3RunBadge(mode, canvas.runs?.[mode])).filter(
    (b): b is string => Boolean(b),
  )
  return {
    value: canvas.id,
    label: bits.join(' · '),
    badges: badges.length ? badges : undefined,
  }
}

const H3_CANVAS_OPTIONS = H3_LOCAL_CANVASES.map(h3CanvasOption)
const H3_CANVAS_BY_ID = new Map(H3_LOCAL_CANVASES.map((c) => [c.id, c]))
type H3Quality = 'turbo' | 'base'

type H3ImageRole = 'none' | 'i2va' | 'reference_image'
type H3KeyframeRole = 'first_frame' | 'last_frame'

const H3_REF_SLOTS = 3

const LTX_SEGMENTS = [
  'text-to-video',
  'image-to-video',
  'audio-to-video',
  'extend',
  'retake',
] as const

type LTXSegment = (typeof LTX_SEGMENTS)[number]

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

function headersWithAffinity(apiEnv: DashboardApiEnv, affinity: string): Record<string, string> {
  const h = authHeaders(apiEnv)
  const a = affinity.trim()
  if (a) {
    h['X-Route-Affinity'] = a
  }
  return h
}

function downloadHeaders(apiEnv: DashboardApiEnv, affinity: string): Record<string, string> {
  const h = headersWithAffinity(apiEnv, affinity)
  delete h['Content-Type']
  return h
}

const H3_POLL_MS = 2500

function sleepMs(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) {
      resolve()
      return
    }
    const t = window.setTimeout(resolve, ms)
    signal?.addEventListener(
      'abort',
      () => {
        window.clearTimeout(t)
        resolve()
      },
      { once: true },
    )
  })
}

function isAbortError(e: unknown): boolean {
  return e instanceof DOMException ? e.name === 'AbortError' : false
}

type H3QueryBody = {
  status?: string
  file_id?: string
  base_resp?: { status_code?: number; status_msg?: string }
}

/** Object URL that is revoked on replace/unmount, without a state-clearing effect. */
function useRevocableObjectUrl(): {
  url: string | null
  setUrl: (next: string | null) => void
  clear: () => void
} {
  const [url, setUrlState] = useState<string | null>(null)
  const ref = useRef<string | null>(null)
  const setUrl = useCallback((next: string | null) => {
    if (ref.current && ref.current !== next) {
      URL.revokeObjectURL(ref.current)
    }
    ref.current = next
    setUrlState(next)
  }, [])
  const clear = useCallback(() => setUrl(null), [setUrl])
  useEffect(
    () => () => {
      if (ref.current) URL.revokeObjectURL(ref.current)
    },
    [],
  )
  return { url, setUrl, clear }
}

function defaultOpenAIVideoBody(model: string): string {
  return JSON.stringify(
    {
      model,
      prompt: 'A short cinematic clip of waves at sunset.',
      size: '1280x720',
      seconds: '8',
    },
    null,
    2,
  )
}

/** Defaults match Lightricks LTX (https://docs.ltx.video/models). Omitting fps makes the vendor use OpenAPI default 24, which is invalid for LTX-2 models (ltx-2-fast): they need 25 or 50 at 1080p. We set fps 25 so templates work for both LTX-2 and LTX-2.3 at 1920x1080. */
function defaultLTXBody(model: string, segment: LTXSegment): string {
  switch (segment) {
    case 'text-to-video':
      return JSON.stringify(
        {
          model,
          prompt: 'A calm ocean horizon at golden hour.',
          duration: 8,
          resolution: '1920x1080',
          fps: 25,
        },
        null,
        2,
      )
    case 'image-to-video':
      return JSON.stringify(
        {
          model,
          image_uri: 'https://example.com/image.jpg',
          prompt: 'Subtle motion that fits the still image.',
          duration: 8,
          resolution: '1920x1080',
          fps: 25,
        },
        null,
        2,
      )
    case 'audio-to-video':
      return JSON.stringify(
        {
          model,
          audio_uri: 'https://example.com/audio.wav',
          image_uri: 'https://example.com/image.jpg',
          prompt: 'Match the mood of the soundtrack.',
          resolution: '1920x1080',
        },
        null,
        2,
      )
    case 'extend':
      return JSON.stringify(
        {
          model,
          video_uri: 'https://example.com/input.mp4',
          prompt: 'Continue the motion smoothly.',
          duration: 5,
          mode: 'end',
        },
        null,
        2,
      )
    case 'retake':
      return JSON.stringify(
        {
          model,
          video_uri: 'https://example.com/input.mp4',
          prompt: 'Replace this segment per the prompt.',
          start_time: 0,
          duration: 5,
          mode: 'replace_audio_and_video',
        },
        null,
        2,
      )
    default: {
      const _x: never = segment
      return JSON.stringify({ model, segment: _x }, null, 2)
    }
  }
}

function defaultH3Body(
  model: string,
  resolution: string,
  role: H3ImageRole,
  duration: number = H3_DEFAULT_DURATION,
  quality: H3Quality = 'turbo',
): string {
  const content: Record<string, unknown>[] = [
    { type: 'text', text: 'A woman walks through a quiet Tokyo alley at dusk.' },
  ]
  if (role === 'reference_image') {
    content[0] = {
      type: 'text',
      text: 'The person in <Picture 1> walks through a quiet Tokyo alley at dusk.',
    }
  }
  return JSON.stringify(
    {
      model,
      content,
      duration,
      resolution,
      quality,
    },
    null,
    2,
  )
}

function parseH3Json(raw: string): Record<string, unknown> | null {
  try {
    const j = JSON.parse(raw) as unknown
    if (j && typeof j === 'object' && !Array.isArray(j)) {
      return j as Record<string, unknown>
    }
  } catch {
    /* invalid */
  }
  return null
}

function isH3ImagePart(p: unknown): p is Record<string, unknown> {
  return Boolean(p && typeof p === 'object' && (p as { type?: string }).type === 'image_url')
}

function h3ImageRoleOf(part: Record<string, unknown>): string {
  return typeof part.role === 'string' && part.role.trim() ? part.role.trim() : 'first_frame'
}

function patchH3Controls(
  raw: string,
  model: string,
  resolution: string,
  duration: number,
  quality: H3Quality,
): string | null {
  const j = parseH3Json(raw)
  if (!j) return null
  j.model = model
  j.resolution = resolution
  j.duration = duration
  j.quality = quality
  return JSON.stringify(j, null, 2)
}

function stripH3Images(raw: string): string | null {
  const j = parseH3Json(raw)
  if (!j) return null
  if (Array.isArray(j.content)) {
    j.content = j.content.filter((p) => !isH3ImagePart(p))
  }
  return JSON.stringify(j, null, 2)
}

function upsertH3ImagePart(raw: string, role: H3KeyframeRole, dataUrl: string): string {
  const j = parseH3Json(raw) ?? {}
  const content = Array.isArray(j.content) ? [...j.content] : []
  const next = {
    type: 'image_url',
    image_url: { url: dataUrl },
    role,
  }
  const idx = content.findIndex((p) => isH3ImagePart(p) && h3ImageRoleOf(p) === role)
  if (idx >= 0) {
    content[idx] = next
  } else {
    content.push(next)
  }
  j.content = content
  return JSON.stringify(j, null, 2)
}

function removeH3ImagePart(raw: string, role: H3KeyframeRole): string {
  const j = parseH3Json(raw)
  if (!j || !Array.isArray(j.content)) return raw
  j.content = j.content.filter((p) => !(isH3ImagePart(p) && h3ImageRoleOf(p) === role))
  return JSON.stringify(j, null, 2)
}

function h3RefDataUrls(raw: string): (string | null)[] {
  const j = parseH3Json(raw)
  const slots: (string | null)[] = Array.from({ length: H3_REF_SLOTS }, () => null)
  if (!j || !Array.isArray(j.content)) return slots
  let i = 0
  for (const p of j.content) {
    if (!isH3ImagePart(p) || h3ImageRoleOf(p) !== 'reference_image') continue
    const url = (p.image_url as { url?: string } | undefined)?.url
    if (i < H3_REF_SLOTS) slots[i] = typeof url === 'string' ? url : null
    i += 1
  }
  return slots
}

function setH3RefImages(raw: string, slots: (string | null)[]): string {
  const j = parseH3Json(raw) ?? {}
  const rest = Array.isArray(j.content)
    ? j.content.filter((p) => !(isH3ImagePart(p) && h3ImageRoleOf(p) === 'reference_image'))
    : []
  for (const url of slots) {
    if (!url) continue
    rest.push({
      type: 'image_url',
      image_url: { url },
      role: 'reference_image',
    })
  }
  j.content = rest
  return JSON.stringify(j, null, 2)
}

function defaultVeoPredictBody(): string {
  return JSON.stringify(
    {
      instances: [{ prompt: 'A teal coupe driving through the desert at dusk.' }],
      parameters: {
        sampleCount: 1,
        durationSeconds: 8,
        aspectRatio: '16:9',
      },
    },
    null,
    2,
  )
}

export default function VideoPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [searchParams, setSearchParams] = useSearchParams()
  const rawTab = searchParams.get('tab')
  const surfaceTab: VideoSurfaceTab = isVideoSurfaceTab(rawTab) ? rawTab : 'openai'

  function setSurfaceTab(tab: VideoSurfaceTab) {
    const next = new URLSearchParams(searchParams)
    if (tab === 'openai') {
      next.delete('tab')
    } else {
      next.set('tab', tab)
    }
    setSearchParams(next, { replace: true })
  }

  const [videoRows, setVideoRows] = useState<ModelRow[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)

  const openaiVideoModels = useMemo(
    () => videoRows.filter((r) => hasInboundApi(r, 'openai_videos')),
    [videoRows],
  )
  const ltxModels = useMemo(
    () => videoRows.filter((r) => hasInboundApi(r, 'ltx_native')),
    [videoRows],
  )
  const veoNativeModels = useMemo(
    () =>
      videoRows.filter((r) => hasInboundApi(r, 'gemini_native') && rowHasCapability(r, 'video')),
    [videoRows],
  )
  const h3Models = useMemo(
    () => videoRows.filter((r) => hasInboundApi(r, 'minimax_video')),
    [videoRows],
  )

  const loadModels = useCallback(async () => {
    setModelsErr(null)
    try {
      const list = await fetchRouterModels(routerBaseURL, { capability: 'video', apiEnv })
      setVideoRows([...list.data].sort((a, b) => a.id.localeCompare(b.id)))
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setVideoRows([])
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- load on mount / env
    void loadModels()
  }, [loadModels])

  const originOrBase =
    routerBaseURL || (typeof window !== 'undefined' ? window.location.origin : '')

  /* --- OpenAI /v1/videos --- */
  const openaiPick = openaiVideoModels[0]?.id ?? 'veo-3.1-generate-001'
  const [openaiModel, setOpenaiModel] = useState(openaiPick)
  const validOpenaiModel = openaiVideoModels.some((r) => r.id === openaiModel)
    ? openaiModel
    : openaiPick

  const [openaiBody, setOpenaiBody] = useState(() => defaultOpenAIVideoBody(openaiPick))
  const [openaiBodySyncedModel, setOpenaiBodySyncedModel] = useState(validOpenaiModel)

  if (validOpenaiModel !== openaiBodySyncedModel) {
    setOpenaiBodySyncedModel(validOpenaiModel)
    let next = defaultOpenAIVideoBody(validOpenaiModel)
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
  const [openaiAffinity, setOpenaiAffinity] = useState('')
  const [videoId, setVideoId] = useState('')
  const [openaiLastCreateText, setOpenaiLastCreateText] = useState('')
  const [openaiPollText, setOpenaiPollText] = useState('')
  const [openaiPollStatus, setOpenaiPollStatus] = useState<number | null>(null)
  const [openaiErr, setOpenaiErr] = useState<string | null>(null)
  const contentPreview = useRevocableObjectUrl()
  const [contentLoading, setContentLoading] = useState(false)

  async function openaiCreate() {
    setOpenaiErr(null)
    setOpenaiSending(true)
    contentPreview.clear()
    try {
      const base = originOrBase.replace(/\/$/, '')
      let payload: object
      try {
        payload = JSON.parse(openaiBody) as object
      } catch {
        throw new Error('OpenAI video JSON is invalid')
      }
      const res = await fetch(`${base}/v1/videos`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      const aff = res.headers.get('X-Route-Affinity') ?? ''
      setOpenaiAffinity(aff)
      const t = await res.text()
      setOpenaiLastCreateText(t)
      try {
        const j = JSON.parse(t) as { id?: string }
        if (typeof j.id === 'string') setVideoId(j.id)
      } catch {
        /* ignore */
      }
      if (!res.ok) {
        setOpenaiErr(`Create failed HTTP ${res.status}`)
      }
    } catch (e) {
      setOpenaiErr(e instanceof Error ? e.message : String(e))
    } finally {
      setOpenaiSending(false)
    }
  }

  async function openaiPoll() {
    setOpenaiErr(null)
    const id = videoId.trim()
    if (!id) {
      setOpenaiErr('No video id yet — run Create first.')
      return
    }
    try {
      const base = originOrBase.replace(/\/$/, '')
      const res = await fetch(`${base}/v1/videos/${encodeURIComponent(id)}`, {
        method: 'GET',
        headers: headersWithAffinity(apiEnv, openaiAffinity),
      })
      setOpenaiPollStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setOpenaiPollText(JSON.stringify(j, null, 2))
      } catch {
        setOpenaiPollText(t)
      }
      if (!res.ok) {
        setOpenaiErr(`Poll failed HTTP ${res.status}`)
      }
    } catch (e) {
      setOpenaiErr(e instanceof Error ? e.message : String(e))
    }
  }

  async function openaiDownloadContent() {
    setOpenaiErr(null)
    const id = videoId.trim()
    if (!id) {
      setOpenaiErr('No video id.')
      return
    }
    contentPreview.clear()
    setContentLoading(true)
    try {
      const base = originOrBase.replace(/\/$/, '')
      const res = await fetch(`${base}/v1/videos/${encodeURIComponent(id)}/content`, {
        method: 'GET',
        headers: downloadHeaders(apiEnv, openaiAffinity),
      })
      if (!res.ok) {
        const t = await res.text()
        throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
      }
      const blob = await res.blob()
      contentPreview.setUrl(URL.createObjectURL(blob))
    } catch (e) {
      setOpenaiErr(e instanceof Error ? e.message : String(e))
    } finally {
      setContentLoading(false)
    }
  }

  /* --- LTX native --- */
  const ltxPick = ltxModels[0]?.id ?? 'ltx-2-fast'
  const [ltxModel, setLtxModel] = useState(ltxPick)
  const validLtxModel = ltxModels.some((r) => r.id === ltxModel) ? ltxModel : ltxPick

  const [ltxSegment, setLtxSegment] = useState<LTXSegment>('text-to-video')
  const [ltxBody, setLtxBody] = useState(() => defaultLTXBody(ltxPick, 'text-to-video'))
  const [ltxBodySynced, setLtxBodySynced] = useState(() => ({
    segment: 'text-to-video' as LTXSegment,
    model: ltxPick,
  }))

  if (ltxSegment !== ltxBodySynced.segment) {
    setLtxBodySynced({ segment: ltxSegment, model: validLtxModel })
    const next = defaultLTXBody(validLtxModel, ltxSegment)
    if (next !== ltxBody) setLtxBody(next)
  } else if (validLtxModel !== ltxBodySynced.model) {
    setLtxBodySynced({ segment: ltxSegment, model: validLtxModel })
    let next = defaultLTXBody(validLtxModel, ltxSegment)
    try {
      const j = JSON.parse(ltxBody) as Record<string, unknown>
      const cur = typeof j.model === 'string' ? j.model : ''
      if (cur === validLtxModel) next = ltxBody
    } catch {
      /* use default */
    }
    if (next !== ltxBody) setLtxBody(next)
  }

  const [ltxSending, setLtxSending] = useState(false)
  const [ltxHttpStatus, setLtxHttpStatus] = useState<number | null>(null)
  const [ltxRespKind, setLtxRespKind] = useState<'text' | 'blob'>('text')
  const [ltxRespText, setLtxRespText] = useState('')
  const ltxPreview = useRevocableObjectUrl()
  const [ltxErr, setLtxErr] = useState<string | null>(null)

  async function ltxSend() {
    setLtxErr(null)
    ltxPreview.clear()
    setLtxSending(true)
    try {
      const base = originOrBase.replace(/\/$/, '')
      let raw: string
      try {
        raw = JSON.stringify(JSON.parse(ltxBody) as object)
      } catch {
        throw new Error('LTX JSON body is invalid')
      }
      const res = await fetch(`${base}/v1/native/ltx/${encodeURIComponent(ltxSegment)}`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: raw,
      })
      setLtxHttpStatus(res.status)
      const ct = res.headers.get('Content-Type') ?? ''
      const asText =
        ct.includes('application/json') || ct.includes('text/') || ct.includes('problem+json')
      if (asText) {
        setLtxRespKind('text')
        const t = await res.text()
        try {
          const j = JSON.parse(t) as object
          setLtxRespText(JSON.stringify(j, null, 2))
        } catch {
          setLtxRespText(t)
        }
      } else {
        setLtxRespKind('blob')
        const blob = await res.blob()
        ltxPreview.setUrl(URL.createObjectURL(blob))
        setLtxRespText('')
      }
      if (!res.ok) {
        setLtxErr(`LTX upstream HTTP ${res.status}`)
      }
    } catch (e) {
      setLtxErr(e instanceof Error ? e.message : String(e))
    } finally {
      setLtxSending(false)
    }
  }

  /* --- Veo Gemini native LRO --- */
  const veoPick = veoNativeModels[0]?.id ?? 'veo-3.1-generate-001'
  const [veoModel, setVeoModel] = useState(veoPick)
  const validVeoModel = veoNativeModels.some((r) => r.id === veoModel) ? veoModel : veoPick

  const [veoPredictBody, setVeoPredictBody] = useState(defaultVeoPredictBody)
  const [fetchBody, setFetchBody] = useState('{\n  "operationName": ""\n}')

  const [veoPredictSending, setVeoPredictSending] = useState(false)
  const [veoFetchSending, setVeoFetchSending] = useState(false)
  const [veoPredictText, setVeoPredictText] = useState('')
  const [veoFetchText, setVeoFetchText] = useState('')
  const [veoErr, setVeoErr] = useState<string | null>(null)

  async function veoPredict() {
    setVeoErr(null)
    setVeoPredictSending(true)
    try {
      const base = originOrBase.replace(/\/$/, '')
      let payload: object
      try {
        payload = JSON.parse(veoPredictBody) as object
      } catch {
        throw new Error('predictLongRunning JSON is invalid')
      }
      const pathSeg = `${encodeURIComponent(validVeoModel)}:predictLongRunning`
      const res = await fetch(`${base}/v1beta/models/${pathSeg}`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      const t = await res.text()
      setVeoPredictText(t)
      try {
        const j = JSON.parse(t) as { name?: string }
        if (typeof j.name === 'string') {
          setFetchBody(JSON.stringify({ operationName: j.name }, null, 2))
        }
      } catch {
        /* ignore */
      }
      if (!res.ok) {
        setVeoErr(`predictLongRunning HTTP ${res.status}`)
      }
    } catch (e) {
      setVeoErr(e instanceof Error ? e.message : String(e))
    } finally {
      setVeoPredictSending(false)
    }
  }

  async function veoFetch() {
    setVeoErr(null)
    setVeoFetchSending(true)
    try {
      const base = originOrBase.replace(/\/$/, '')
      let payload: object
      try {
        payload = JSON.parse(fetchBody) as object
      } catch {
        throw new Error('fetchPredictOperation JSON is invalid')
      }
      const pathSeg = `${encodeURIComponent(validVeoModel)}:fetchPredictOperation`
      const res = await fetch(`${base}/v1beta/models/${pathSeg}`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setVeoFetchText(JSON.stringify(j, null, 2))
      } catch {
        setVeoFetchText(t)
      }
      if (!res.ok) {
        setVeoErr(`fetchPredictOperation HTTP ${res.status}`)
      }
    } catch (e) {
      setVeoErr(e instanceof Error ? e.message : String(e))
    } finally {
      setVeoFetchSending(false)
    }
  }

  /* --- Local MiniMax H3 --- */
  const h3Pick = h3Models[0]?.id ?? 'minimax-h3-local'
  const validH3Model = h3Pick
  const [h3Resolution, setH3Resolution] = useState<string>(H3_DEFAULT_RESOLUTION)
  const [h3Duration, setH3Duration] = useState<number>(H3_DEFAULT_DURATION)
  const [h3Quality, setH3Quality] = useState<H3Quality>('turbo')
  const [h3Role, setH3Role] = useState<H3ImageRole>('none')
  const [h3Body, setH3Body] = useState(() =>
    defaultH3Body(h3Pick, H3_DEFAULT_RESOLUTION, 'none', H3_DEFAULT_DURATION, 'turbo'),
  )
  const [h3BodySynced, setH3BodySynced] = useState(() => ({
    model: h3Pick,
    resolution: H3_DEFAULT_RESOLUTION,
    duration: H3_DEFAULT_DURATION,
    quality: 'turbo' as H3Quality,
    role: 'none' as H3ImageRole,
  }))
  const h3First = useChatMediaSlot()
  const h3Last = useChatMediaSlot()
  const h3Ref0 = useChatMediaSlot()
  const h3Ref1 = useChatMediaSlot()
  const h3Ref2 = useChatMediaSlot()
  const h3RefSlots = [h3Ref0, h3Ref1, h3Ref2]
  const h3KeyframeMode = h3Role === 'i2va'
  const h3RefMode = h3Role === 'reference_image'
  const h3Canvas = H3_CANVAS_BY_ID.get(h3Resolution)
  const h3ActiveMode = h3ModeFromRole(h3Role)

  if (
    validH3Model !== h3BodySynced.model ||
    h3Resolution !== h3BodySynced.resolution ||
    h3Duration !== h3BodySynced.duration ||
    h3Quality !== h3BodySynced.quality ||
    h3Role !== h3BodySynced.role
  ) {
    const prevRole = h3BodySynced.role
    setH3BodySynced({
      model: validH3Model,
      resolution: h3Resolution,
      duration: h3Duration,
      quality: h3Quality,
      role: h3Role,
    })
    const patched = patchH3Controls(h3Body, validH3Model, h3Resolution, h3Duration, h3Quality)
    let next: string
    if (!patched) {
      next = defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality)
    } else if (h3Role === 'none') {
      next =
        prevRole === 'reference_image'
          ? defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality)
          : (stripH3Images(patched) ??
            defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality))
    } else if (h3Role === 'i2va') {
      next =
        prevRole === 'reference_image'
          ? defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality)
          : patched
    } else {
      next =
        prevRole !== 'reference_image'
          ? defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality)
          : patched
    }
    if (next !== h3Body) setH3Body(next)
  }

  useEffect(() => {
    if (h3KeyframeMode) return
    h3First.clear()
    h3Last.clear()
  }, [h3KeyframeMode, h3First.clear, h3Last.clear])

  useEffect(() => {
    if (h3RefMode) return
    h3Ref0.clear()
    h3Ref1.clear()
    h3Ref2.clear()
  }, [h3RefMode, h3Ref0.clear, h3Ref1.clear, h3Ref2.clear])

  const [h3Sending, setH3Sending] = useState(false)
  const [h3CancelSending, setH3CancelSending] = useState(false)
  const [h3Affinity, setH3Affinity] = useState('')
  const [h3TaskId, setH3TaskId] = useState('')
  const [h3LastCreateText, setH3LastCreateText] = useState('')
  const [h3LastDeleteText, setH3LastDeleteText] = useState('')
  const [h3PollText, setH3PollText] = useState('')
  const [h3PollStatus, setH3PollStatus] = useState<number | null>(null)
  const [h3Err, setH3Err] = useState<string | null>(null)
  const h3Preview = useRevocableObjectUrl()
  const [h3ContentLoading, setH3ContentLoading] = useState(false)
  const [h3Watching, setH3Watching] = useState(false)
  const [h3JobStatus, setH3JobStatus] = useState<string | null>(null)
  const h3WatchAbort = useRef<AbortController | null>(null)

  useEffect(
    () => () => {
      h3WatchAbort.current?.abort()
    },
    [],
  )

  function stopH3Watch() {
    h3WatchAbort.current?.abort()
    h3WatchAbort.current = null
    setH3Watching(false)
  }

  function applyH3PollUi(httpStatus: number, raw: string, body: H3QueryBody | null) {
    setH3PollStatus(httpStatus)
    setH3PollText(body ? JSON.stringify(body, null, 2) : raw)
    if (typeof body?.status === 'string' && body.status.trim()) {
      setH3JobStatus(body.status.trim())
    }
  }

  async function h3QueryTask(
    taskId: string,
    affinity: string,
    model: string,
    signal?: AbortSignal,
  ): Promise<{ httpStatus: number; raw: string; body: H3QueryBody | null }> {
    const base = originOrBase.replace(/\/$/, '')
    const q = new URLSearchParams({ model })
    const res = await fetch(
      `${base}/v2/query/video_generation/${encodeURIComponent(taskId)}?${q}`,
      {
        method: 'GET',
        headers: headersWithAffinity(apiEnv, affinity),
        signal,
      },
    )
    const raw = await res.text()
    let body: H3QueryBody | null = null
    try {
      body = JSON.parse(raw) as H3QueryBody
    } catch {
      /* keep raw */
    }
    return { httpStatus: res.status, raw, body }
  }

  async function h3FetchMp4(fileId: string, affinity: string, model: string, signal?: AbortSignal) {
    const base = originOrBase.replace(/\/$/, '')
    const q = new URLSearchParams({ model })
    const res = await fetch(`${base}/v2/files/${encodeURIComponent(fileId)}?${q}`, {
      method: 'GET',
      headers: downloadHeaders(apiEnv, affinity),
      signal,
    })
    if (!res.ok) {
      const t = await res.text()
      throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
    }
    const blob = await res.blob()
    if (signal?.aborted) return
    h3Preview.setUrl(URL.createObjectURL(blob))
  }

  async function h3WatchTask(taskId: string, affinity: string, model: string, ac: AbortController) {
    setH3Watching(true)
    setH3JobStatus('Queueing')
    try {
      while (!ac.signal.aborted) {
        const { httpStatus, raw, body } = await h3QueryTask(taskId, affinity, model, ac.signal)
        if (ac.signal.aborted) return
        applyH3PollUi(httpStatus, raw, body)
        if (httpStatus === 404) {
          setH3Err('Task not found (cancelled or expired).')
          return
        }
        if (httpStatus === 429 || httpStatus >= 500 || !body) {
          await sleepMs(H3_POLL_MS, ac.signal)
          continue
        }
        if (httpStatus >= 400) {
          setH3Err(`Poll failed HTTP ${httpStatus}`)
          return
        }
        const status = typeof body.status === 'string' ? body.status : ''
        if (status === 'Success') {
          const fileId =
            typeof body.file_id === 'string' && body.file_id.trim() ? body.file_id.trim() : taskId
          setH3ContentLoading(true)
          try {
            await h3FetchMp4(fileId, affinity, model, ac.signal)
          } finally {
            if (h3WatchAbort.current === ac) setH3ContentLoading(false)
          }
          return
        }
        if (status === 'Fail') {
          const msg =
            typeof body.base_resp?.status_msg === 'string' && body.base_resp.status_msg.trim()
              ? body.base_resp.status_msg.trim()
              : 'Task failed'
          setH3Err(msg)
          return
        }
        await sleepMs(H3_POLL_MS, ac.signal)
      }
    } catch (e) {
      if (ac.signal.aborted || isAbortError(e)) return
      setH3Err(e instanceof Error ? e.message : String(e))
    } finally {
      if (h3WatchAbort.current === ac) {
        setH3Watching(false)
        h3WatchAbort.current = null
      }
    }
  }

  function startH3Watch(taskId: string, affinity: string, model: string) {
    h3WatchAbort.current?.abort()
    const ac = new AbortController()
    h3WatchAbort.current = ac
    void h3WatchTask(taskId, affinity, model, ac)
  }

  async function h3Create() {
    setH3Err(null)
    setH3Sending(true)
    setH3JobStatus(null)
    stopH3Watch()
    h3Preview.clear()
    try {
      const base = originOrBase.replace(/\/$/, '')
      let payload: object
      try {
        payload = JSON.parse(h3Body) as object
      } catch {
        throw new Error('MiniMax H3 JSON is invalid')
      }
      if (h3RefMode) {
        const refs = h3RefDataUrls(h3Body).filter(Boolean)
        if (refs.length === 0) {
          throw new Error('Add at least one reference image for R2VA')
        }
      }
      const res = await fetch(`${base}/v2/video_generation`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      const aff = res.headers.get('X-Route-Affinity') ?? ''
      setH3Affinity(aff)
      const t = await res.text()
      setH3LastCreateText(t)
      let taskId = ''
      try {
        const j = JSON.parse(t) as { task_id?: string }
        if (typeof j.task_id === 'string') {
          taskId = j.task_id
          setH3TaskId(j.task_id)
        }
      } catch {
        /* ignore */
      }
      if (!res.ok) {
        setH3Err(`Create failed HTTP ${res.status}`)
        return
      }
      if (taskId) {
        startH3Watch(taskId, aff, validH3Model)
      }
    } catch (e) {
      setH3Err(e instanceof Error ? e.message : String(e))
    } finally {
      setH3Sending(false)
    }
  }

  async function h3Poll() {
    setH3Err(null)
    const id = h3TaskId.trim()
    if (!id) {
      setH3Err('No task_id yet — run Create first.')
      return
    }
    try {
      const { httpStatus, raw, body } = await h3QueryTask(id, h3Affinity, validH3Model)
      applyH3PollUi(httpStatus, raw, body)
      if (httpStatus >= 400) {
        setH3Err(`Poll failed HTTP ${httpStatus}`)
      }
    } catch (e) {
      if (isAbortError(e)) return
      setH3Err(e instanceof Error ? e.message : String(e))
    }
  }

  async function h3Cancel() {
    setH3Err(null)
    const id = h3TaskId.trim()
    if (!id) {
      setH3Err('No task_id yet — run Create first.')
      return
    }
    stopH3Watch()
    setH3CancelSending(true)
    try {
      const base = originOrBase.replace(/\/$/, '')
      const q = new URLSearchParams({ model: validH3Model })
      const res = await fetch(`${base}/v2/video_generation/${encodeURIComponent(id)}?${q}`, {
        method: 'DELETE',
        headers: headersWithAffinity(apiEnv, h3Affinity),
      })
      const t = await res.text()
      setH3LastDeleteText(t)
      if (!res.ok) {
        setH3Err(`Cancel failed HTTP ${res.status}`)
        return
      }
      setH3PollStatus(res.status)
      try {
        const j = JSON.parse(t) as object
        setH3PollText(JSON.stringify(j, null, 2))
      } catch {
        setH3PollText(t)
      }
    } catch (e) {
      setH3Err(e instanceof Error ? e.message : String(e))
    } finally {
      setH3CancelSending(false)
    }
  }

  async function h3Download() {
    setH3Err(null)
    const id = h3TaskId.trim()
    if (!id) {
      setH3Err('No task_id.')
      return
    }
    h3Preview.clear()
    setH3ContentLoading(true)
    try {
      let fileId = id
      try {
        const poll = JSON.parse(h3PollText) as { file_id?: string }
        if (typeof poll.file_id === 'string' && poll.file_id.trim()) {
          fileId = poll.file_id.trim()
        }
      } catch {
        /* use task_id */
      }
      await h3FetchMp4(fileId, h3Affinity, validH3Model)
    } catch (e) {
      if (isAbortError(e)) return
      setH3Err(e instanceof Error ? e.message : String(e))
    } finally {
      setH3ContentLoading(false)
    }
  }

  async function applyH3Frame(file: File, role: H3KeyframeRole) {
    const slot = role === 'first_frame' ? h3First : h3Last
    const validationErr = validateChatMediaFile(file, 'image')
    if (validationErr) {
      slot.setError(validationErr)
      return
    }
    slot.setLoading(true)
    slot.setError(null)
    try {
      const { dataUrl } = await readChatMediaFile(file, 'image')
      slot.replacePreview(URL.createObjectURL(file))
      slot.setFileName(file.name)
      setH3Body((b) => upsertH3ImagePart(b, role, dataUrl))
    } catch (e) {
      slot.setError(e instanceof Error ? e.message : String(e))
    } finally {
      slot.setLoading(false)
    }
  }

  function clearH3Frame(role: H3KeyframeRole) {
    const slot = role === 'first_frame' ? h3First : h3Last
    slot.clear()
    setH3Body((b) => removeH3ImagePart(b, role))
  }

  async function applyH3Ref(file: File, index: number) {
    const slot = h3RefSlots[index]
    const validationErr = validateChatMediaFile(file, 'image')
    if (validationErr) {
      slot.setError(validationErr)
      return
    }
    slot.setLoading(true)
    slot.setError(null)
    try {
      const { dataUrl } = await readChatMediaFile(file, 'image')
      slot.replacePreview(URL.createObjectURL(file))
      slot.setFileName(file.name)
      setH3Body((b) => {
        const slots = h3RefDataUrls(b)
        slots[index] = dataUrl
        return setH3RefImages(b, slots)
      })
    } catch (e) {
      slot.setError(e instanceof Error ? e.message : String(e))
    } finally {
      slot.setLoading(false)
    }
  }

  function clearH3Ref(index: number) {
    h3RefSlots[index].clear()
    setH3Body((b) => {
      const slots = h3RefDataUrls(b)
      slots[index] = null
      return setH3RefImages(b, slots)
    })
  }

  function resetH3Template() {
    h3First.clear()
    h3Last.clear()
    h3Ref0.clear()
    h3Ref1.clear()
    h3Ref2.clear()
    setH3Body(defaultH3Body(validH3Model, h3Resolution, h3Role, h3Duration, h3Quality))
  }

  const openaiOptions = openaiVideoModels.length
    ? openaiVideoModels.map((r) => ({ value: r.id, label: r.id }))
    : [{ value: openaiPick, label: openaiPick }]
  const ltxOptions =
    ltxModels.length > 0
      ? ltxModels.map((r) => ({ value: r.id, label: r.id }))
      : [{ value: ltxPick, label: ltxPick }]
  const veoOptions =
    veoNativeModels.length > 0
      ? veoNativeModels.map((r) => ({ value: r.id, label: r.id }))
      : [{ value: veoPick, label: veoPick }]

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Video</h1>
        <p className="mt-1 text-sm text-slate-500">
          Router surfaces for generation: OpenAI-compatible jobs (
          <code className="text-fuchsia-400/80">/v1/videos</code>
          ), Lightricks LTX native (<code className="text-pink-400/80">/v1/native/ltx/…</code>),
          Gemini-style Vertex LRO (<code className="text-sky-400/80">/v1beta/models/…</code>), and
          local MiniMax H3 (<code className="text-amber-400/80">/v2/video_generation</code>). API
          keys:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          . Models:{' '}
          <Link className="text-slate-300/90 hover:underline" to="../models">
            Models
          </Link>
          .
        </p>
      </div>

      <div
        className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
        role="tablist"
        aria-label="Video API surface"
      >
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'openai'}
          onClick={() => setSurfaceTab('openai')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'openai'
              ? 'border-fuchsia-500/50 bg-fuchsia-950/35 text-fuchsia-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Film className="h-4 w-4 shrink-0" />
          OpenAI video
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'ltx'}
          onClick={() => setSurfaceTab('ltx')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'ltx'
              ? 'border-pink-500/50 bg-pink-950/30 text-pink-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Clapperboard className="h-4 w-4 shrink-0" />
          LTX native
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'veo'}
          onClick={() => setSurfaceTab('veo')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'veo'
              ? 'border-sky-500/50 bg-sky-950/35 text-sky-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Terminal className="h-4 w-4 shrink-0" />
          Veo native (Gemini LRO)
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={surfaceTab === 'h3'}
          onClick={() => setSurfaceTab('h3')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (surfaceTab === 'h3'
              ? 'border-amber-500/50 bg-amber-950/35 text-amber-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Images className="h-4 w-4 shrink-0" />
          Local MiniMax H3
        </button>
      </div>

      {modelsErr ? (
        <p className="flex items-start gap-2 text-xs text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          Could not load video models: {modelsErr}. Fallback ids may be wrong for your router.
        </p>
      ) : null}

      {surfaceTab === 'openai' ? (
        <div className="space-y-4 rounded-xl border border-fuchsia-500/15 bg-slate-900/50 p-4">
          <h2 className="text-sm font-medium text-fuchsia-200/95">
            OpenAI-shaped · POST /v1/videos
          </h2>
          <p className="text-xs text-slate-500">
            Starts Vertex Veo via LRO behind opaque <code className="text-slate-400">video_*</code>{' '}
            ids. Echo <code className="text-slate-400">X-Route-Affinity</code> from Create onto Poll
            / Content when the router sets it.
          </p>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="openai-video-model">
                Model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="openai-video-model"
                  value={validOpenaiModel}
                  onChange={setOpenaiModel}
                  options={openaiOptions}
                  className="focus:border-fuchsia-500/50"
                />
              </div>
            </div>
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="openai-video-id">
                Job id (from create response)
              </label>
              <input
                id="openai-video-id"
                value={videoId}
                onChange={(e) => setVideoId(e.target.value)}
                className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-fuchsia-500/50 focus:outline-none"
                placeholder="video_…"
              />
            </div>
          </div>
          <p className="font-mono text-[11px] text-slate-500">
            {originOrBase}/v1/videos → GET …/v1/videos/{'{'}id{'}'} → GET …/content
          </p>
          <label className="block text-xs font-medium text-slate-500" htmlFor="openai-video-body">
            Create JSON body
          </label>
          <textarea
            id="openai-video-body"
            value={openaiBody}
            onChange={(e) => setOpenaiBody(e.target.value)}
            rows={12}
            spellCheck={false}
            className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-fuchsia-500/50 focus:outline-none"
          />
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => void openaiCreate()}
              disabled={openaiSending}
              className="inline-flex items-center gap-2 rounded-md border border-fuchsia-500/40 bg-fuchsia-950/25 px-4 py-2 text-sm font-medium text-fuchsia-100 hover:bg-fuchsia-900/35 disabled:opacity-50"
            >
              {openaiSending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Play className="h-4 w-4" />
              )}
              Create job
            </button>
            <button
              type="button"
              onClick={() => void openaiPoll()}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              Poll status
            </button>
            <button
              type="button"
              onClick={() => void openaiDownloadContent()}
              disabled={contentLoading}
              className="inline-flex items-center gap-2 rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80 disabled:opacity-50"
            >
              {contentLoading ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Download className="h-4 w-4" />
              )}
              Fetch MP4
            </button>
          </div>
          {openaiErr ? <p className="text-sm text-amber-300/90">{openaiErr}</p> : null}
          {openaiAffinity ? (
            <p className="font-mono text-[11px] text-slate-500">
              Last X-Route-Affinity: {openaiAffinity}
            </p>
          ) : null}
          {openaiLastCreateText ? (
            <div>
              <div className="text-xs font-medium text-slate-500">Last create response</div>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {openaiLastCreateText}
              </pre>
            </div>
          ) : null}
          {openaiPollStatus !== null ? (
            <div>
              <div className="text-xs font-medium text-slate-500">Poll HTTP {openaiPollStatus}</div>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {openaiPollText || '—'}
              </pre>
            </div>
          ) : null}
          {contentPreview.url ? (
            <div className="rounded-lg border border-slate-700/50 bg-slate-950/60 p-3">
              <video
                src={contentPreview.url}
                controls
                className="max-h-64 w-full rounded-md bg-black"
              />
              <a
                href={contentPreview.url}
                download={`${videoId || 'video'}.mp4`}
                className="mt-2 inline-flex items-center gap-1 text-xs text-fuchsia-300/90 hover:underline"
              >
                <Download className="h-3 w-3" /> Download
              </a>
            </div>
          ) : null}
        </div>
      ) : null}

      {surfaceTab === 'ltx' ? (
        <div className="space-y-4 rounded-xl border border-pink-500/15 bg-slate-900/50 p-4">
          <h2 className="text-sm font-medium text-pink-200/95">
            Lightricks · POST /v1/native/ltx/…
          </h2>
          <p className="text-xs text-slate-500">
            Passthrough POST: JSON body must follow the vendor schema for this operation (for
            example <strong className="text-slate-400">text-to-video</strong> requires{' '}
            <code className="text-slate-400">prompt</code>,{' '}
            <code className="text-slate-400">model</code>,{' '}
            <code className="text-slate-400">duration</code>,{' '}
            <code className="text-slate-400">resolution</code>; set{' '}
            <code className="text-slate-400">fps</code> appropriately (e.g.{' '}
            <code className="text-slate-400">25</code> for{' '}
            <code className="text-slate-400">ltx-2-fast</code> at 1080p, not the vendor default{' '}
            <code className="text-slate-400">24</code>). Changing{' '}
            <strong className="text-slate-400">Operation</strong> reloads the template. In-repo
            notes:{' '}
            <code className="text-slate-400">projects/hysp-llm-router/docs/ltx-native-api.md</code>.
            Vendor API:{' '}
            <a
              className="text-pink-400/90 hover:underline"
              href="https://docs.ltx.video/"
              target="_blank"
              rel="noreferrer"
            >
              docs.ltx.video
            </a>{' '}
            (
            <a
              className="text-pink-400/90 hover:underline"
              href="https://docs.ltx.video/openapi.json"
              target="_blank"
              rel="noreferrer"
            >
              OpenAPI
            </a>
            ).
          </p>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="ltx-model">
                Logical model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="ltx-model"
                  value={validLtxModel}
                  onChange={setLtxModel}
                  options={ltxOptions}
                  className="focus:border-pink-500/50"
                />
              </div>
            </div>
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="ltx-seg">
                Operation
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="ltx-seg"
                  value={ltxSegment}
                  onChange={(v) => setLtxSegment(v as LTXSegment)}
                  options={LTX_SEGMENTS.map((s) => ({ value: s, label: s }))}
                  className="focus:border-pink-500/50"
                />
              </div>
            </div>
          </div>
          <p className="font-mono text-[11px] text-slate-500">
            {originOrBase}/v1/native/ltx/{ltxSegment}
          </p>
          <label className="block text-xs font-medium text-slate-500" htmlFor="ltx-body">
            JSON body
          </label>
          <textarea
            id="ltx-body"
            value={ltxBody}
            onChange={(e) => setLtxBody(e.target.value)}
            rows={12}
            spellCheck={false}
            className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-pink-500/50 focus:outline-none"
          />
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => void ltxSend()}
              disabled={ltxSending}
              className="inline-flex items-center gap-2 rounded-md border border-pink-500/40 bg-pink-950/25 px-4 py-2 text-sm font-medium text-pink-100 hover:bg-pink-900/35 disabled:opacity-50"
            >
              {ltxSending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Play className="h-4 w-4" />
              )}
              Send
            </button>
            <button
              type="button"
              onClick={() => setLtxBody(defaultLTXBody(validLtxModel, ltxSegment))}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              Reset template
            </button>
          </div>
          {ltxErr ? <p className="text-sm text-amber-300/90">{ltxErr}</p> : null}
          {ltxHttpStatus !== null ? (
            <p className="font-mono text-xs text-slate-500">HTTP {ltxHttpStatus}</p>
          ) : null}
          {ltxRespKind === 'text' && ltxRespText ? (
            <pre className="max-h-64 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
              {ltxRespText}
            </pre>
          ) : null}
          {ltxPreview.url ? (
            <div className="rounded-lg border border-slate-700/50 bg-slate-950/60 p-3">
              <video
                src={ltxPreview.url}
                controls
                className="max-h-64 w-full rounded-md bg-black"
              />
              <a
                href={ltxPreview.url}
                download="ltx-output.mp4"
                className="mt-2 inline-flex items-center gap-1 text-xs text-pink-300/90 hover:underline"
              >
                <Download className="h-3 w-3" /> Download
              </a>
            </div>
          ) : null}
        </div>
      ) : null}

      {surfaceTab === 'veo' ? (
        <div className="space-y-4 rounded-xl border border-sky-500/15 bg-slate-900/50 p-4">
          <h2 className="text-sm font-medium text-sky-200/95">
            Gemini native · predictLongRunning / fetchPredictOperation
          </h2>
          <p className="text-xs text-slate-500">
            Uses logical model id in the path segment{' '}
            <code className="text-slate-400">{`{model}:predictLongRunning`}</code>. Adjust JSON to
            match your Vertex Veo schema.
          </p>
          <div>
            <label className="text-xs font-medium text-slate-500" htmlFor="veo-model">
              Logical model
            </label>
            <div className="mt-1">
              <DashboardSelect
                id="veo-model"
                value={validVeoModel}
                onChange={setVeoModel}
                options={veoOptions}
                className="focus:border-sky-500/50"
              />
            </div>
          </div>
          <p className="font-mono text-[11px] text-slate-500">
            POST {originOrBase}/v1beta/models/{validVeoModel}:predictLongRunning
          </p>
          <label className="block text-xs font-medium text-slate-500" htmlFor="veo-predict-body">
            predictLongRunning JSON
          </label>
          <textarea
            id="veo-predict-body"
            value={veoPredictBody}
            onChange={(e) => setVeoPredictBody(e.target.value)}
            rows={12}
            spellCheck={false}
            className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-sky-500/50 focus:outline-none"
          />
          <button
            type="button"
            onClick={() => void veoPredict()}
            disabled={veoPredictSending}
            className="inline-flex items-center gap-2 rounded-md border border-sky-500/40 bg-sky-950/25 px-4 py-2 text-sm font-medium text-sky-100 hover:bg-sky-900/35 disabled:opacity-50"
          >
            {veoPredictSending ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Play className="h-4 w-4" />
            )}
            Start LRO
          </button>
          {veoPredictText ? (
            <div>
              <div className="text-xs font-medium text-slate-500">predictLongRunning response</div>
              <pre className="mt-1 max-h-40 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {veoPredictText}
              </pre>
            </div>
          ) : null}

          <p className="font-mono text-[11px] text-slate-500">
            POST {originOrBase}/v1beta/models/{validVeoModel}:fetchPredictOperation
          </p>
          <label className="block text-xs font-medium text-slate-500" htmlFor="veo-fetch-body">
            fetchPredictOperation JSON
          </label>
          <textarea
            id="veo-fetch-body"
            value={fetchBody}
            onChange={(e) => setFetchBody(e.target.value)}
            rows={6}
            spellCheck={false}
            className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-sky-500/50 focus:outline-none"
          />
          <button
            type="button"
            onClick={() => void veoFetch()}
            disabled={veoFetchSending}
            className="inline-flex items-center gap-2 rounded-md border border-slate-600 px-4 py-2 text-sm text-slate-300 hover:bg-slate-800/80 disabled:opacity-50"
          >
            {veoFetchSending ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Play className="h-4 w-4" />
            )}
            Poll operation
          </button>
          {veoFetchText ? (
            <div>
              <div className="text-xs font-medium text-slate-500">
                fetchPredictOperation response
              </div>
              <pre className="mt-1 max-h-64 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {veoFetchText}
              </pre>
            </div>
          ) : null}
          {veoErr ? <p className="text-sm text-amber-300/90">{veoErr}</p> : null}
        </div>
      ) : null}

      {surfaceTab === 'h3' ? (
        <div className="space-y-4 rounded-xl border border-amber-500/15 bg-slate-900/50 p-4">
          <h2 className="text-sm font-medium text-amber-200/95">
            Local MiniMax H3 · POST /v2/video_generation
          </h2>
          <p className="text-xs text-slate-500">
            Official MiniMax v2 <code className="text-slate-400">content[]</code> body.{' '}
            <code className="text-slate-400">resolution</code> is an{' '}
            <strong className="text-slate-400">h3-api local canvas id</strong> (not cloud 768P/2K).{' '}
            <code className="text-slate-400">duration</code> is 4–15 seconds.{' '}
            <code className="text-slate-400">quality</code> is local:{' '}
            <code className="text-slate-400">turbo</code> = 8-step FL2VA LoRA or 4-step Ref2V LoRA,{' '}
            <code className="text-slate-400">base</code> = 20-step. First/last frames are I2VA —
            only frames you add are sent.{' '}
            <strong className="text-slate-400">reference_image</strong> is R2VA (name refs as{' '}
            <code className="text-slate-400">&lt;Picture 1&gt;</code>,{' '}
            <code className="text-slate-400">&lt;Video 1&gt;</code>,{' '}
            <code className="text-slate-400">&lt;Audio 1&gt;</code>). Canvas badges are nexus 16GB
            turbo 5s timings for T2V / I2VA / R2VA. A mode that CUDA-OOMs is marked{' '}
            <code className="text-slate-400">16GB OOM</code>.
          </p>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div className="sm:col-span-2 lg:col-span-3">
              <label className="text-xs font-medium text-slate-500" htmlFor="h3-resolution">
                Local canvas
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="h3-resolution"
                  value={h3Resolution}
                  onChange={setH3Resolution}
                  options={H3_CANVAS_OPTIONS}
                  listMaxHeightClass="max-h-[28rem]"
                  listPreferredPx={448}
                  className="focus:border-amber-500/50"
                />
              </div>
              {h3Canvas?.runs ? (
                <div className="mt-1 space-y-0.5 text-[11px] leading-snug text-slate-500">
                  <p>nexus 16GB turbo · 5s clip</p>
                  {H3_MODE_ORDER.map((mode) => {
                    const active = mode === h3ActiveMode
                    return (
                      <p key={mode} className={active ? 'text-cyan-200/80' : undefined}>
                        {h3RunHint(mode, h3Canvas.runs?.[mode])}
                      </p>
                    )
                  })}
                </div>
              ) : null}
            </div>
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="h3-quality">
                Quality
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="h3-quality"
                  value={h3Quality}
                  onChange={(v) => setH3Quality(v as H3Quality)}
                  options={[
                    {
                      value: 'turbo',
                      label: h3RefMode ? 'turbo · 4-step Ref2V LoRA' : 'turbo · 8-step LoRA',
                    },
                    { value: 'base', label: 'base · 20-step' },
                  ]}
                  className="focus:border-amber-500/50"
                />
              </div>
            </div>
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="h3-duration">
                Duration
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="h3-duration"
                  value={String(h3Duration)}
                  onChange={(v) => setH3Duration(Number(v))}
                  options={H3_DURATIONS.map((s) => ({ value: String(s), label: `${s} s` }))}
                  className="focus:border-amber-500/50"
                />
              </div>
            </div>
            <div>
              <label className="text-xs font-medium text-slate-500" htmlFor="h3-role">
                Image role
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="h3-role"
                  value={h3Role}
                  onChange={(v) => setH3Role(v as H3ImageRole)}
                  options={[
                    { value: 'none', label: 'text only (T2V)' },
                    { value: 'i2va', label: 'first / last frame (I2VA)' },
                    { value: 'reference_image', label: 'reference image (R2VA)' },
                  ]}
                  className="focus:border-amber-500/50"
                />
              </div>
            </div>
          </div>
          <p className="font-mono text-[11px] text-slate-500">
            {originOrBase}/v2/video_generation → GET …/v2/query/video_generation/{'{'}task_id{'}'} →
            GET …/v2/files/{'{'}file_id{'}'} · DELETE …/v2/video_generation/{'{'}task_id{'}'}
          </p>
          <div
            className={
              'grid gap-3 ' +
              (h3KeyframeMode || h3RefMode
                ? 'lg:grid-cols-[minmax(0,1fr)_minmax(17.5rem,19rem)] lg:items-stretch'
                : '')
            }
          >
            <div className="flex min-h-0 min-w-0 flex-col">
              <label
                className="flex h-7 shrink-0 items-center text-xs font-medium text-slate-500"
                htmlFor="h3-body"
              >
                Create JSON body
              </label>
              <textarea
                id="h3-body"
                value={h3Body}
                onChange={(e) => setH3Body(e.target.value)}
                rows={14}
                spellCheck={false}
                className="mt-1 min-h-72 w-full flex-1 resize-y rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-amber-500/50 focus:outline-none"
              />
            </div>
            {h3KeyframeMode ? (
              <div className="flex min-h-0 flex-col gap-3">
                <ChatVisionImagePanel
                  id="h3-first-frame"
                  accent="amber"
                  label="First frame"
                  disabled={h3Sending}
                  loading={h3First.loading}
                  error={h3First.error}
                  previewUrl={h3First.previewUrl}
                  fileName={h3First.fileName}
                  onFile={(file) => void applyH3Frame(file, 'first_frame')}
                  onClear={() => clearH3Frame('first_frame')}
                />
                <ChatVisionImagePanel
                  id="h3-last-frame"
                  accent="amber"
                  label="Last frame"
                  disabled={h3Sending}
                  loading={h3Last.loading}
                  error={h3Last.error}
                  previewUrl={h3Last.previewUrl}
                  fileName={h3Last.fileName}
                  onFile={(file) => void applyH3Frame(file, 'last_frame')}
                  onClear={() => clearH3Frame('last_frame')}
                />
              </div>
            ) : h3RefMode ? (
              <div className="flex min-h-0 flex-col gap-3">
                {h3RefSlots.map((slot, i) => (
                  <ChatVisionImagePanel
                    key={i}
                    id={`h3-ref-${i}`}
                    accent="amber"
                    label={`Picture ${i + 1}`}
                    disabled={h3Sending}
                    loading={slot.loading}
                    error={slot.error}
                    previewUrl={slot.previewUrl}
                    fileName={slot.fileName}
                    onFile={(file) => void applyH3Ref(file, i)}
                    onClear={() => clearH3Ref(i)}
                  />
                ))}
              </div>
            ) : null}
          </div>
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => void h3Create()}
              disabled={h3Sending}
              className="inline-flex items-center gap-2 rounded-md border border-amber-500/40 bg-amber-950/25 px-4 py-2 text-sm font-medium text-amber-100 hover:bg-amber-900/35 disabled:opacity-50"
            >
              {h3Sending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Play className="h-4 w-4" />
              )}
              Create job
            </button>
            <button
              type="button"
              onClick={() => void h3Poll()}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              {h3Watching ? 'Polling…' : 'Poll status'}
            </button>
            <button
              type="button"
              onClick={() => void h3Cancel()}
              disabled={h3CancelSending}
              className="inline-flex items-center gap-2 rounded-md border border-rose-500/40 bg-rose-950/20 px-3 py-2 text-sm text-rose-100 hover:bg-rose-900/30 disabled:opacity-50"
            >
              {h3CancelSending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <X className="h-4 w-4" />
              )}
              Cancel / delete
            </button>
            <button
              type="button"
              onClick={() => void h3Download()}
              disabled={h3ContentLoading}
              className="inline-flex items-center gap-2 rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80 disabled:opacity-50"
            >
              {h3ContentLoading ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Download className="h-4 w-4" />
              )}
              Fetch MP4
            </button>
            <button
              type="button"
              onClick={resetH3Template}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              Reset template
            </button>
          </div>
          {h3Err ? <p className="text-sm text-amber-300/90">{h3Err}</p> : null}
          {h3Watching ? (
            <p className="flex items-center gap-2 text-xs text-slate-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Auto-polling{h3JobStatus ? ` · ${h3JobStatus}` : ''} — video loads here when ready
            </p>
          ) : null}
          {h3Affinity ? (
            <p className="font-mono text-[11px] text-slate-500">
              Last X-Route-Affinity: {h3Affinity}
            </p>
          ) : null}
          <div>
            <label className="text-xs font-medium text-slate-500" htmlFor="h3-task-id">
              task_id
            </label>
            <input
              id="h3-task-id"
              value={h3TaskId}
              onChange={(e) => setH3TaskId(e.target.value)}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-amber-500/50 focus:outline-none"
              placeholder="uuid from create"
            />
          </div>
          {h3LastCreateText ? (
            <div>
              <div className="text-xs font-medium text-slate-500">Last create response</div>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {h3LastCreateText}
              </pre>
            </div>
          ) : null}
          {h3LastDeleteText ? (
            <div>
              <div className="text-xs font-medium text-slate-500">Last cancel/delete response</div>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {h3LastDeleteText}
              </pre>
            </div>
          ) : null}
          {h3PollStatus !== null ? (
            <div>
              <div className="text-xs font-medium text-slate-500">Poll HTTP {h3PollStatus}</div>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/80 p-2 font-mono text-[11px] text-slate-300">
                {h3PollText || '—'}
              </pre>
            </div>
          ) : null}
          {h3Preview.url ? (
            <div className="rounded-lg border border-slate-700/50 bg-slate-950/60 p-3">
              <video src={h3Preview.url} controls className="max-h-64 w-full rounded-md bg-black" />
              <a
                href={h3Preview.url}
                download={`${h3TaskId || 'h3'}.mp4`}
                className="mt-2 inline-flex items-center gap-1 text-xs text-amber-300/90 hover:underline"
              >
                <Download className="h-3 w-3" /> Download
              </a>
            </div>
          ) : h3ContentLoading || h3Watching ? (
            <div className="flex min-h-32 items-center justify-center rounded-lg border border-dashed border-slate-700/50 bg-slate-950/40 px-3 py-6 text-sm text-slate-400">
              <Loader2 className="mr-2 h-4 w-4 animate-spin" />
              {h3ContentLoading ? 'Fetching MP4…' : `Waiting for ${h3JobStatus ?? 'task'}…`}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
