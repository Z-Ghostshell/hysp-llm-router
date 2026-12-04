import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react'
import {
  Check,
  Copy,
  Filter,
  Headphones,
  Loader2,
  Mic,
  Radio,
  Unplug,
  Volume2,
  Wand2,
} from 'lucide-react'
import {
  getRouterRealtimeWebSocketUrl,
  isRouterVertexLiveModel,
  getStoredRouterApiKey,
  type DashboardApiEnv,
} from '../api/client'
import DashboardSelect from './DashboardSelect'

const RT_SUBPROTOCOL = 'realtime'
const OUT_RATE = 24000

const DEFAULT_OUT = `{
  "type": "session.update",
  "session": {
    "modalities": ["text"]
  }
}
`

const LOG_MAX_FIELD = 220
const LOG_MAX_JSON_INLINE = 360

type LogEntry = { id: number; raw: string }

function isLikelyB64Pcm(s: string): boolean {
  return s.length > 80 && /^[A-Za-z0-9+/=\s]+$/i.test(s.slice(0, 300))
}

function valuePreview(v: unknown, keyHint?: string): string {
  if (v === null) {
    return 'null'
  }
  if (v === undefined) {
    return 'undefined'
  }
  if (typeof v === 'string') {
    const isDeltaField =
      keyHint === 'delta' || keyHint === 'audio' || keyHint?.endsWith('_delta') === true
    if (isDeltaField && isLikelyB64Pcm(v)) {
      return `[base64; ${v.length} chars]`
    }
    if (v.length > LOG_MAX_FIELD) {
      return `${v.slice(0, LOG_MAX_FIELD)}…`
    }
    return v
  }
  if (typeof v === 'number' || typeof v === 'boolean') {
    return String(v)
  }
  if (Array.isArray(v)) {
    const s = JSON.stringify(v)
    return s.length > LOG_MAX_JSON_INLINE ? `${s.slice(0, LOG_MAX_JSON_INLINE)}…` : s
  }
  if (typeof v === 'object') {
    const s = JSON.stringify(v)
    return s.length > LOG_MAX_JSON_INLINE ? `${s.slice(0, LOG_MAX_JSON_INLINE)}…` : s
  }
  return String(v)
}

/** Surfaces `transcript` from top level or from `item` (e.g. output_audio). */
function findTranscriptMeta(j: Record<string, unknown>): {
  text: string | null
  fromItem: boolean
} {
  const top = j.transcript
  if (typeof top === 'string' && top.length > 0) {
    return { text: top, fromItem: false }
  }
  const it = j.item
  if (it && typeof it === 'object' && it !== null) {
    const t = (it as Record<string, unknown>).transcript
    if (typeof t === 'string' && t.length > 0) {
      return { text: t, fromItem: true }
    }
  }
  return { text: null, fromItem: false }
}

type LogRow = { k: string; v: string; mono?: boolean }

function rowsFromObject(j: Record<string, unknown>, skipKeys: Set<string>): LogRow[] {
  const rest: { k: string; v: string }[] = []
  for (const k of Object.keys(j).sort()) {
    if (skipKeys.has(k)) {
      continue
    }
    const v = j[k]
    rest.push({ k, v: valuePreview(v, k) })
  }
  return rest
}

/**
 * Read-only view for one WebSocket frame: headline, optional transcript, key/value rows.
 * Raw string is always kept in LogEntry for copy.
 */
function summarizeEventFrame(raw: string): {
  headline: string
  transcript: string | null
  itemType: string | null
  rows: LogRow[]
  /** Non-JSON frames (e.g. connection hints): show as-is, no key/value table. */
  plainText?: string
} {
  const trimmed = raw.trim()
  if (!trimmed) {
    return { headline: '(empty)', transcript: null, itemType: null, rows: [] }
  }
  let j: Record<string, unknown>
  try {
    j = JSON.parse(raw) as Record<string, unknown>
  } catch {
    const t = raw.trim()
    const isSession = t.startsWith('(')
    return {
      headline: isSession ? 'session' : 'text',
      transcript: null,
      itemType: null,
      rows: [],
      plainText: raw,
    }
  }
  const head = typeof j.type === 'string' && j.type.length > 0 ? j.type : 'event'
  const { text: trans, fromItem: transcriptFromItem } = findTranscriptMeta(j)
  const skip = new Set<string>(['type'])
  if (trans) {
    skip.add('transcript')
  }
  if (transcriptFromItem && trans) {
    skip.add('item')
  }
  let itemType: string | null = null
  const it = j.item
  if (it && typeof it === 'object' && it !== null) {
    const im = (it as Record<string, unknown>).type
    if (typeof im === 'string' && im.length) {
      itemType = im
    }
  }
  const rows = rowsFromObject(j, skip)
  if (it && typeof it === 'object' && it !== null && !transcriptFromItem) {
    const im = it as Record<string, unknown>
    const subSkip = new Set<string>(['type', 'transcript'])
    for (const r of rowsFromObject(im, subSkip)) {
      rows.push({ k: `item.${r.k}`, v: r.v, mono: r.mono })
    }
  }
  if (transcriptFromItem && trans && it && typeof it === 'object' && it !== null) {
    const im = it as Record<string, unknown>
    for (const k of Object.keys(im).sort()) {
      if (k === 'type' || k === 'transcript') {
        continue
      }
      rows.push({
        k: `item.${k}`,
        v: valuePreview(im[k], k),
        mono: k === 'id',
      })
    }
  }
  return { headline: head, transcript: trans, itemType, rows }
}

/** Stable key for filter / grouping (matches JSON `type` or session lines). */
function getLogEventTypeKey(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) {
    return '(empty)'
  }
  try {
    const o = JSON.parse(raw) as { type?: string }
    if (typeof o.type === 'string' && o.type.length > 0) {
      return o.type
    }
    return 'event'
  } catch {
    return trimmed.startsWith('(') ? 'session' : 'text'
  }
}

function floatToPcm16Resample(f32: Float32Array, inRate: number): Int16Array {
  const ratio = OUT_RATE / inRate
  const n = Math.max(0, Math.floor(f32.length * ratio))
  const out = new Int16Array(n)
  for (let i = 0; i < n; i++) {
    const srcF = (i + 0.5) / ratio - 0.5
    const j = Math.max(0, Math.min(f32.length - 2, Math.floor(srcF)))
    const t = srcF - j
    const s = f32[j]! * (1 - t) + f32[j + 1]! * t
    const c = Math.max(-1, Math.min(1, s))
    const u = Math.round(c * 32768)
    out[i] = Math.max(-32768, Math.min(32767, u))
  }
  return out
}

function int16ToBase64Pcm16(pcm: Int16Array): string {
  const u8 = new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength)
  let bin = ''
  for (let i = 0; i < u8.length; i++) {
    bin += String.fromCharCode(u8[i]!)
  }
  return btoa(bin)
}

/** Base64 PCM16 delta from server audio stream events (GA + legacy name). */
function getOutputAudioDeltaB64(j: Record<string, unknown>): string | null {
  const t = j.type
  if (t !== 'response.output_audio.delta' && t !== 'response.audio.delta') {
    return null
  }
  const d = j.delta
  return typeof d === 'string' && d.length > 0 ? d : null
}

/** OpenAI Realtime: append assistant-visible text (text or spoken transcript). */
function assistantDeltaFromEvent(j: { type?: string; delta?: string } | null): string | null {
  if (!j || typeof j.delta !== 'string' || j.delta === '') {
    return null
  }
  const t = j.type ?? ''
  if (
    t === 'response.text.delta' ||
    t === 'response.output_text.delta' ||
    t === 'response.audio_transcript.delta'
  ) {
    return j.delta
  }
  return null
}

type TranscriptSt = { rows: string[]; partial: string }

type TranscriptAct = { type: 'append'; t: string } | { type: 'flush_line' } | { type: 'clear' }

function transcriptReducer(s: TranscriptSt, a: TranscriptAct): TranscriptSt {
  switch (a.type) {
    case 'append': {
      const combined = s.partial + a.t
      if (!combined.includes('\n')) {
        return { ...s, partial: combined }
      }
      const parts = combined.split('\n')
      const done = parts.slice(0, -1)
      const last = parts[parts.length - 1]!
      return { rows: [...s.rows, ...done], partial: last }
    }
    case 'flush_line': {
      if (s.partial === '') {
        return s
      }
      return { rows: [...s.rows, s.partial], partial: '' }
    }
    case 'clear':
      return { rows: [], partial: '' }
    default:
      return s
  }
}

/** End-of-chunk or turn: push current partial to the table; API varies by event name. */
function shouldFlushTranscriptLine(type: string | undefined): boolean {
  if (!type) {
    return false
  }
  if (type === 'response.done' || type === 'response.completed') {
    return true
  }
  if (!type.endsWith('.done')) {
    return false
  }
  if (type.includes('input') || type.includes('log') || type.includes('rate_limits')) {
    return false
  }
  if (
    type === 'response.text.done' ||
    type === 'response.output_text.done' ||
    type === 'response.audio_transcript.done' ||
    type === 'response.content_part.done' ||
    type === 'response.output_item.done'
  ) {
    return true
  }
  if (type.startsWith('response.') && (type.includes('transcript') || type.includes('text'))) {
    return !type.includes('function_call')
  }
  return false
}

const PLAYBACK_CTX_KEY = 'hysp-llm-router-playback-sink'

function readStoredSinkId(): string {
  try {
    return sessionStorage.getItem(PLAYBACK_CTX_KEY) ?? ''
  } catch {
    return ''
  }
}

function persistSinkId(id: string) {
  try {
    if (id) {
      sessionStorage.setItem(PLAYBACK_CTX_KEY, id)
    } else {
      sessionStorage.removeItem(PLAYBACK_CTX_KEY)
    }
  } catch {
    /* ignore */
  }
}

async function applyAudioOutputSink(ctx: AudioContext, deviceId: string): Promise<void> {
  const c = ctx as AudioContext & {
    setSinkId?: (id: string) => Promise<void>
  }
  if (typeof c.setSinkId !== 'function') {
    return
  }
  await c.setSinkId(deviceId || '')
}

/** Browsers may start AudioContext as `suspended` until a user gesture; playback is silent until resumed. */
function ensureAudioContextRunning(ctx: AudioContext): Promise<void> {
  if (ctx.state === 'suspended') {
    return ctx.resume()
  }
  return Promise.resolve()
}

type Props = { selectedModel: string; routerBaseURL: string; apiEnv: DashboardApiEnv }

function describeWebSocketClose(ev: CloseEvent): string {
  const c = ev.code
  const r = ev.reason?.trim()
  const tail = r ? ` — ${r}` : ''
  if (c === 1000) {
    return 'Connection closed normally.'
  }
  if (c === 1006) {
    return (
      `WebSocket closed abnormally (1006)${tail}. Common causes: the router is down or the ` +
      `HTTP 401/upgrade failed before a clean WS (set the Inbound / router API key in ` +
      `Settings when the router requires a key, so ?api_key= is sent); wrong path; or ` +
      `local Vite: nothing on VITE_DEV_PROXY_API (default http://127.0.0.1:8080). ` +
      `Check the Event log (closed) line.`
    )
  }
  if (c === 1008) {
    return `WebSocket policy violation (1008)${tail}. Check api_key if the router sets api_key_env.`
  }
  return `WebSocket closed with code ${c}${tail || ' — (no reason)'}`
}

export default function RealtimeConsole({ selectedModel, routerBaseURL, apiEnv }: Props) {
  const [connected, setConnected] = useState(false)
  const [log, setLog] = useState<LogEntry[]>([])
  const [copiedEntryId, setCopiedEntryId] = useState<number | null>(null)
  const logIdRef = useRef(0)
  const [outgoing, setOutgoing] = useState(DEFAULT_OUT)
  const [err, setErr] = useState<string | null>(null)
  const [textTestBusy, setTextTestBusy] = useState(false)
  const [micOn, setMicOn] = useState(false)
  const [audioBusy, setAudioBusy] = useState(false)
  const [connecting, setConnecting] = useState(false)
  const [transcript, dispatchTranscript] = useReducer(transcriptReducer, {
    rows: [],
    partial: '',
  })
  const [audioOutputActive, setAudioOutputActive] = useState(false)
  const [streamPcmChunksRx, setStreamPcmChunksRx] = useState(0)
  const [micTestActive, setMicTestActive] = useState(false)
  const [micTestLevel, setMicTestLevel] = useState(0)
  const [outputDevices, setOutputDevices] = useState<MediaDeviceInfo[]>([])
  const [outputSinkId, setOutputSinkId] = useState(() => readStoredSinkId())
  const [listOutputsError, setListOutputsError] = useState<string | null>(null)
  /** false = hidden; missing key = visible (incl. new types). */
  const [eventTypeFilter, setEventTypeFilter] = useState<Record<string, boolean>>({})
  const [filterPanelOpen, setFilterPanelOpen] = useState(false)
  const outputSinkSelectSupported =
    typeof AudioContext !== 'undefined' &&
    typeof (AudioContext.prototype as { setSinkId?: unknown }).setSinkId === 'function'

  const outputSinkOptions = useMemo(
    () => [
      {
        value: '',
        label: outputSinkSelectSupported
          ? 'Default system output'
          : 'Default (setSinkId not in this browser)',
      },
      ...outputDevices.map((d) => ({
        value: d.deviceId,
        label: d.label && d.label.trim() !== '' ? d.label : `Output ${d.deviceId.slice(0, 8)}…`,
      })),
    ],
    [outputDevices, outputSinkSelectSupported],
  )

  const wsRef = useRef<WebSocket | null>(null)
  const nextPlayTimeRef = useRef(0)
  const playCtxRef = useRef<AudioContext | null>(null)
  const audioIdleTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const micNodesRef = useRef<{
    stream: MediaStream
    ctx: AudioContext
    proc: ScriptProcessorNode
  } | null>(null)
  const micTestRef = useRef<{
    stream: MediaStream
    ctx: AudioContext
    analyser: AnalyserNode
    raf: number
  } | null>(null)

  const pushLog = useCallback((line: string) => {
    logIdRef.current += 1
    const id = logIdRef.current
    setLog((prev) => [...prev.slice(-400), { id, raw: line }])
  }, [])

  const copyRawEvent = useCallback(async (id: number, raw: string) => {
    try {
      await navigator.clipboard.writeText(raw)
      setCopiedEntryId(id)
      window.setTimeout(() => {
        setCopiedEntryId((cur) => (cur === id ? null : cur))
      }, 1600)
    } catch {
      setErr('Could not copy to clipboard')
    }
  }, [])

  /**
   * Aligns the "Playing…" state with the scheduled Web Audio queue (not just network deltas),
   * so the status does not go Idle while the last buffers are still playing.
   */
  const schedulePlaybackUiUntilQueueEnd = useCallback((ctx: AudioContext) => {
    setAudioOutputActive(true)
    if (audioIdleTimerRef.current) {
      clearTimeout(audioIdleTimerRef.current)
    }
    const end = nextPlayTimeRef.current
    const delayMs = Math.max(0, Math.ceil((end - ctx.currentTime) * 1000)) + 400
    audioIdleTimerRef.current = setTimeout(() => {
      setAudioOutputActive(false)
      audioIdleTimerRef.current = null
    }, delayMs)
  }, [])

  /** Shared playback context for model PCM and the test tone (24 kHz, same output sink). */
  const ensurePlayCtx = useCallback((): AudioContext | null => {
    if (typeof AudioContext === 'undefined') {
      return null
    }
    if (!playCtxRef.current) {
      const ctx = new AudioContext()
      playCtxRef.current = ctx
      void applyAudioOutputSink(ctx, outputSinkId).catch((e) => {
        setErr(e instanceof Error ? e.message : String(e))
      })
      void ensureAudioContextRunning(ctx).catch((e) => {
        setErr(e instanceof Error ? e.message : String(e))
      })
    }
    return playCtxRef.current
  }, [outputSinkId])

  const playTestOutput = useCallback(() => {
    setErr(null)
    const ctx = ensurePlayCtx()
    if (!ctx) {
      setErr('Web Audio API (AudioContext) is not available in this environment.')
      return
    }
    const sampleRate = OUT_RATE
    const duration = 0.28
    const freq = 880
    const n = Math.floor(sampleRate * duration)
    const f32 = new Float32Array(n)
    for (let i = 0; i < n; i++) {
      f32[i] = Math.sin((2 * Math.PI * freq * i) / sampleRate) * 0.22
    }
    const fade = Math.max(1, Math.floor(0.02 * sampleRate))
    for (let i = 0; i < fade && i < n; i++) {
      const t = (i + 1) / fade
      f32[i] *= t
    }
    for (let i = 0; i < fade && i < n; i++) {
      const t = (fade - i) / fade
      f32[n - 1 - i] *= t
    }
    const run = () => {
      try {
        const ab = ctx.createBuffer(1, f32.length, sampleRate)
        ab.copyToChannel(f32, 0, 0)
        const src = ctx.createBufferSource()
        src.buffer = ab
        src.connect(ctx.destination)
        const startAt = Math.max(nextPlayTimeRef.current, ctx.currentTime) as number
        src.start(startAt)
        nextPlayTimeRef.current = startAt + ab.duration
        schedulePlaybackUiUntilQueueEnd(ctx)
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e))
      }
    }
    void ensureAudioContextRunning(ctx).then(run, (e) => {
      setErr(e instanceof Error ? e.message : String(e))
    })
  }, [ensurePlayCtx, schedulePlaybackUiUntilQueueEnd])

  const refreshOutputDevices = useCallback(async () => {
    setListOutputsError(null)
    if (!navigator.mediaDevices?.enumerateDevices) {
      setListOutputsError('enumerateDevices is not available.')
      return
    }
    try {
      const all = await navigator.mediaDevices.enumerateDevices()
      setOutputDevices(all.filter((d) => d.kind === 'audiooutput'))
    } catch (e) {
      setListOutputsError(e instanceof Error ? e.message : String(e))
    }
  }, [])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- enumerate devices on mount
    void refreshOutputDevices()
  }, [refreshOutputDevices])

  const logEventTypes = useMemo(() => {
    const s = new Set<string>()
    for (const e of log) {
      s.add(getLogEventTypeKey(e.raw))
    }
    return [...s].sort((a, b) => a.localeCompare(b))
  }, [log])

  const filteredLog = useMemo(
    () =>
      log.filter((e) => {
        const k = getLogEventTypeKey(e.raw)
        return eventTypeFilter[k] !== false
      }),
    [log, eventTypeFilter],
  )

  const toggleEventType = useCallback((k: string) => {
    setEventTypeFilter((prev) => {
      const visible = prev[k] !== false
      return { ...prev, [k]: !visible }
    })
  }, [])

  const showAllEventTypes = useCallback(() => {
    setEventTypeFilter({})
  }, [])

  const hideAllEventTypes = useCallback(() => {
    setEventTypeFilter(Object.fromEntries(logEventTypes.map((t) => [t, false])))
  }, [logEventTypes])

  useEffect(() => {
    const ctx = playCtxRef.current
    if (!ctx || !outputSinkSelectSupported) {
      return
    }
    void applyAudioOutputSink(ctx, outputSinkId).catch((e) => {
      setErr(e instanceof Error ? e.message : String(e))
    })
  }, [outputSinkId, outputSinkSelectSupported])

  const handleIncomingMessage = useCallback(
    (raw: string) => {
      pushLog(raw)
      let j: Record<string, unknown>
      try {
        j = JSON.parse(raw) as Record<string, unknown>
      } catch {
        return
      }
      const jLo = j as { type?: string; delta?: string }
      const textDelta = assistantDeltaFromEvent(jLo)
      if (textDelta !== null) {
        dispatchTranscript({ type: 'append', t: textDelta })
      }
      if (shouldFlushTranscriptLine(jLo.type)) {
        dispatchTranscript({ type: 'flush_line' })
      }
      const b64 = getOutputAudioDeltaB64(j)
      if (b64) {
        const ctx = ensurePlayCtx()
        if (!ctx) {
          return
        }
        const playPcm = () => {
          try {
            const raws = atob(b64)
            const b = raws.length
            const n = Math.floor(b / 2)
            const f32 = new Float32Array(n)
            for (let i = 0; i < n; i++) {
              const lo = raws.charCodeAt(i * 2) & 0xff
              const hi = (raws.charCodeAt(i * 2 + 1) as number) & 0xff
              let v = lo | (hi << 8)
              if (v & 0x8000) {
                v = v - 0x10000
              }
              f32[i] = v / 0x8000
            }
            const ab = ctx.createBuffer(1, f32.length, OUT_RATE)
            ab.copyToChannel(f32, 0, 0)
            const src = ctx.createBufferSource()
            src.buffer = ab
            src.connect(ctx.destination)
            const startAt = Math.max(nextPlayTimeRef.current, ctx.currentTime) as number
            src.start(startAt)
            nextPlayTimeRef.current = startAt + ab.duration
            schedulePlaybackUiUntilQueueEnd(ctx)
            setStreamPcmChunksRx((c) => c + 1)
          } catch {
            /* ignore bad chunk */
          }
        }
        void ensureAudioContextRunning(ctx).then(playPcm)
      }
    },
    [ensurePlayCtx, pushLog, schedulePlaybackUiUntilQueueEnd],
  )

  const stopMicTest = useCallback(() => {
    const t = micTestRef.current
    if (!t) {
      return
    }
    micTestRef.current = null
    cancelAnimationFrame(t.raf)
    try {
      t.stream.getTracks().forEach((x) => x.stop())
    } catch {
      /* ignore */
    }
    void t.ctx.close().catch(() => undefined)
    setMicTestActive(false)
    setMicTestLevel(0)
  }, [])

  const disconnect = useCallback(() => {
    stopMicTest()
    if (micNodesRef.current) {
      const { stream, ctx, proc } = micNodesRef.current
      proc.disconnect()
      try {
        stream.getTracks().forEach((t) => t.stop())
      } catch {
        /* ignore */
      }
      void ctx.close().catch(() => undefined)
      micNodesRef.current = null
    }
    setMicOn(false)
    if (playCtxRef.current) {
      void playCtxRef.current.close().catch(() => undefined)
      playCtxRef.current = null
    }
    nextPlayTimeRef.current = 0
    if (audioIdleTimerRef.current) {
      clearTimeout(audioIdleTimerRef.current)
      audioIdleTimerRef.current = null
    }
    setAudioOutputActive(false)
    setStreamPcmChunksRx(0)
    dispatchTranscript({ type: 'clear' })
    const w = wsRef.current
    wsRef.current = null
    if (w) {
      w.onmessage = null
      w.onerror = null
      w.onclose = null
      w.close(1000, 'client')
    }
    setConnected(false)
  }, [stopMicTest])

  const startMicTest = useCallback(async () => {
    if (micTestRef.current) {
      return
    }
    setErr(null)
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: { echoCancellation: true, noiseSuppression: true },
        video: false,
      })
      const ctx = new AudioContext()
      const source = ctx.createMediaStreamSource(stream)
      const analyser = ctx.createAnalyser()
      analyser.fftSize = 1024
      analyser.smoothingTimeConstant = 0.35
      source.connect(analyser)
      const timeData = new Uint8Array(analyser.fftSize)
      void ctx.resume()
      setMicTestActive(true)
      const tick = () => {
        const cur = micTestRef.current
        if (!cur) {
          return
        }
        analyser.getByteTimeDomainData(timeData)
        let sum = 0
        for (let i = 0; i < timeData.length; i++) {
          const x = (timeData[i]! - 128) / 128
          sum += x * x
        }
        const rms = Math.sqrt(sum / timeData.length)
        setMicTestLevel(Math.min(1, rms * 3.2))
        cur.raf = requestAnimationFrame(tick)
      }
      const nodes = {
        stream,
        ctx,
        analyser,
        raf: 0,
      }
      micTestRef.current = nodes
      nodes.raf = requestAnimationFrame(tick)
      void refreshOutputDevices()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }, [refreshOutputDevices])

  const connect = useCallback(() => {
    disconnect()
    setErr(null)
    setConnecting(true)
    const k = getStoredRouterApiKey(apiEnv).trim()
    const url = getRouterRealtimeWebSocketUrl(routerBaseURL, selectedModel, {
      apiKey: k || undefined,
    })
    const base = routerBaseURL
    if (typeof window !== 'undefined') {
      const healthUrl =
        base === '' ? `${window.location.origin}/health` : `${base.replace(/\/$/, '')}/health`
      void fetch(healthUrl, { method: 'GET' }).then(
        (r) => {
          if (!r.ok) {
            pushLog(
              `(hint) ${healthUrl} → HTTP ${r.status}. ` +
                `If Realtime fails, start the router, set the inbound API key in Settings if required, ` +
                `or for local Vite check VITE_DEV_PROXY_API (default http://127.0.0.1:8080).`,
            )
          }
        },
        () => {
          pushLog(`(hint) could not reach ${healthUrl} — is the API up on the Vite proxy target?`)
        },
      )
    }

    const vertexLive = isRouterVertexLiveModel(selectedModel)
    let w: WebSocket
    try {
      w = vertexLive ? new WebSocket(url) : new WebSocket(url, [RT_SUBPROTOCOL])
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setConnecting(false)
      return
    }
    wsRef.current = w
    w.onopen = () => {
      setConnecting(false)
      setConnected(true)
      if (vertexLive) {
        if (w.protocol !== '') {
          setErr(
            `Connected but subprotocol is "${w.protocol}" (expected none for Vertex Live). The peer may not be the router.`,
          )
        } else {
          setErr(null)
        }
      } else if (w.protocol !== '' && w.protocol !== RT_SUBPROTOCOL) {
        setErr(
          `Connected but subprotocol is "${w.protocol}" (expected "${RT_SUBPROTOCOL}"). The peer may not be the Realtime proxy.`,
        )
      } else {
        setErr(null)
      }
      pushLog(`(connected) ${url.replace(/api_key=[^&]+/g, 'api_key=…')}`)
    }
    w.onmessage = (ev) => {
      if (typeof ev.data === 'string') {
        handleIncomingMessage(ev.data)
      } else {
        pushLog('(non-text frame from server)')
      }
    }
    w.onerror = () => {
      /* Browsers do not pass details; onclose will carry the code. */
    }
    w.onclose = (ce) => {
      setConnecting(false)
      setConnected(false)
      pushLog(`(closed) code=${ce.code} reason=${ce.reason || '—'} wasClean=${ce.wasClean}`)
      if (ce.code !== 1000) {
        setErr(describeWebSocketClose(ce))
      } else {
        setErr(null)
      }
    }
  }, [disconnect, handleIncomingMessage, pushLog, routerBaseURL, selectedModel, apiEnv])

  useEffect(
    () => () => {
      disconnect()
    },
    [disconnect],
  )

  const sendEvent = (obj: object) => {
    const w = wsRef.current
    if (!w || w.readyState !== WebSocket.OPEN) {
      setErr('Not connected')
      return
    }
    w.send(JSON.stringify(obj))
  }

  const sendRaw = () => {
    setErr(null)
    let o: object
    try {
      o = JSON.parse(outgoing) as object
    } catch (e) {
      setErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      return
    }
    sendEvent(o)
  }

  const runTextTest = () => {
    setTextTestBusy(true)
    setErr(null)
    try {
      const w = wsRef.current
      if (!w || w.readyState !== WebSocket.OPEN) {
        setErr('Not connected')
        return
      }
      sendEvent({
        type: 'session.update',
        session: { modalities: ['text'] },
      })
      sendEvent({
        type: 'conversation.item.create',
        item: {
          type: 'message',
          role: 'user',
          content: [{ type: 'input_text', text: 'Say hi in one short sentence.' }],
        },
      })
      sendEvent({ type: 'response.create' })
    } finally {
      setTextTestBusy(false)
    }
  }

  const loadAudioSession = useCallback(() => {
    setAudioBusy(true)
    setErr(null)
    try {
      const w = wsRef.current
      if (!w || w.readyState !== WebSocket.OPEN) {
        setErr('Not connected')
        return
      }
      const pctx = ensurePlayCtx()
      if (!pctx) {
        setErr('Web Audio API (AudioContext) is not available.')
        return
      }
      nextPlayTimeRef.current = 0
      sendEvent({
        type: 'session.update',
        session: {
          modalities: ['audio'],
          input_audio_format: 'pcm16',
          output_audio_format: 'pcm16',
          turn_detection: {
            type: 'server_vad',
            create_response: true,
            interrupt_response: true,
          },
        },
      })
    } finally {
      setAudioBusy(false)
    }
  }, [ensurePlayCtx])

  const startMic = async () => {
    if (micOn) {
      return
    }
    setErr(null)
    const w = wsRef.current
    if (!w || w.readyState !== WebSocket.OPEN) {
      setErr('Not connected')
      return
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1, echoCancellation: true },
        video: false,
      })
      const ctx = new AudioContext()
      const source = ctx.createMediaStreamSource(stream)
      const g = ctx.createGain()
      g.gain.value = 0
      const proc = ctx.createScriptProcessor(2048, 1, 1)
      proc.onaudioprocess = (e) => {
        const s = wsRef.current
        if (!s || s.readyState !== WebSocket.OPEN) {
          return
        }
        const inBuf = e.inputBuffer.getChannelData(0)
        if (inBuf.length === 0) {
          return
        }
        const pcm = floatToPcm16Resample(inBuf, ctx.sampleRate)
        const b64 = int16ToBase64Pcm16(pcm)
        s.send(
          JSON.stringify({
            type: 'input_audio_buffer.append',
            audio: b64,
          }),
        )
      }
      source.connect(proc)
      proc.connect(g)
      g.connect(ctx.destination)
      micNodesRef.current = { stream, ctx, proc }
      setMicOn(true)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const stopMic = () => {
    if (!micNodesRef.current) {
      return
    }
    const { stream, ctx, proc } = micNodesRef.current
    proc.disconnect()
    try {
      stream.getTracks().forEach((t) => t.stop())
    } catch {
      /* ignore */
    }
    void ctx.close().catch(() => undefined)
    micNodesRef.current = null
    setMicOn(false)
  }

  return (
    <div className="rounded-xl border border-violet-500/20 bg-slate-900/50 p-4">
      <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
        <Radio className="h-4 w-4 text-violet-400/90" />
        Realtime (WebSocket)
      </h2>
      <p className="mt-1 text-xs text-slate-500">
        Connect to{' '}
        <code className="text-violet-500/80">GET /v1/realtime?model=…&amp;api_key=…</code>
        {isRouterVertexLiveModel(selectedModel) ? (
          <> with no WebSocket subprotocol (Vertex Live / Bidi JSON). When </>
        ) : (
          <>
            {' '}
            with subprotocol <code className="text-violet-500/80">realtime</code>. When{' '}
          </>
        )}
        <code className="text-cyan-500/70">api_key_env</code> is set, the key is added to the query
        (browsers cannot send <code>Authorization</code> on WebSocket). For{' '}
        <code className="text-slate-500">gpt-realtime*</code> models, events follow the OpenAI
        Realtime API. For <code className="text-slate-500">gemini-live-*</code>, the wire format is
        Vertex Live, not OpenAI. On <strong>the same origin</strong> as this UI (local Vite dev
        server), <code className="text-slate-500">/v1</code> is proxied to the Go router; the dev
        server uses <code className="text-slate-500">rewriteWsOrigin</code> on the WebSocket
        upgrade. With the UI served separately, point the realtime URL at the router’s HTTP host and
        port directly.
      </p>
      <p className="mt-1 font-mono text-[10px] break-all text-slate-500">
        {getRouterRealtimeWebSocketUrl(routerBaseURL, selectedModel, {
          apiKey: getStoredRouterApiKey(apiEnv).trim() || undefined,
        }).replace(/api_key=[^&]*/g, 'api_key=…')}
      </p>
      {err ? <p className="mt-2 text-sm text-amber-300/90">{err}</p> : null}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <button
          type="button"
          onClick={connect}
          disabled={connecting}
          className="inline-flex items-center gap-2 rounded-md border border-violet-500/40 bg-violet-950/30 px-3 py-1.5 text-sm text-violet-100 hover:bg-violet-900/40 disabled:opacity-50"
        >
          {connecting ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Radio className="h-3.5 w-3.5" />
          )}
          Connect
        </button>
        <button
          type="button"
          onClick={disconnect}
          className="inline-flex items-center gap-2 rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800/80"
        >
          <Unplug className="h-3.5 w-3.5" />
          Disconnect
        </button>
        <span
          className={
            'text-xs ' +
            (connected
              ? 'text-emerald-400/90'
              : connecting
                ? 'text-amber-300/80'
                : 'text-slate-500')
          }
        >
          {connecting ? 'connecting…' : connected ? 'open' : 'closed'}
        </span>
      </div>

      <div className="mt-4">
        <h3 className="text-xs font-medium text-slate-500">Send one JSON object</h3>
        <textarea
          value={outgoing}
          onChange={(e) => setOutgoing(e.target.value)}
          rows={8}
          spellCheck={false}
          className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 focus:border-violet-500/50 focus:outline-none"
        />
        <div className="mt-2 flex flex-wrap gap-2">
          <button
            type="button"
            onClick={sendRaw}
            className="rounded-md border border-violet-500/40 bg-violet-950/30 px-3 py-1.5 text-sm text-violet-100 hover:bg-violet-900/40"
          >
            Send JSON
          </button>
          <button
            type="button"
            onClick={runTextTest}
            disabled={!connected || textTestBusy}
            className="inline-flex items-center gap-1.5 rounded-md border border-cyan-500/35 px-3 py-1.5 text-sm text-cyan-100 hover:bg-cyan-950/30 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {textTestBusy ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Wand2 className="h-3.5 w-3.5" />
            )}
            Text smoke test
          </button>
        </div>
      </div>

      <div className="mt-4 border-t border-slate-700/50 pt-4">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-xs font-medium text-slate-500">Assistant transcript</h3>
          <button
            type="button"
            onClick={() => dispatchTranscript({ type: 'clear' })}
            className="shrink-0 text-xs text-slate-500 hover:text-slate-300"
          >
            Clear
          </button>
        </div>
        <p className="mt-0.5 text-[11px] text-slate-600">
          Each line is one assistant line (or one completed phrase when the API sends
          <code className="mx-0.5 text-slate-500">.done</code> events).
        </p>
        <div
          className="mt-2 min-h-[8rem] max-h-[min(32vh,20rem)] overflow-auto rounded-lg border border-cyan-950/50 bg-slate-950/80"
          aria-live="polite"
        >
          {transcript.rows.length === 0 && transcript.partial === '' ? (
            <div className="p-3 text-sm text-slate-500">—</div>
          ) : (
            <table className="w-full min-w-0 table-fixed border-collapse text-left text-sm">
              <caption className="sr-only">Assistant text and transcript, one line per row</caption>
              <thead>
                <tr className="border-b border-slate-700/80">
                  <th
                    className="w-10 max-w-10 py-1.5 pl-2 pr-1 text-center font-mono text-[10px] font-normal text-slate-500"
                    scope="col"
                  >
                    #
                  </th>
                  <th
                    className="py-1.5 pl-0 pr-2 text-[11px] font-medium text-slate-500"
                    scope="col"
                  >
                    Assistant
                  </th>
                </tr>
              </thead>
              <tbody>
                {transcript.rows.map((line, i) => (
                  <tr key={i} className="border-b border-slate-800/60 align-top last:border-0">
                    <td className="py-1.5 pl-2 pr-1 font-mono text-[10px] leading-snug text-slate-500">
                      {i + 1}
                    </td>
                    <td className="break-words py-1.5 pl-0 pr-2 text-sm leading-relaxed text-slate-100">
                      {line}
                    </td>
                  </tr>
                ))}
                {transcript.partial !== '' ? (
                  <tr className="align-top text-cyan-100/90">
                    <td className="py-1.5 pl-2 pr-1 font-mono text-[10px] text-cyan-600/90">…</td>
                    <td className="break-words py-1.5 pl-0 pr-2 text-sm leading-relaxed">
                      {transcript.partial}
                      <span className="ml-0.5 inline-block h-3 w-0.5 translate-y-0.5 bg-cyan-400/80 animate-pulse" />
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          )}
        </div>
      </div>

      <div className="mt-4 grid min-h-0 grid-cols-1 gap-4 border-t border-slate-700/50 pt-4 lg:grid-cols-2">
        <div className="flex min-h-0 min-w-0 flex-col rounded-lg border border-slate-700/40 bg-slate-950/30 p-3">
          <h3 className="flex items-center gap-1.5 text-xs font-medium text-slate-400">
            <Mic className="h-3.5 w-3.5 text-emerald-400/80" />
            Audio input
          </h3>
          <p className="mt-1 text-[11px] text-slate-500">
            PCM16 24 kHz, server VAD. Load an audio session, then start the mic. When VAD detects
            end of speech, the model responds (requires <code>modalities: [&quot;audio&quot;]</code>{' '}
            on the session).
          </p>
          <div className="mt-2 flex flex-wrap gap-2">
            <button
              type="button"
              onClick={loadAudioSession}
              disabled={!connected || audioBusy}
              className="rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-200 hover:bg-slate-800/80 disabled:opacity-50"
            >
              {audioBusy ? '…' : 'Load audio session'}
            </button>
            <button
              type="button"
              onClick={() => void startMic()}
              disabled={!connected || micOn}
              className="rounded-md border border-emerald-500/30 px-3 py-1.5 text-sm text-emerald-100 hover:bg-emerald-950/30 disabled:opacity-50"
            >
              Start mic
            </button>
            <button
              type="button"
              onClick={stopMic}
              disabled={!micOn}
              className="rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800/80 disabled:opacity-50"
            >
              Stop mic
            </button>
            <button
              type="button"
              onClick={() => void startMicTest()}
              disabled={micTestActive}
              title="Uses the mic only for a level check (not sent to the model)"
              className="rounded-md border border-cyan-500/30 px-3 py-1.5 text-sm text-cyan-100/95 hover:bg-cyan-950/35 disabled:opacity-50"
            >
              Test mic
            </button>
            <button
              type="button"
              onClick={stopMicTest}
              disabled={!micTestActive}
              className="rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800/80 disabled:opacity-50"
            >
              Stop mic test
            </button>
          </div>
          {micTestActive ? (
            <div className="mt-2">
              <div className="flex items-center justify-between text-[10px] text-slate-500">
                <span>Input level (speak to verify)</span>
                <span>{Math.round(micTestLevel * 100)}%</span>
              </div>
              <div className="mt-0.5 h-2 w-full overflow-hidden rounded bg-slate-800">
                <div
                  className="h-full rounded bg-gradient-to-r from-emerald-600 to-emerald-400 transition-[width] duration-75"
                  style={{ width: `${Math.max(2, Math.round(micTestLevel * 100))}%` }}
                />
              </div>
            </div>
          ) : null}
        </div>
        <div className="flex min-h-0 min-w-0 flex-col rounded-lg border border-slate-700/40 bg-slate-950/30 p-3">
          <h3 className="flex items-center gap-1.5 text-xs font-medium text-slate-400">
            <Headphones className="h-3.5 w-3.5 text-violet-400/80" />
            Model audio output
          </h3>
          <p className="mt-1 text-[11px] text-slate-500">
            Choose where to play 24 kHz model PCM. Use this after you load an audio session so
            responses are heard on the right device.
          </p>
          <div className="mt-2 flex flex-col gap-1.5 sm:flex-row sm:items-end sm:gap-2">
            <div className="min-w-0 flex-1">
              <label className="text-[11px] font-medium text-slate-500" htmlFor="playback-sink">
                Playback (speakers)
              </label>
              <DashboardSelect
                id="playback-sink"
                value={outputSinkId}
                disabled={!outputSinkSelectSupported}
                onChange={(v) => {
                  setOutputSinkId(v)
                  persistSinkId(v)
                }}
                options={outputSinkOptions}
                className="mt-0.5 px-2 py-1.5 text-xs focus:border-violet-500/50 disabled:cursor-not-allowed disabled:opacity-50"
                listMaxHeightClass="max-h-48"
              />
            </div>
            <button
              type="button"
              onClick={() => void refreshOutputDevices()}
              className="shrink-0 rounded-md border border-slate-600 px-2.5 py-1.5 text-xs text-slate-300 hover:bg-slate-800/80"
            >
              Refresh devices
            </button>
            <button
              type="button"
              onClick={() => void playTestOutput()}
              disabled={typeof AudioContext === 'undefined'}
              title="Plays a short 880 Hz tone as 24 kHz mono PCM (same path as the model)"
              className="shrink-0 rounded-md border border-violet-500/35 px-2.5 py-1.5 text-xs text-violet-200/95 hover:bg-violet-950/50 disabled:cursor-not-allowed disabled:opacity-50"
            >
              Test playback
            </button>
          </div>
          {!outputSinkSelectSupported ? (
            <p className="mt-1 text-[11px] text-amber-200/80">
              Output device selection needs{' '}
              <code className="text-slate-500">AudioContext.setSinkId</code> (e.g. Chromium). Audio
              still uses the default output.
            </p>
          ) : null}
          {listOutputsError ? (
            <p className="mt-1 text-[11px] text-amber-200/80">{listOutputsError}</p>
          ) : null}
          <p className="mt-0.5 text-[10px] text-slate-600">
            If output labels are blank, use{' '}
            <span className="font-medium text-slate-500">Test mic</span> or Start mic, then{' '}
            <span className="font-medium text-slate-500">Refresh</span> here, or check site
            permissions.
          </p>
          <p className="mt-0.5 font-mono text-[10px] text-slate-500">
            response.output_audio.delta chunks played: {streamPcmChunksRx}
            <span className="ml-1.5 text-slate-600">
              (increments when streamed model audio is decoded)
            </span>
          </p>
          <div
            className={
              'mt-2 flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-[11px] ' +
              (audioOutputActive
                ? 'border-emerald-500/40 bg-emerald-950/30 text-emerald-200/90'
                : 'border-slate-700/60 bg-slate-950/50 text-slate-500')
            }
          >
            {audioOutputActive ? (
              <Volume2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" aria-hidden />
            ) : (
              <Headphones className="h-3.5 w-3.5 shrink-0 text-slate-500" aria-hidden />
            )}
            <span>
              {audioOutputActive
                ? 'Playing 24 kHz PCM on the selected output…'
                : 'Idle — use Test playback for speakers. Load an audio session and speak for model streaming (counter above should rise).'}
            </span>
          </div>
        </div>
      </div>

      <div className="mt-4 w-full min-w-0 border-t border-slate-700/50 pt-4">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h3 className="text-xs font-medium text-slate-500">Event log</h3>
            <p className="text-[11px] text-slate-600">
              Showing {filteredLog.length} of {log.length} event{log.length === 1 ? '' : 's'}. One
              card per frame; Copy keeps the exact WebSocket payload.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setFilterPanelOpen((o) => !o)}
              className={
                'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs ' +
                (filterPanelOpen
                  ? 'border-violet-500/50 bg-violet-950/40 text-violet-200'
                  : 'border-slate-600 text-slate-300 hover:border-slate-500 hover:text-slate-100')
              }
              aria-expanded={filterPanelOpen}
            >
              <Filter className="h-3.5 w-3.5" />
              Filter by event type
            </button>
            <button
              type="button"
              onClick={() => {
                setLog([])
                setEventTypeFilter({})
              }}
              className="shrink-0 text-xs text-slate-500 hover:text-slate-300"
            >
              Clear
            </button>
          </div>
        </div>
        {filterPanelOpen ? (
          <div className="mt-3 rounded-lg border border-slate-700/60 bg-slate-950/60 p-3">
            <p className="text-[10px] font-medium uppercase tracking-wide text-slate-500">
              Visible event types
            </p>
            {logEventTypes.length === 0 ? (
              <p className="mt-1 text-xs text-slate-500">
                Connect and receive events to list types here.
              </p>
            ) : (
              <>
                <div className="mt-2 flex flex-wrap gap-2">
                  {logEventTypes.map((t) => (
                    <label
                      key={t}
                      className="inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded border border-slate-700/50 bg-slate-900/50 px-2 py-1 text-left hover:border-slate-600"
                    >
                      <input
                        type="checkbox"
                        className="rounded border-slate-600"
                        checked={eventTypeFilter[t] !== false}
                        onChange={() => toggleEventType(t)}
                      />
                      <span className="min-w-0 break-all font-mono text-[10px] text-slate-200">
                        {t}
                      </span>
                    </label>
                  ))}
                </div>
                <div className="mt-2 flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={showAllEventTypes}
                    className="rounded border border-slate-600/80 px-2 py-0.5 text-[10px] text-slate-400 hover:text-slate-200"
                  >
                    Check all
                  </button>
                  <button
                    type="button"
                    onClick={hideAllEventTypes}
                    className="rounded border border-slate-600/80 px-2 py-0.5 text-[10px] text-slate-400 hover:text-slate-200"
                  >
                    Uncheck all
                  </button>
                </div>
              </>
            )}
          </div>
        ) : null}
        <div className="mt-2 min-h-[16rem] max-h-[min(60vh,36rem)] w-full space-y-2 overflow-auto rounded-lg border border-slate-700/50 bg-slate-950/90 p-2">
          {filteredLog.length === 0 ? (
            <p className="p-2 text-sm text-slate-500">
              {log.length === 0 ? '—' : 'No events match the current type filter.'}
            </p>
          ) : (
            filteredLog.map((entry) => {
              const s = summarizeEventFrame(entry.raw)
              const copied = copiedEntryId === entry.id
              return (
                <article
                  key={entry.id}
                  className="rounded-md border border-slate-800/80 bg-slate-900/80 p-2.5 shadow-sm"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex flex-wrap items-center gap-1.5">
                      <span className="inline-block max-w-full truncate rounded border border-violet-500/30 bg-violet-950/40 px-1.5 py-0.5 font-mono text-[10px] text-violet-200/90">
                        {s.headline}
                      </span>
                      {s.itemType ? (
                        <span className="inline-block max-w-full truncate rounded border border-cyan-500/25 bg-cyan-950/30 px-1.5 py-0.5 font-mono text-[10px] text-cyan-200/80">
                          item: {s.itemType}
                        </span>
                      ) : null}
                    </div>
                    <button
                      type="button"
                      onClick={() => void copyRawEvent(entry.id, entry.raw)}
                      className="inline-flex shrink-0 items-center gap-1 rounded border border-slate-600/80 bg-slate-950/50 px-2 py-0.5 text-[10px] text-slate-300 hover:border-slate-500 hover:text-slate-100"
                      title="Copy this frame as sent on the WebSocket (raw JSON or text)"
                    >
                      {copied ? (
                        <Check className="h-3 w-3 text-emerald-400" />
                      ) : (
                        <Copy className="h-3 w-3" />
                      )}
                      {copied ? 'Copied' : 'Copy raw'}
                    </button>
                  </div>
                  {s.plainText !== undefined ? (
                    <p className="mt-2 whitespace-pre-wrap break-words font-mono text-[11px] leading-relaxed text-slate-200">
                      {s.plainText}
                    </p>
                  ) : null}
                  {s.transcript ? (
                    <div className="mt-2 rounded border border-slate-700/50 bg-slate-950/60 px-2 py-1.5">
                      <div className="text-[9px] font-medium uppercase tracking-wide text-slate-500">
                        Transcript
                      </div>
                      <p className="mt-0.5 whitespace-pre-wrap break-words text-sm leading-relaxed text-slate-100">
                        {s.transcript}
                      </p>
                    </div>
                  ) : null}
                  {s.rows.length > 0 ? (
                    <dl className="mt-2 space-y-1 border-t border-slate-800/80 pt-2 text-[11px]">
                      {s.rows.map((row) => (
                        <div
                          key={row.k}
                          className="grid grid-cols-[minmax(0,7rem)_1fr] gap-x-2 gap-y-0.5"
                        >
                          <dt className="font-mono text-slate-500">{row.k}</dt>
                          <dd
                            className={
                              row.mono
                                ? 'break-all font-mono text-slate-300'
                                : 'break-words text-slate-200'
                            }
                          >
                            {row.v}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  ) : null}
                </article>
              )
            })
          )}
        </div>
      </div>
    </div>
  )
}
