import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, Loader2, Mic, Play, Volume2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  type DashboardApiEnv,
  fetchRouterModels,
  getStoredRouterApiKey,
  type ModelsListResponse,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import DashboardSelect from '../components/DashboardSelect'
import {
  attachSpeechLivePlayback,
  OPENAI_TTS_PCM_SAMPLE_RATE_HZ,
  pcm16MonoLeToWavBlob,
  PcmLivePlayer,
  type SpeechLiveKind,
  type SpeechLivePlayback,
  wantsPcmLivePlayback,
} from '../lib/speechStreamPlayer'
import {
  modelSupportsTtsInstructions,
  ttsModelBadges,
  ttsVoiceGroupLabel,
  uniqueTtsVoiceGroups,
} from '../utils/audioSurfaces'

const AUDIO_FALLBACK_IDS = ['tts-1', 'tts-1-hd', 'gpt-4o-mini-tts'] as const
const TRANSCRIBE_FALLBACK_IDS = [
  'whisper-1',
  'gpt-4o-mini-transcribe',
  'gpt-4o-transcribe',
] as const

/** Matches YAML `client_apis` → GET /v1/models `inbound_client_apis[].id`. */
const INBOUND_OPENAI_AUDIO_SPEECH = 'openai_audio_speech'
const INBOUND_OPENAI_AUDIO_TRANSCRIPTIONS = 'openai_audio_transcriptions'

type AudioModelRow = ModelsListResponse['data'][number]

function rowHasInboundApi(row: AudioModelRow, apiId: string): boolean {
  return (row.inbound_client_apis ?? []).some((a) => a.id === apiId)
}

function pickTranscribeForIds(ids: string[], cur: string): string {
  if (ids.length) {
    if (ids.includes(cur)) {
      return cur
    }
    for (const fb of TRANSCRIBE_FALLBACK_IDS) {
      if (ids.includes(fb)) {
        return fb
      }
    }
    return ids[0]!
  }
  if (TRANSCRIBE_FALLBACK_IDS.includes(cur as (typeof TRANSCRIBE_FALLBACK_IDS)[number])) {
    return cur
  }
  return TRANSCRIBE_FALLBACK_IDS[0]!
}

function defaultAudioBody(model: string): string {
  return JSON.stringify(
    {
      model,
      input: 'Hello from the dashboard.',
      voice: 'alloy',
    },
    null,
    2,
  )
}

function setAudioModelInJson(jsonText: string, model: string): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultAudioBody(model)
  }
}

type AudioVoiceCatalogRow = { id: string; name: string; description: string; group: string }

function parseAudioSimpleFieldsFromBody(jsonText: string): {
  input: string
  voice: string
  instructions: string
} {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    let input = ''
    if (typeof o.input === 'string') {
      input = o.input
    } else if (typeof o.text === 'string') {
      input = o.text
    }
    const voice = typeof o.voice === 'string' && o.voice.trim() ? o.voice.trim() : 'alloy'
    const instructions = typeof o.instructions === 'string' ? o.instructions : ''
    return { input, voice, instructions }
  } catch {
    return { input: 'Hello from the dashboard.', voice: 'alloy', instructions: '' }
  }
}

function mergeAudioPayloadSimple(
  audioBody: string,
  audioModel: string,
  audioSimpleInput: string,
  audioSelectedVoiceId: string,
  streamEnabled: boolean,
  opts?: { instructions?: string; includeInstructions?: boolean },
): Record<string, unknown> {
  let base: Record<string, unknown> = {}
  try {
    const parsed = JSON.parse(audioBody) as unknown
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      base = { ...(parsed as Record<string, unknown>) }
    }
  } catch {
    try {
      base = JSON.parse(defaultAudioBody(audioModel)) as Record<string, unknown>
    } catch {
      base = { model: audioModel, input: 'Hello from the dashboard.', voice: 'alloy' }
    }
  }
  const out: Record<string, unknown> = {
    ...base,
    model: audioModel,
    input: audioSimpleInput,
    voice: audioSelectedVoiceId,
  }
  if (streamEnabled) {
    out.stream = true
  } else {
    delete out.stream
  }
  if (opts?.includeInstructions) {
    const instr = (opts.instructions ?? '').trim()
    if (instr) {
      out.instructions = instr
    } else {
      delete out.instructions
    }
  }
  return out
}

function streamFlagFromAudioJson(jsonText: string): boolean {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    return o.stream === true
  } catch {
    return false
  }
}

function setStreamInAudioJson(jsonText: string, stream: boolean): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    if (stream) {
      o.stream = true
    } else {
      delete o.stream
    }
    return JSON.stringify(o, null, 2)
  } catch {
    return jsonText
  }
}

function concatUint8Parts(parts: Uint8Array[]): Uint8Array {
  let total = 0
  for (const p of parts) {
    total += p.byteLength
  }
  const out = new Uint8Array(total)
  let o = 0
  for (const p of parts) {
    out.set(p, o)
    o += p.byteLength
  }
  return out
}

/** Wait for natural end of media (or timeout). Used so MSE live is not torn down mid-playback. */
function waitMediaEndedOrTimeout(el: HTMLMediaElement, maxMs: number): Promise<void> {
  if (el.ended) {
    return Promise.resolve()
  }
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      el.removeEventListener('ended', onEnded)
      el.removeEventListener('error', onErr)
      resolve()
    }, maxMs)
    const done = () => {
      window.clearTimeout(timer)
      el.removeEventListener('ended', onEnded)
      el.removeEventListener('error', onErr)
      resolve()
    }
    const onEnded = () => done()
    const onErr = () => done()
    el.addEventListener('ended', onEnded, { once: true })
    el.addEventListener('error', onErr, { once: true })
  })
}

function pickAudioForIds(ids: string[], cur: string): string {
  if (ids.length) {
    if (ids.includes(cur)) {
      return cur
    }
    for (const fb of AUDIO_FALLBACK_IDS) {
      if (ids.includes(fb)) {
        return fb
      }
    }
    return ids[0]!
  }
  if (AUDIO_FALLBACK_IDS.includes(cur as (typeof AUDIO_FALLBACK_IDS)[number])) {
    return cur
  }
  return AUDIO_FALLBACK_IDS[0]!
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

function authHeadersMultipart(apiEnv: DashboardApiEnv): Record<string, string> {
  const headers: Record<string, string> = {}
  const k = getStoredRouterApiKey(apiEnv).trim()
  if (k) {
    headers.Authorization = `Bearer ${k}`
  }
  return headers
}

type AudioTab = 'audio' | 'transcribe'

export default function AudioPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [tab, setTab] = useState<AudioTab>('audio')
  const [modelsErr, setModelsErr] = useState<string | null>(null)

  const [audioModelRows, setAudioModelRows] = useState<AudioModelRow[]>([])
  const [audioModelIds, setAudioModelIds] = useState<string[]>([])
  const [transcribeModelIds, setTranscribeModelIds] = useState<string[]>([])

  const [audioModel, setAudioModel] = useState<string>(AUDIO_FALLBACK_IDS[0]!)
  const [audioBody, setAudioBody] = useState(() => defaultAudioBody(AUDIO_FALLBACK_IDS[0]!))
  const [audioSending, setAudioSending] = useState(false)
  const [audioHttpStatus, setAudioHttpStatus] = useState<number | null>(null)
  const [audioResponseText, setAudioResponseText] = useState('')
  const [audioErr, setAudioErr] = useState<string | null>(null)
  const [audioVoicesCatalog, setAudioVoicesCatalog] = useState<AudioVoiceCatalogRow[]>([])
  const [audioVoiceGroupFilter, setAudioVoiceGroupFilter] = useState<string>('')
  const [audioSelectedVoiceId, setAudioSelectedVoiceId] = useState('alloy')
  const [audioSimpleInput, setAudioSimpleInput] = useState('Hello from the dashboard.')
  const [audioSimpleInstructions, setAudioSimpleInstructions] = useState('')
  const [audioRequestEditorTab, setAudioRequestEditorTab] = useState<'simple' | 'json'>('simple')
  const [audioStreamEnabled, setAudioStreamEnabled] = useState(false)
  const [audioVoicesLoading, setAudioVoicesLoading] = useState(false)
  const [audioVoicesErr, setAudioVoicesErr] = useState<string | null>(null)
  const [transcribeModel, setTranscribeModel] = useState<string>(TRANSCRIBE_FALLBACK_IDS[0]!)
  const [transcribeFile, setTranscribeFile] = useState<File | null>(null)
  const [transcribeSending, setTranscribeSending] = useState(false)
  const [transcribeHttpStatus, setTranscribeHttpStatus] = useState<number | null>(null)
  const [transcribeResponseText, setTranscribeResponseText] = useState('')
  const [transcribeErr, setTranscribeErr] = useState<string | null>(null)
  const audioTtsPreviewObjectURLRef = useRef<string | null>(null)
  const [audioTtsPreviewURL, setAudioTtsPreviewURL] = useState<string | null>(null)
  const ttsPreviewAudioRef = useRef<HTMLAudioElement | null>(null)
  const [ttsPreviewAutoplayHint, setTtsPreviewAutoplayHint] = useState<string | null>(null)
  const speechLiveRef = useRef<SpeechLivePlayback | null>(null)
  const [ttsLiveMseURL, setTtsLiveMseURL] = useState<string | null>(null)
  const [ttsLiveKind, setTtsLiveKind] = useState<SpeechLiveKind | null>(null)
  const [streamLiveHint, setStreamLiveHint] = useState<string | null>(null)
  const ttsLiveMseAudioRef = useRef<HTMLAudioElement | null>(null)
  /** When set, the next final preview URL skips autoplay so it does not overlap live PCM/MSE output. */
  const suppressFinalTtsAutoplayRef = useRef(false)

  const disposeLiveStreamUi = useCallback(() => {
    suppressFinalTtsAutoplayRef.current = false
    speechLiveRef.current?.dispose()
    speechLiveRef.current = null
    setTtsLiveMseURL(null)
    setTtsLiveKind(null)
    setStreamLiveHint(null)
  }, [])

  const replaceAudioTtsPreview = useCallback((next: string | null) => {
    if (audioTtsPreviewObjectURLRef.current) {
      URL.revokeObjectURL(audioTtsPreviewObjectURLRef.current)
      audioTtsPreviewObjectURLRef.current = null
    }
    if (next) {
      audioTtsPreviewObjectURLRef.current = next
    }
    setAudioTtsPreviewURL(next)
    if (!next) {
      setTtsPreviewAutoplayHint(null)
    }
  }, [])

  useEffect(() => {
    return () => {
      if (audioTtsPreviewObjectURLRef.current) {
        URL.revokeObjectURL(audioTtsPreviewObjectURLRef.current)
      }
      speechLiveRef.current?.dispose()
      speechLiveRef.current = null
    }
  }, [])

  /** After a new preview URL is set, try autoplay once unless suppressed (e.g. after live PCM/MSE stream). */
  useEffect(() => {
    const url = audioTtsPreviewURL
    if (!url) {
      return
    }
    if (suppressFinalTtsAutoplayRef.current) {
      suppressFinalTtsAutoplayRef.current = false
      setTtsPreviewAutoplayHint(
        'Full clip is ready below. Autoplay is off so it does not overlap the live stream. Press play when you want the file version.',
      )
      return
    }
    const el = ttsPreviewAudioRef.current
    if (!el) {
      return
    }
    let cancelled = false
    let played = false
    const tryPlay = () => {
      if (cancelled || played) return
      played = true
      void el.play().then(
        () => {
          if (!cancelled) setTtsPreviewAutoplayHint(null)
        },
        () => {
          if (!cancelled) {
            setTtsPreviewAutoplayHint(
              'Audio did not start automatically. Press play on the player above.',
            )
          }
        },
      )
    }
    const onCanPlay = () => {
      tryPlay()
    }
    el.addEventListener('canplay', onCanPlay)
    if (el.readyState >= HTMLMediaElement.HAVE_FUTURE_DATA) {
      tryPlay()
    }
    return () => {
      cancelled = true
      el.removeEventListener('canplay', onCanPlay)
    }
  }, [audioTtsPreviewURL])

  /** Try autoplay for MSE live &lt;audio&gt; when URL is set. */
  useEffect(() => {
    const url = ttsLiveMseURL
    if (!url) return
    const el = ttsLiveMseAudioRef.current
    if (!el) return
    let cancelled = false
    let played = false
    const tryPlay = () => {
      if (cancelled || played) return
      played = true
      void el.play().catch(() => undefined)
    }
    el.addEventListener('canplay', tryPlay, { once: true })
    if (el.readyState >= HTMLMediaElement.HAVE_FUTURE_DATA) tryPlay()
    return () => {
      cancelled = true
      el.removeEventListener('canplay', tryPlay)
    }
  }, [ttsLiveMseURL])

  const audioModelOptions = useMemo(() => {
    if (!audioModelRows.length && !audioModelIds.length) {
      return AUDIO_FALLBACK_IDS.map((id) => ({
        value: id,
        label: id,
        badges: ttsModelBadges(undefined, id),
      }))
    }
    if (audioModelRows.length) {
      return audioModelRows.map((row) => ({
        value: row.id,
        label: row.id,
        badges: ttsModelBadges(row),
      }))
    }
    return audioModelIds.map((id) => ({
      value: id,
      label: id,
      badges: ttsModelBadges(undefined, id),
    }))
  }, [audioModelRows, audioModelIds])

  const selectedAudioModelRow = useMemo(
    () => audioModelRows.find((r) => r.id === audioModel),
    [audioModelRows, audioModel],
  )

  const audioInstructEnabled = useMemo(
    () => modelSupportsTtsInstructions(selectedAudioModelRow, audioModel),
    [selectedAudioModelRow, audioModel],
  )

  const audioVoiceGroups = useMemo(
    () => uniqueTtsVoiceGroups(audioVoicesCatalog),
    [audioVoicesCatalog],
  )

  const audioVoicesFiltered = useMemo(() => {
    if (!audioVoiceGroupFilter) {
      return audioVoicesCatalog
    }
    return audioVoicesCatalog.filter((r) => r.group === audioVoiceGroupFilter)
  }, [audioVoicesCatalog, audioVoiceGroupFilter])

  const audioVoiceSelectOptions = useMemo(() => {
    const base = audioVoicesFiltered.map((r) => {
      const nm = r.name.trim()
      return {
        value: r.id,
        label: nm && nm !== r.id ? `${r.id} — ${nm}` : r.id,
      }
    })
    // Keep selection visible when it belongs to another group of *this* catalog
    // (user switched group filter). Do not inject voices from a previous engine.
    const ids = new Set(base.map((o) => o.value))
    if (
      audioSelectedVoiceId.trim() &&
      !ids.has(audioSelectedVoiceId) &&
      audioVoicesCatalog.some((r) => r.id === audioSelectedVoiceId)
    ) {
      const row = audioVoicesCatalog.find((r) => r.id === audioSelectedVoiceId)!
      const nm = row.name.trim()
      const groupHint = row.group ? ` · ${ttsVoiceGroupLabel(row.group)}` : ''
      return [
        {
          value: row.id,
          label: `${nm && nm !== row.id ? `${row.id} — ${nm}` : row.id}${groupHint}`,
        },
        ...base,
      ]
    }
    return base.length > 0
      ? base
      : [
          {
            value: audioSelectedVoiceId.trim() || 'alloy',
            label: `${audioSelectedVoiceId.trim() || 'alloy'} (default)`,
          },
        ]
  }, [audioVoicesFiltered, audioVoicesCatalog, audioSelectedVoiceId])

  const audioVoiceGroupOptions = useMemo(() => {
    if (audioVoiceGroups.length === 0) {
      return []
    }
    return [
      { value: '', label: `All groups (${audioVoicesCatalog.length})` },
      ...audioVoiceGroups.map((g) => {
        const n = audioVoicesCatalog.filter((r) => r.group === g).length
        return { value: g, label: `${ttsVoiceGroupLabel(g)} (${n})` }
      }),
    ]
  }, [audioVoiceGroups, audioVoicesCatalog])

  const audioSelectedVoiceDetail = useMemo(() => {
    return audioVoicesCatalog.find((r) => r.id === audioSelectedVoiceId) ?? null
  }, [audioVoicesCatalog, audioSelectedVoiceId])

  const transcribeModelOptions = useMemo(() => {
    if (!transcribeModelIds.length) {
      return [...TRANSCRIBE_FALLBACK_IDS] as string[]
    }
    return transcribeModelIds
  }, [transcribeModelIds])

  const loadModels = useCallback(async () => {
    setModelsErr(null)
    try {
      const audList = await fetchRouterModels(routerBaseURL, { capability: 'audio', apiEnv })
      const rows = audList.data
      const speechRows = rows
        .filter((r) => rowHasInboundApi(r, INBOUND_OPENAI_AUDIO_SPEECH))
        .slice()
        .sort((a, b) => a.id.localeCompare(b.id))
      const audIds = speechRows.map((r) => r.id)
      setAudioModelRows(speechRows)
      setAudioModelIds(audIds)
      if (audIds.length) {
        setAudioModel((c) => pickAudioForIds(audIds, c))
        setAudioBody((b) => {
          let cur: string = AUDIO_FALLBACK_IDS[0]!
          try {
            const m = (JSON.parse(b) as { model?: string }).model
            if (typeof m === 'string' && m) {
              cur = m
            }
          } catch {
            /* use default */
          }
          const picked = pickAudioForIds(audIds, cur)
          const next = setAudioModelInJson(b, picked)
          queueMicrotask(() => {
            const p = parseAudioSimpleFieldsFromBody(next)
            setAudioSimpleInput(p.input)
            setAudioSelectedVoiceId(p.voice)
            setAudioSimpleInstructions(p.instructions)
          })
          return next
        })
      }

      const trSorted = rows
        .filter((r) => rowHasInboundApi(r, INBOUND_OPENAI_AUDIO_TRANSCRIPTIONS))
        .map((r) => r.id)
        .sort()
      const trIds = trSorted.length > 0 ? trSorted : ([...TRANSCRIBE_FALLBACK_IDS] as string[])
      setTranscribeModelIds(trSorted)
      setTranscribeModel((c) => pickTranscribeForIds(trIds, c))
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setAudioModelRows([])
      setAudioModelIds([])
      setTranscribeModelIds([])
      setTranscribeModel((c) => pickTranscribeForIds([...TRANSCRIBE_FALLBACK_IDS], c))
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- load on mount / env
    void loadModels()
  }, [loadModels])

  useEffect(() => {
    // NB: an empty routerBaseURL is a valid same-origin config (deploy injects
    // apiBaseUrl:""), so do NOT gate on routerBaseURL being non-empty — the fetch
    // below resolves to a relative `/v1/audio/voices` URL in that case. Gating here
    // was the "voices stuck on alloy" bug: the effect bailed and left the catalog
    // empty, collapsing the Voice picker to the alloy default.
    if (tab !== 'audio') {
      return
    }
    let cancelled = false
    const ac = new AbortController()
    ;(async () => {
      setAudioVoicesLoading(true)
      setAudioVoicesErr(null)
      setAudioVoicesCatalog([])
      setAudioVoiceGroupFilter('')
      try {
        const base = routerBaseURL.replace(/\/$/, '')
        const res = await fetch(`${base}/v1/audio/voices?model=${encodeURIComponent(audioModel)}`, {
          headers: authHeaders(apiEnv),
          signal: ac.signal,
        })
        const t = await res.text()
        if (cancelled) return
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}: ${t.slice(0, 500)}`)
        }
        let j: unknown
        try {
          j = JSON.parse(t) as unknown
        } catch {
          throw new Error('voice list response was not valid JSON')
        }
        const data =
          j && typeof j === 'object' && 'data' in j ? (j as { data: unknown }).data : undefined
        if (!Array.isArray(data)) {
          throw new Error('voice list JSON missing data array')
        }
        const catalog: AudioVoiceCatalogRow[] = []
        for (const row of data) {
          if (!row || typeof row !== 'object' || !('id' in row)) continue
          const idRaw = (row as { id: unknown }).id
          const id = typeof idRaw === 'string' ? idRaw.trim() : ''
          if (!id) continue
          const nameRaw = (row as { name?: unknown }).name
          const descRaw = (row as { description?: unknown }).description
          const groupRaw = (row as { group?: unknown }).group
          catalog.push({
            id,
            name: typeof nameRaw === 'string' ? nameRaw : '',
            description: typeof descRaw === 'string' ? descRaw : '',
            group: typeof groupRaw === 'string' ? groupRaw.trim() : '',
          })
        }
        setAudioVoicesCatalog(catalog)
        setAudioSelectedVoiceId((cur) => {
          if (catalog.some((r) => r.id === cur)) {
            return cur
          }
          if (catalog.length > 0) {
            return catalog[0]!.id
          }
          // Empty catalog (e.g. ICL clone ids): keep free-form id from JSON, else alloy.
          return cur.trim() ? cur : 'alloy'
        })
      } catch (e) {
        if (cancelled) return
        if (e instanceof Error && e.name === 'AbortError') return
        setAudioVoicesErr(e instanceof Error ? e.message : String(e))
      } finally {
        if (!cancelled) setAudioVoicesLoading(false)
      }
    })()
    return () => {
      cancelled = true
      ac.abort()
    }
  }, [tab, routerBaseURL, audioModel, apiEnv])

  function applyAudioModel(m: string) {
    replaceAudioTtsPreview(null)
    disposeLiveStreamUi()
    setAudioModel(m)
    setAudioBody((b) => {
      const next = setAudioModelInJson(b, m)
      queueMicrotask(() => {
        const p = parseAudioSimpleFieldsFromBody(next)
        setAudioSimpleInput(p.input)
        setAudioSelectedVoiceId(p.voice)
        setAudioSimpleInstructions(p.instructions)
      })
      return next
    })
  }

  function switchAudioRequestTab(next: 'simple' | 'json') {
    if (next === audioRequestEditorTab) {
      return
    }
    if (next === 'json' && audioRequestEditorTab === 'simple') {
      const merged = mergeAudioPayloadSimple(
        audioBody,
        audioModel,
        audioSimpleInput,
        audioSelectedVoiceId,
        audioStreamEnabled,
        {
          instructions: audioSimpleInstructions,
          includeInstructions: audioInstructEnabled,
        },
      )
      setAudioBody(JSON.stringify(merged, null, 2))
    } else if (next === 'simple' && audioRequestEditorTab === 'json') {
      const p = parseAudioSimpleFieldsFromBody(audioBody)
      setAudioSimpleInput(p.input)
      setAudioSelectedVoiceId(p.voice)
      setAudioSimpleInstructions(p.instructions)
      setAudioStreamEnabled(streamFlagFromAudioJson(audioBody))
    }
    setAudioRequestEditorTab(next)
  }

  function applyTranscribeModel(m: string) {
    setTranscribeModel(m)
  }

  async function sendAudio() {
    setAudioSending(true)
    setAudioErr(null)
    setAudioResponseText('')
    setAudioHttpStatus(null)
    replaceAudioTtsPreview(null)
    disposeLiveStreamUi()
    suppressFinalTtsAutoplayRef.current = false
    const base = routerBaseURL
    let payload: object
    let streamRequested: boolean
    let pcmEarly: PcmLivePlayer | null = null
    try {
      if (audioRequestEditorTab === 'json') {
        payload = JSON.parse(audioBody) as object
        streamRequested = streamFlagFromAudioJson(audioBody)
      } else {
        payload = mergeAudioPayloadSimple(
          audioBody,
          audioModel,
          audioSimpleInput,
          audioSelectedVoiceId,
          audioStreamEnabled,
          {
            instructions: audioSimpleInstructions,
            includeInstructions: audioInstructEnabled,
          },
        )
        streamRequested = audioStreamEnabled
      }
      if (streamRequested && wantsPcmLivePlayback(payload, '')) {
        pcmEarly = new PcmLivePlayer(OPENAI_TTS_PCM_SAMPLE_RATE_HZ)
        pcmEarly.armFromUserGesture()
      }
    } catch (e) {
      pcmEarly?.dispose()
      setAudioErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setAudioSending(false)
      return
    }
    try {
      const res = await fetch(`${base}/v1/audio/speech`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setAudioHttpStatus(res.status)
      const ct = (res.headers.get('content-type') || '').toLowerCase()
      if (res.ok && ct.includes('text/event-stream')) {
        pcmEarly?.dispose()
        const t = await res.text()
        setAudioResponseText(
          `SSE / event-stream body (${t.length} chars). Dashboard does not decode SSE audio here.\n${t.slice(0, 6000)}${t.length > 6000 ? '\n…' : ''}`,
        )
        return
      }
      if (res.ok && (ct.startsWith('audio/') || ct === 'application/octet-stream')) {
        const headerCt = (res.headers.get('content-type') || '').trim()
        const blobType =
          headerCt.startsWith('audio/') || headerCt === 'application/octet-stream'
            ? headerCt
            : 'audio/mpeg'
        const ctLine = res.headers.get('content-type') || '—'
        if (streamRequested) {
          let live: SpeechLivePlayback | null = null
          try {
            live = await attachSpeechLivePlayback({
              payload,
              contentTypeHeader: headerCt,
              pcmEarly,
              setLiveMseUrl: setTtsLiveMseURL,
            })
            pcmEarly = null
            speechLiveRef.current = live
            setTtsLiveKind(live.kind)
            if (live.kind === 'mse') {
              await new Promise<void>((r) => requestAnimationFrame(() => r()))
            }

            const parts: Uint8Array[] = []
            let total = 0
            let chunkCount = 0
            let lastFlush = 0
            const throttleMs = 200
            const reader = res.body?.getReader()
            if (!reader) {
              const buf = (await res.arrayBuffer()) as ArrayBuffer
              const u8 = new Uint8Array(buf)
              parts.push(u8)
              total = u8.byteLength
              chunkCount = 1
              live.pushDelta(u8)
            } else {
              for (;;) {
                const { done, value } = await reader.read()
                if (done) break
                if (value?.byteLength) {
                  parts.push(value)
                  total += value.byteLength
                  chunkCount += 1
                  live.pushDelta(value)
                  const now = Date.now()
                  if (now - lastFlush >= throttleMs) {
                    lastFlush = now
                    setAudioResponseText(
                      `Streaming live (${live.kind})… ${total} bytes · ${chunkCount} chunk(s). Full clip (below) is separate and does not interrupt live playback.\nContent-Type: ${ctLine}`,
                    )
                  }
                }
              }
            }

            await live.finish()

            if (live.kind === 'mse') {
              await new Promise<void>((r) => requestAnimationFrame(() => r()))
              const mseEl = ttsLiveMseAudioRef.current
              if (mseEl && !mseEl.ended) {
                void mseEl.play().catch(() => undefined)
                await waitMediaEndedOrTimeout(mseEl, 120_000)
              }
            }

            if (live.kind === 'pcm' || live.kind === 'mse') {
              suppressFinalTtsAutoplayRef.current = true
            }

            const merged = concatUint8Parts(parts)
            const buf = merged.buffer.slice(
              merged.byteOffset,
              merged.byteOffset + merged.byteLength,
            ) as ArrayBuffer

            const useWavFinal = live.kind === 'pcm' && wantsPcmLivePlayback(payload, ct)
            const finalBlob = useWavFinal
              ? pcm16MonoLeToWavBlob(merged, OPENAI_TTS_PCM_SAMPLE_RATE_HZ)
              : new Blob([buf], { type: blobType || 'audio/mpeg' })
            replaceAudioTtsPreview(URL.createObjectURL(finalBlob))

            if (live.kind === 'none') {
              setStreamLiveHint(
                'Low-latency live playback uses response_format "pcm" (Web Audio) or a MediaSource-supported container. This response was buffered until complete.',
              )
            } else {
              setStreamLiveHint(
                'Live used Web Audio or MSE; the full clip appears below without autoplay so it does not overlap the end of the live stream. Press play on the full clip to replay.',
              )
            }
            setAudioResponseText(
              `Binary audio response: ${buf.byteLength} bytes\nContent-Type: ${ctLine}\nLive path: ${live.kind}`,
            )
          } finally {
            live?.dispose()
            speechLiveRef.current = null
            setTtsLiveMseURL(null)
            setTtsLiveKind(null)
          }
          return
        }
        pcmEarly?.dispose()
        const buf = await res.arrayBuffer()
        const blob = new Blob([buf], { type: blobType || 'audio/mpeg' })
        replaceAudioTtsPreview(URL.createObjectURL(blob))
        setAudioResponseText(
          `Binary audio response: ${buf.byteLength} bytes\nContent-Type: ${ctLine}`,
        )
        return
      }
      pcmEarly?.dispose()
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setAudioResponseText(JSON.stringify(j, null, 2))
      } catch {
        setAudioResponseText(t)
      }
      if (!res.ok) {
        setAudioErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      pcmEarly?.dispose()
      setAudioErr(e instanceof Error ? e.message : String(e))
    } finally {
      setAudioSending(false)
    }
  }

  async function sendTranscribe() {
    setTranscribeSending(true)
    setTranscribeErr(null)
    setTranscribeResponseText('')
    setTranscribeHttpStatus(null)
    const base = routerBaseURL
    if (!transcribeFile) {
      setTranscribeErr('Choose an audio file to upload.')
      setTranscribeSending(false)
      return
    }
    try {
      const fd = new FormData()
      fd.append('model', transcribeModel)
      fd.append('file', transcribeFile)
      const res = await fetch(`${base}/v1/audio/transcriptions`, {
        method: 'POST',
        headers: authHeadersMultipart(apiEnv),
        body: fd,
      })
      setTranscribeHttpStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setTranscribeResponseText(JSON.stringify(j, null, 2))
      } catch {
        setTranscribeResponseText(t)
      }
      if (!res.ok) {
        setTranscribeErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      setTranscribeErr(e instanceof Error ? e.message : String(e))
    } finally {
      setTranscribeSending(false)
    }
  }

  const originOrBase =
    routerBaseURL || (typeof window !== 'undefined' ? window.location.origin : '')

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Audio</h1>
        <p className="mt-1 text-sm text-slate-500">
          Speech and transcription over{' '}
          <code className="text-emerald-400/80">/v1/audio/speech</code> and{' '}
          <code className="text-teal-400/80">/v1/audio/transcriptions</code>. Multimodal audio in{' '}
          <Link className="text-sky-400/90 hover:underline" to="../chat">
            Chat
          </Link>{' '}
          <span className="text-slate-600">·</span> Responses. API keys:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          . Model ids:{' '}
          <Link className="text-slate-300/90 hover:underline" to="../models">
            Models
          </Link>
          .
        </p>
      </div>

      <div
        className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
        role="tablist"
        aria-label="Audio mode"
      >
        <button
          type="button"
          role="tab"
          id="audio-tab-tts"
          aria-selected={tab === 'audio'}
          onClick={() => setTab('audio')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (tab === 'audio'
              ? 'border-emerald-500/45 bg-emerald-950/35 text-emerald-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Volume2 className="h-4 w-4 shrink-0" />
          Audio
        </button>
        <button
          type="button"
          role="tab"
          id="audio-tab-transcribe"
          aria-selected={tab === 'transcribe'}
          onClick={() => setTab('transcribe')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (tab === 'transcribe'
              ? 'border-teal-500/45 bg-teal-950/35 text-teal-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Mic className="h-4 w-4 shrink-0" />
          Transcribe
        </button>
      </div>

      {modelsErr ? (
        <p className="flex items-start gap-2 text-xs text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            Could not load audio models: {modelsErr}. Using fallback ids — check{' '}
            <Link className="text-cyan-400/90 hover:underline" to="../settings">
              Settings
            </Link>{' '}
            or{' '}
            <Link className="text-cyan-400/90 hover:underline" to="../models">
              Models
            </Link>
            .
          </span>
        </p>
      ) : null}

      {tab === 'audio' ? (
        <div
          className="space-y-6"
          role="tabpanel"
          id="tabpanel-audio-tts"
          aria-labelledby="audio-tab-tts"
        >
          <div className="rounded-xl border border-emerald-500/15 bg-slate-900/50 p-4">
            <h2 className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium text-slate-300">
              <span className="inline-flex items-center gap-2">
                <Volume2 className="h-4 w-4 text-emerald-400/90" />
                Audio speech / TTS
              </span>
              <span className="text-xs font-normal text-slate-500">
                Optional <span className="font-mono text-slate-400">stream: true</span> — enable
                below the request body, before Send. Models with an{' '}
                <span className="rounded border border-cyan-500/30 bg-cyan-950/45 px-1 py-0.5 text-[10px] font-medium text-cyan-100/90">
                  Instruct
                </span>{' '}
                badge accept a free-form delivery prompt.
              </span>
            </h2>
            <div className="mt-3 max-w-md">
              <label className="text-xs font-medium text-slate-500" htmlFor="audio-model-sel">
                Model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="audio-model-sel"
                  value={audioModel}
                  onChange={applyAudioModel}
                  options={audioModelOptions}
                  className="focus:border-emerald-500/50"
                />
              </div>
            </div>
            <label
              className="mt-3 block text-xs font-medium text-slate-500"
              htmlFor="audio-voice-sel"
            >
              Voice (from GET /v1/audio/voices)
            </label>
            {audioVoicesErr ? (
              <p className="mt-1 text-xs text-amber-300/90">{audioVoicesErr}</p>
            ) : null}
            <div
              className={
                'mt-1 grid max-w-2xl gap-2 ' +
                (audioVoiceGroupOptions.length > 0 ? 'sm:grid-cols-[minmax(0,11rem)_1fr]' : '')
              }
            >
              {audioVoiceGroupOptions.length > 0 ? (
                <div className="min-w-0">
                  <label className="sr-only" htmlFor="audio-voice-group-sel">
                    Voice group
                  </label>
                  <DashboardSelect
                    id="audio-voice-group-sel"
                    value={audioVoiceGroupFilter}
                    onChange={(g) => {
                      setAudioVoiceGroupFilter(g)
                      if (!g) return
                      setAudioSelectedVoiceId((cur) => {
                        const stillOk = audioVoicesCatalog.some(
                          (r) => r.id === cur && r.group === g,
                        )
                        if (stillOk) return cur
                        const first = audioVoicesCatalog.find((r) => r.group === g)
                        return first?.id ?? cur
                      })
                    }}
                    options={audioVoiceGroupOptions}
                    disabled={audioVoicesLoading}
                    className="focus:border-emerald-500/50"
                  />
                </div>
              ) : null}
              <div className="min-w-0">
                <DashboardSelect
                  id="audio-voice-sel"
                  value={audioSelectedVoiceId}
                  onChange={(v) => setAudioSelectedVoiceId(v)}
                  options={audioVoiceSelectOptions}
                  disabled={audioVoicesLoading}
                  listMaxHeightClass="max-h-72"
                  className="focus:border-emerald-500/50"
                />
              </div>
            </div>
            <div
              className="mt-2 max-h-24 overflow-y-auto rounded-lg border border-slate-700/40 bg-slate-950/40 px-2 py-2 text-xs leading-snug text-slate-400"
              aria-live="polite"
            >
              {audioVoicesLoading ? (
                <span className="text-slate-500">Loading voice details…</span>
              ) : audioSelectedVoiceDetail ? (
                <>
                  {audioSelectedVoiceDetail.group ? (
                    <span className="mr-2 inline-block rounded border border-slate-600/50 bg-slate-900/80 px-1.5 py-0.5 text-[10px] font-medium text-slate-300">
                      {ttsVoiceGroupLabel(audioSelectedVoiceDetail.group)}
                    </span>
                  ) : null}
                  {audioSelectedVoiceDetail.description.trim() ? (
                    audioSelectedVoiceDetail.description.trim()
                  ) : (
                    <span className="text-slate-500">No description for this voice.</span>
                  )}
                </>
              ) : audioVoicesCatalog.length === 0 ? (
                <span className="text-slate-500">
                  No voices returned for this model; using free-form voice id (e.g. OpenAI
                  defaults).
                </span>
              ) : (
                <span className="text-slate-500">No description for this voice.</span>
              )}
            </div>
            <p className="mt-3 font-mono text-[11px] text-slate-500">
              {originOrBase}/v1/audio/speech
            </p>
            <div
              className="mt-3 flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
              role="tablist"
              aria-label="TTS request editor"
            >
              <button
                type="button"
                role="tab"
                aria-selected={audioRequestEditorTab === 'simple'}
                onClick={() => switchAudioRequestTab('simple')}
                className={
                  'inline-flex min-h-8 grow items-center justify-center rounded-md border px-2.5 py-1.5 text-xs font-medium transition sm:grow-0 ' +
                  (audioRequestEditorTab === 'simple'
                    ? 'border-emerald-500/45 bg-emerald-950/35 text-emerald-100'
                    : 'border-transparent text-slate-400 hover:text-slate-200')
                }
              >
                Simple
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={audioRequestEditorTab === 'json'}
                onClick={() => switchAudioRequestTab('json')}
                className={
                  'inline-flex min-h-8 grow items-center justify-center rounded-md border px-2.5 py-1.5 text-xs font-medium transition sm:grow-0 ' +
                  (audioRequestEditorTab === 'json'
                    ? 'border-emerald-500/45 bg-emerald-950/35 text-emerald-100'
                    : 'border-transparent text-slate-400 hover:text-slate-200')
                }
              >
                JSON body
              </button>
            </div>
            {audioRequestEditorTab === 'simple' ? (
              <div
                className={
                  'mt-3 grid gap-3 ' + (audioInstructEnabled ? 'sm:grid-cols-2' : 'grid-cols-1')
                }
              >
                <div className="min-w-0">
                  <label
                    className="block text-xs font-medium text-slate-500"
                    htmlFor="audio-simple-input"
                  >
                    Input text
                  </label>
                  <textarea
                    id="audio-simple-input"
                    value={audioSimpleInput}
                    onChange={(e) => setAudioSimpleInput(e.target.value)}
                    rows={5}
                    spellCheck={true}
                    className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 text-sm text-slate-200 placeholder:text-slate-600 focus:border-emerald-500/50 focus:outline-none"
                  />
                </div>
                {audioInstructEnabled ? (
                  <div className="min-w-0">
                    <label
                      className="flex flex-wrap items-center gap-2 text-xs font-medium text-slate-500"
                      htmlFor="audio-simple-instructions"
                    >
                      <span>Instructions</span>
                      <span className="rounded border border-cyan-500/30 bg-cyan-950/45 px-1.5 py-0.5 text-[10px] font-medium leading-tight text-cyan-100/90">
                        Instruct
                      </span>
                    </label>
                    <textarea
                      id="audio-simple-instructions"
                      value={audioSimpleInstructions}
                      onChange={(e) => setAudioSimpleInstructions(e.target.value)}
                      rows={5}
                      spellCheck={true}
                      placeholder='e.g. "Speak warmly…" / "用痛心的语气说"'
                      title="Free-form delivery prompt (instructions). Volcengine Ark → context_texts. Leave empty to omit."
                      className="mt-1 w-full rounded-lg border border-cyan-500/25 bg-slate-950/80 px-3 py-2 text-sm text-slate-200 placeholder:text-slate-600 focus:border-cyan-500/45 focus:outline-none"
                    />
                  </div>
                ) : null}
              </div>
            ) : (
              <>
                <label
                  className="mt-3 block text-xs font-medium text-slate-500"
                  htmlFor="audio-req-body"
                >
                  JSON body
                </label>
                <textarea
                  id="audio-req-body"
                  value={audioBody}
                  onChange={(e) => setAudioBody(e.target.value)}
                  rows={12}
                  spellCheck={false}
                  className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-emerald-500/50 focus:outline-none"
                />
              </>
            )}
            <div className="mt-4 rounded-lg border border-emerald-500/35 bg-emerald-950/25 px-3 py-3 ring-1 ring-emerald-500/20">
              <label
                className="inline-flex cursor-pointer items-center gap-2 text-sm font-medium text-emerald-100/95"
                htmlFor="audio-stream-chk"
              >
                <input
                  id="audio-stream-chk"
                  type="checkbox"
                  checked={
                    audioRequestEditorTab === 'simple'
                      ? audioStreamEnabled
                      : streamFlagFromAudioJson(audioBody)
                  }
                  onChange={(e) => {
                    const on = e.target.checked
                    if (audioRequestEditorTab === 'json') {
                      setAudioBody((prev) => setStreamInAudioJson(prev, on))
                    }
                    setAudioStreamEnabled(on)
                  }}
                  className="h-4 w-4 shrink-0 rounded border-slate-500 bg-slate-900 text-emerald-500 accent-emerald-500 focus:ring-2 focus:ring-emerald-500/50"
                />
                <span>
                  Stream response (
                  <span className="font-mono text-xs text-emerald-400/90">stream: true</span>)
                </span>
              </label>
              <p className="mt-2 text-xs leading-snug text-slate-400">
                {audioRequestEditorTab === 'simple' ? (
                  <>
                    Adds <span className="font-mono text-slate-400">stream: true</span> to the JSON
                    body when checked. Supported when the routed upstream streams TTS (OpenAI
                    passthrough, Inworld, xAI). For low-latency live playback in the dashboard, use{' '}
                    <span className="font-mono text-slate-400">
                      response_format: &quot;pcm&quot;
                    </span>{' '}
                    (Web Audio) or a MediaSource-supported container; otherwise the stream is
                    buffered until complete.
                  </>
                ) : (
                  <>
                    Toggles{' '}
                    <span className="font-mono text-slate-400">&quot;stream&quot;: true</span> in
                    the JSON body above (fix JSON if the checkbox does nothing). For live playback
                    while bytes arrive, prefer{' '}
                    <span className="font-mono text-slate-400">
                      &quot;response_format&quot;: &quot;pcm&quot;
                    </span>
                    .
                  </>
                )}
              </p>
            </div>
            <div className="mt-4 flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void sendAudio()}
                disabled={audioSending}
                className="inline-flex items-center gap-2 rounded-md border border-emerald-500/40 bg-emerald-950/25 px-4 py-2 text-sm font-medium text-emerald-100 hover:bg-emerald-900/35 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {audioSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() => {
                  replaceAudioTtsPreview(null)
                  disposeLiveStreamUi()
                  const next = defaultAudioBody(audioModel)
                  setAudioBody(next)
                  const p = parseAudioSimpleFieldsFromBody(next)
                  setAudioSimpleInput(p.input)
                  setAudioSelectedVoiceId(p.voice)
                  setAudioSimpleInstructions(p.instructions)
                  setAudioStreamEnabled(false)
                }}
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Reset template
              </button>
            </div>
          </div>
          <div className="rounded-xl border border-emerald-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {audioErr ? <p className="mt-2 text-sm text-amber-300/90">{audioErr}</p> : null}
            {audioHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {audioHttpStatus}</p>
            ) : null}
            {ttsLiveKind === 'pcm' && audioSending ? (
              <p className="mt-2 text-xs font-medium text-sky-200/90">
                Live: PCM streaming (Web Audio)
              </p>
            ) : null}
            {ttsLiveMseURL ? (
              <div className="mt-2 space-y-1">
                <p className="text-xs font-medium text-sky-200/90">Live: MediaSource stream</p>
                <audio
                  ref={ttsLiveMseAudioRef}
                  controls
                  playsInline
                  src={ttsLiveMseURL}
                  className="w-full max-w-md rounded-md border border-sky-500/35 bg-slate-950/90"
                />
              </div>
            ) : null}
            {streamLiveHint ? (
              <p className="mt-2 text-xs text-slate-400">{streamLiveHint}</p>
            ) : null}
            {audioTtsPreviewURL ? (
              <div className="mt-3 space-y-1">
                <audio
                  ref={ttsPreviewAudioRef}
                  controls
                  playsInline
                  src={audioTtsPreviewURL}
                  className="w-full max-w-md rounded-md border border-emerald-500/25 bg-slate-950/90"
                />
                {ttsPreviewAutoplayHint ? (
                  <p className="text-xs text-amber-200/90">{ttsPreviewAutoplayHint}</p>
                ) : null}
              </div>
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {audioResponseText || (audioSending ? '…' : '—')}
            </pre>
          </div>
        </div>
      ) : null}

      {tab === 'transcribe' ? (
        <div
          className="space-y-6"
          role="tabpanel"
          id="tabpanel-audio-transcribe"
          aria-labelledby="audio-tab-transcribe"
        >
          <div className="rounded-xl border border-teal-500/15 bg-slate-900/50 p-4">
            <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
              <Mic className="h-4 w-4 text-teal-400/90" />
              Transcriptions / STT (HTTP)
            </h2>
            <p className="mt-2 text-xs leading-snug text-slate-500">
              OpenAI-style multipart: <code className="text-slate-400">model</code> +{' '}
              <code className="text-slate-400">file</code>. Models listed here match the router{' '}
              <code className="text-slate-400">audio</code> capability with transcription ids (e.g.
              whisper, transcribe).
            </p>
            <div className="mt-3 max-w-md">
              <label className="text-xs font-medium text-slate-500" htmlFor="transcribe-model-sel">
                Model
              </label>
              <div className="mt-1">
                <DashboardSelect
                  id="transcribe-model-sel"
                  value={transcribeModel}
                  onChange={applyTranscribeModel}
                  options={transcribeModelOptions.map((id) => ({ value: id, label: id }))}
                  className="focus:border-teal-500/50"
                />
              </div>
            </div>
            <div className="mt-3">
              <label className="text-xs font-medium text-slate-500" htmlFor="transcribe-file">
                Audio file
              </label>
              <input
                id="transcribe-file"
                type="file"
                accept="audio/*,.mp3,.wav,.m4a,.webm,.ogg,.flac"
                className="mt-1 block w-full max-w-md text-xs text-slate-300 file:mr-2 file:rounded-md file:border file:border-teal-500/30 file:bg-teal-950/40 file:px-2 file:py-1 file:text-teal-100"
                onChange={(e) => {
                  const f = e.target.files?.[0]
                  setTranscribeFile(f ?? null)
                }}
              />
            </div>
            <p className="mt-2 font-mono text-[11px] text-slate-500">
              {originOrBase}/v1/audio/transcriptions
            </p>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void sendTranscribe()}
                disabled={transcribeSending || !transcribeFile}
                className="inline-flex items-center gap-2 rounded-md border border-teal-500/40 bg-teal-950/25 px-4 py-2 text-sm font-medium text-teal-100 hover:bg-teal-900/35 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {transcribeSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() => {
                  setTranscribeFile(null)
                  const el = document.getElementById('transcribe-file') as HTMLInputElement | null
                  if (el) el.value = ''
                }}
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Clear file
              </button>
            </div>
          </div>
          <div className="rounded-xl border border-teal-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {transcribeErr ? (
              <p className="mt-2 text-sm text-amber-300/90">{transcribeErr}</p>
            ) : null}
            {transcribeHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {transcribeHttpStatus}</p>
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {transcribeResponseText || (transcribeSending ? '…' : '—')}
            </pre>
          </div>
        </div>
      ) : null}
    </div>
  )
}
