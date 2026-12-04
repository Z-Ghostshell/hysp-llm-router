import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertCircle,
  Braces,
  Loader2,
  MessageSquareText,
  Play,
  Reply,
  Terminal,
} from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  type DashboardApiEnv,
  type InboundClientAPI,
  fetchEmbeddingModels,
  fetchRouterModels,
  isRouterRealtimeModel,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import DashboardSelect, { type DashboardSelectOption } from '../components/DashboardSelect'
import ChatMediaInputTabs from '../components/ChatMediaInputTabs'
import { useChatMediaSlot } from '../hooks/useChatMediaSlot'
import {
  type ChatMediaKind,
  type ChatModelRow,
  DEFAULT_ANTHROPIC_MODEL,
  DEFAULT_GEMINI_MODEL,
  anthropicChatPickerRows,
  anthropicMessagesAuthHeaders,
  defaultAnthropicMessagesBody,
  defaultGeminiGenerateContentBody,
  defaultOpenAIChatBody,
  defaultPromptForMediaKind,
  geminiChatPickerRows,
  geminiNativeAuthHeaders,
  inputModalityBadges,
  mergeInlineDataIntoGeminiBody,
  mergeMediaIntoAnthropicBody,
  mergeMediaIntoOpenAIChatBody,
  modelIsGPTAudio,
  modelSupportsInputModality,
  openAIChatAuthHeaders,
  openaiChatPickerRows,
  parseAnthropicMessagesSseDeltas,
  parseGeminiStreamGenerateSseDeltas,
  parseOpenAIChatSseDeltas,
  pickModelForIds,
  readChatMediaFile,
  rowHasCapability,
  rowHasInboundApi,
  setModelInAnthropicBody,
  setModelInOpenAIChatBody,
  validateChatMediaFile,
} from '../utils/chatSurfaces'

const DEFAULT_DASHBOARD_MODEL = 'gpt-5.4-mini'
const DEFAULT_EMBED_MODEL = 'text-embedding-3-small'
const EMBED_FALLBACK_IDS = ['text-embedding-3-small', 'text-embedding-3-large'] as const

type ChatHttpSubTab = 'openai' | 'anthropic' | 'gemini'

/** Union chat + image catalog rows for GET /v1/models (dedupe ids, merge capabilities + inbound_client_apis). */
function mergeModelRowsUnique(chatRows: ChatModelRow[], imageRows: ChatModelRow[]): ChatModelRow[] {
  const m = new Map<string, ChatModelRow>()
  const upsert = (next: ChatModelRow): void => {
    const prev = m.get(next.id)
    if (!prev) {
      m.set(next.id, next)
      return
    }
    const caps = [...new Set([...(prev.capabilities ?? []), ...(next.capabilities ?? [])])].sort()
    const inputModalities = [
      ...new Set([...(prev.input_modalities ?? []), ...(next.input_modalities ?? [])]),
    ].sort()
    const apiById = new Map<string, InboundClientAPI>()
    for (const api of [...(prev.inbound_client_apis ?? []), ...(next.inbound_client_apis ?? [])]) {
      apiById.set(api.id, api)
    }
    m.set(next.id, {
      ...prev,
      capabilities: caps,
      input_modalities: inputModalities,
      inbound_client_apis: [...apiById.values()],
      accounts: (prev.accounts?.length ?? 0) > 0 ? prev.accounts : next.accounts,
    })
  }
  for (const r of chatRows) {
    upsert(r)
  }
  for (const r of imageRows) {
    upsert(r)
  }
  return [...m.values()]
}

/**
 * Models for POST /v1/responses: must advertise Responses; exclude video-first SKUs.
 * Falls back to “chat minus video” when an older router omits inbound_client_apis.
 */
function responsesPickerRows(rows: ChatModelRow[]): ChatModelRow[] {
  const byApi = rows.filter(
    (m) => rowHasInboundApi(m, 'openai_responses') && !rowHasCapability(m, 'video'),
  )
  if (byApi.length > 0) {
    return byApi
  }
  return rows.filter((m) => rowHasCapability(m, 'chat') && !rowHasCapability(m, 'video'))
}

/** Heuristic for Responses image-generation SKUs (template + output parsing). */
function modelLikelyResponsesImageModel(model: string): boolean {
  const m = model.toLowerCase()
  return m.includes('gpt-image') || m.includes('dall-e') || m.includes('dalle')
}

function defaultRespondBody(model: string, stream: boolean): string {
  if (modelIsGPTAudio(model)) {
    return JSON.stringify(
      {
        model,
        modalities: ['text', 'audio'],
        audio: { voice: 'alloy', format: 'pcm16' },
        instructions: 'Keep replies concise.',
        input: 'Say hi in speech and optionally one short text sentence.',
        stream,
      },
      null,
      2,
    )
  }
  if (modelLikelyResponsesImageModel(model)) {
    return JSON.stringify(
      {
        model,
        input: 'Generate an image of a cute otter on a skateboard.',
        tools: [{ type: 'image_generation' }],
        stream: false,
      },
      null,
      2,
    )
  }
  return JSON.stringify(
    {
      model,
      input: 'Say hi in one short sentence.',
      stream,
    },
    null,
    2,
  )
}

function setModelInRespondBody(jsonText: string, model: string, stream: boolean | null): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    if (stream !== null) {
      o.stream = stream
    }
    if (modelIsGPTAudio(model)) {
      if (!('modalities' in o) || o.modalities === undefined) {
        o.modalities = ['text', 'audio']
      }
      if (!('audio' in o) || o.audio === undefined) {
        o.audio = { voice: 'alloy', format: 'pcm16' }
      }
      delete o.tools
    } else if (modelLikelyResponsesImageModel(model)) {
      delete o.modalities
      delete o.audio
      if (!Array.isArray(o.tools) || (o.tools as unknown[]).length === 0) {
        o.tools = [{ type: 'image_generation' }]
      }
      if (
        !(typeof o.input === 'string' && o.input.trim()) &&
        !(Array.isArray(o.input) && (o.input as unknown[]).length > 0)
      ) {
        o.input = 'Generate an image of a cute otter on a skateboard.'
      }
      if (stream === null || stream === false) {
        o.stream = false
      }
    } else {
      delete o.modalities
      delete o.audio
      delete o.tools
    }
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultRespondBody(model, stream ?? false)
  }
}

function pickLlmForIds(ids: string[], cur: string): string {
  return pickModelForIds(ids, cur, DEFAULT_DASHBOARD_MODEL)
}

function pickAnthropicForIds(ids: string[], cur: string): string {
  return pickModelForIds(ids, cur, DEFAULT_ANTHROPIC_MODEL)
}

function pickGeminiForIds(ids: string[], cur: string): string {
  return pickModelForIds(ids, cur, DEFAULT_GEMINI_MODEL)
}

function pickRespondForIds(ids: string[], cur: string): string {
  if (ids.length) {
    return ids.includes(cur) ? cur : ids[0]!
  }
  return pickLlmForIds([], cur)
}

function defaultEmbeddingJsonBody(model: string): string {
  return JSON.stringify(
    {
      model,
      input: 'Sample text to embed.',
      encoding_format: 'float' as const,
    },
    null,
    2,
  )
}

function setEmbedModelInJson(jsonText: string, model: string): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultEmbeddingJsonBody(model)
  }
}

function pickEmbedForIds(ids: string[], cur: string): string {
  if (ids.length) {
    return ids.includes(cur) ? cur : ids[0]!
  }
  if (EMBED_FALLBACK_IDS.includes(cur as (typeof EMBED_FALLBACK_IDS)[number])) {
    return cur
  }
  return DEFAULT_EMBED_MODEL
}

const RESPONSE_AUDIO_PCM_RATE_HZ = 24000

function responsesStreamTextDelta(j: Record<string, unknown>): string | null {
  const ty = j.type
  const d = j.delta
  if (typeof d !== 'string' || !d) {
    return null
  }
  if (
    ty === 'response.text.delta' ||
    ty === 'response.output_text.delta' ||
    ty === 'response.audio_transcript.delta'
  ) {
    return d
  }
  return null
}

function responsesStreamAudioDeltaB64(j: Record<string, unknown>): string | null {
  const ty = j.type
  if (ty !== 'response.output_audio.delta' && ty !== 'response.audio.delta') {
    return null
  }
  const d = j.delta
  return typeof d === 'string' && d.length > 0 ? d : null
}

function parseResponsesSseStream(raw: string): { text: string; pcm: Uint8Array | null } {
  let text = ''
  const pcmParts: Uint8Array[] = []
  for (const line of raw.split('\n')) {
    const trimmed = line.trim()
    if (!trimmed.startsWith('data: ')) {
      continue
    }
    const data = trimmed.slice(6)
    if (data === '[DONE]') {
      break
    }
    try {
      const j = JSON.parse(data) as Record<string, unknown>
      const td = responsesStreamTextDelta(j)
      if (td) {
        text += td
      }
      const b64 = responsesStreamAudioDeltaB64(j)
      if (b64) {
        const bin = atob(b64)
        const u8 = new Uint8Array(bin.length)
        for (let i = 0; i < bin.length; i++) {
          u8[i] = bin.charCodeAt(i)
        }
        pcmParts.push(u8)
      }
    } catch {
      /* skip bad chunk */
    }
  }
  if (pcmParts.length === 0) {
    return { text, pcm: null }
  }
  let n = 0
  for (const p of pcmParts) {
    n += p.length
  }
  const pcm = new Uint8Array(n)
  let off = 0
  for (const p of pcmParts) {
    pcm.set(p, off)
    off += p.length
  }
  return { text, pcm }
}

/** Map `image_generation_call.result` to a displayable `<img src>`. */
function imageGenerationResultToSrc(result: unknown): string | null {
  if (typeof result === 'string' && result.length > 0) {
    if (result.startsWith('data:')) {
      return result
    }
    if (result.startsWith('http://') || result.startsWith('https://')) {
      return result
    }
    return `data:image/png;base64,${result}`
  }
  if (result && typeof result === 'object') {
    const o = result as Record<string, unknown>
    const url = o.url
    if (typeof url === 'string' && url.length > 0) {
      return url
    }
    const b64 = o.b64_json
    if (typeof b64 === 'string' && b64.length > 0) {
      return `data:image/png;base64,${b64}`
    }
  }
  return null
}

function extractResponsesImageSrcsFromOutputItems(items: unknown[]): string[] {
  const out: string[] = []
  for (const item of items) {
    if (!item || typeof item !== 'object') {
      continue
    }
    const o = item as Record<string, unknown>
    if (o.type !== 'image_generation_call') {
      continue
    }
    const src = imageGenerationResultToSrc(o.result)
    if (src) {
      out.push(src)
    }
  }
  return [...new Set(out)]
}

/** Non-streaming Responses JSON → preview URLs/data URLs. */
function extractResponsesImageSrcsFromResponseJson(j: Record<string, unknown>): string[] {
  const output = j.output
  if (!Array.isArray(output)) {
    return []
  }
  return extractResponsesImageSrcsFromOutputItems(output)
}

/** Avoid rendering megabytes of base64 in the text panel. */
function truncateRespondJsonForPreview(j: Record<string, unknown>): Record<string, unknown> {
  const output = j.output
  if (!Array.isArray(output)) {
    return j
  }
  const nextOutput = output.map((item) => {
    if (!item || typeof item !== 'object') {
      return item
    }
    const o = item as Record<string, unknown>
    if (o.type !== 'image_generation_call' && o.type !== 'image_generation') {
      return item
    }
    const r = o.result
    if (typeof r === 'string' && r.length > 120) {
      return { ...o, result: `[base64 ${r.length} chars — see preview below]` }
    }
    return item
  })
  return { ...j, output: nextOutput }
}

/** Concatenate `output` arrays from streamed `data:` JSON events. */
function gatherOutputItemsFromResponsesSse(raw: string): unknown[] {
  const items: unknown[] = []
  for (const line of raw.split('\n')) {
    const trimmed = line.trim()
    if (!trimmed.startsWith('data: ')) {
      continue
    }
    const data = trimmed.slice(6)
    if (data === '[DONE]') {
      break
    }
    try {
      const j = JSON.parse(data) as Record<string, unknown>
      const output = j.output
      if (Array.isArray(output)) {
        items.push(...output)
      }
    } catch {
      /* skip */
    }
  }
  return items
}

/** Raw little-endian PCM16 mono → WAV for browser playback. */
function pcm16MonoLeToWavBlob(pcm: Uint8Array, sampleRateHz: number): Blob {
  const numChannels = 1
  const bitsPerSample = 16
  const blockAlign = (numChannels * bitsPerSample) >> 3
  const byteRate = sampleRateHz * blockAlign
  const dataSize = pcm.byteLength
  const buf = new ArrayBuffer(44 + dataSize)
  const v = new DataView(buf)
  const w = (o: number, s: string) => {
    for (let i = 0; i < s.length; i++) {
      v.setUint8(o + i, s.charCodeAt(i))
    }
  }
  w(0, 'RIFF')
  v.setUint32(4, 36 + dataSize, true)
  w(8, 'WAVE')
  w(12, 'fmt ')
  v.setUint32(16, 16, true)
  v.setUint16(20, 1, true)
  v.setUint16(22, numChannels, true)
  v.setUint32(24, sampleRateHz, true)
  v.setUint32(28, byteRate, true)
  v.setUint16(32, blockAlign, true)
  v.setUint16(34, bitsPerSample, true)
  w(36, 'data')
  v.setUint32(40, dataSize, true)
  new Uint8Array(buf, 44).set(pcm)
  return new Blob([buf], { type: 'audio/wav' })
}

async function fileToRawBase64(file: File): Promise<string> {
  const buf = await file.arrayBuffer()
  const bytes = new Uint8Array(buf)
  let bin = ''
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]!)
  }
  return btoa(bin)
}

function audioFormatFromFileName(name: string): string {
  const dot = name.lastIndexOf('.')
  const ext = dot >= 0 ? name.slice(dot + 1).toLowerCase() : ''
  if (
    ext === 'wav' ||
    ext === 'mp3' ||
    ext === 'm4a' ||
    ext === 'webm' ||
    ext === 'aac' ||
    ext === 'flac'
  ) {
    return ext
  }
  return 'wav'
}

/** Replace `input` with a user message carrying base64 audio (Responses API multimodal shape). */
async function mergeAudioFileIntoRespondJson(
  jsonText: string,
  file: File,
  model: string,
): Promise<string> {
  const b64 = await fileToRawBase64(file)
  const fmt = audioFormatFromFileName(file.name)
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultRespondBody(model, false)) as Record<string, unknown>
  }
  o.model = model
  let prompt = 'Describe this audio briefly.'
  if (typeof o.input === 'string' && o.input.trim()) {
    prompt = o.input.trim()
  }
  if (
    modelIsGPTAudio(model) &&
    (!Array.isArray(o.modalities) || (o.modalities as unknown[]).length === 0)
  ) {
    o.modalities = ['text', 'audio']
  }
  o.input = [
    {
      type: 'message',
      role: 'user',
      content: [
        { type: 'input_text', text: prompt },
        { type: 'input_audio', input_audio: { data: b64, format: fmt } },
      ],
    },
  ]
  return JSON.stringify(o, null, 2)
}

function authHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  return openAIChatAuthHeaders(apiEnv)
}

type ChatSurfaceTab = 'chat' | 'response' | 'embed'

export default function ChatPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [tab, setTab] = useState<ChatSurfaceTab>('chat')
  const [chatHttpSubTab, setChatHttpSubTab] = useState<ChatHttpSubTab>('openai')
  const [modelRows, setModelRows] = useState<ChatModelRow[]>([])
  const [anthropicModelRows, setAnthropicModelRows] = useState<ChatModelRow[]>([])
  const [embeddingModelIds, setEmbeddingModelIds] = useState<string[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)
  const [responseModelRows, setResponseModelRows] = useState<ChatModelRow[]>([])
  const [llmModel, setLlmModel] = useState(DEFAULT_DASHBOARD_MODEL)
  const [respondModel, setRespondModel] = useState(DEFAULT_DASHBOARD_MODEL)
  const [streamEnabled, setStreamEnabled] = useState(false)
  const [body, setBody] = useState(() => defaultOpenAIChatBody(DEFAULT_DASHBOARD_MODEL, false))
  const [sending, setSending] = useState(false)
  const [httpStatus, setHttpStatus] = useState<number | null>(null)
  const [responseText, setResponseText] = useState<string>('')
  const [err, setErr] = useState<string | null>(null)

  const [anthropicModel, setAnthropicModel] = useState(DEFAULT_ANTHROPIC_MODEL)
  const [anthropicStream, setAnthropicStream] = useState(false)
  const [anthropicBody, setAnthropicBody] = useState(() =>
    defaultAnthropicMessagesBody(DEFAULT_ANTHROPIC_MODEL, false),
  )
  const [anthropicSending, setAnthropicSending] = useState(false)
  const [anthropicHttpStatus, setAnthropicHttpStatus] = useState<number | null>(null)
  const [anthropicResponseText, setAnthropicResponseText] = useState('')
  const [anthropicErr, setAnthropicErr] = useState<string | null>(null)

  const [geminiModel, setGeminiModel] = useState(DEFAULT_GEMINI_MODEL)
  const [geminiModelRows, setGeminiModelRows] = useState<ChatModelRow[]>([])
  const [geminiStream, setGeminiStream] = useState(false)
  const [geminiBody, setGeminiBody] = useState(() => defaultGeminiGenerateContentBody())
  const [geminiSending, setGeminiSending] = useState(false)
  const [geminiHttpStatus, setGeminiHttpStatus] = useState<number | null>(null)
  const [geminiResponseText, setGeminiResponseText] = useState('')
  const [geminiErr, setGeminiErr] = useState<string | null>(null)

  const openaiImage = useChatMediaSlot()
  const openaiAudio = useChatMediaSlot()
  const openaiVideo = useChatMediaSlot()
  const anthropicImage = useChatMediaSlot()
  const anthropicAudio = useChatMediaSlot()
  const anthropicVideo = useChatMediaSlot()
  const geminiImage = useChatMediaSlot()
  const geminiAudio = useChatMediaSlot()
  const geminiVideo = useChatMediaSlot()

  const [respondStreamEnabled, setRespondStreamEnabled] = useState(false)
  const [respondBody, setRespondBody] = useState(() =>
    defaultRespondBody(DEFAULT_DASHBOARD_MODEL, false),
  )
  const [respondSending, setRespondSending] = useState(false)
  const [respondHttpStatus, setRespondHttpStatus] = useState<number | null>(null)
  const [respondResponseText, setRespondResponseText] = useState('')
  const [respondResponseImages, setRespondResponseImages] = useState<string[]>([])
  const [respondErr, setRespondErr] = useState<string | null>(null)

  const respondStreamAudioObjectURLRef = useRef<string | null>(null)
  const [respondStreamAudioURL, setRespondStreamAudioURL] = useState<string | null>(null)
  const respondAudioFileInputRef = useRef<HTMLInputElement | null>(null)

  const replaceRespondStreamAudio = useCallback((next: string | null) => {
    if (respondStreamAudioObjectURLRef.current) {
      URL.revokeObjectURL(respondStreamAudioObjectURLRef.current)
      respondStreamAudioObjectURLRef.current = null
    }
    if (next) {
      respondStreamAudioObjectURLRef.current = next
    }
    setRespondStreamAudioURL(next)
  }, [])

  useEffect(() => {
    return () => {
      if (respondStreamAudioObjectURLRef.current) {
        URL.revokeObjectURL(respondStreamAudioObjectURLRef.current)
      }
    }
  }, [])

  const [embedModel, setEmbedModel] = useState(DEFAULT_EMBED_MODEL)
  const [embedBody, setEmbedBody] = useState(() => defaultEmbeddingJsonBody(DEFAULT_EMBED_MODEL))
  const [embedSending, setEmbedSending] = useState(false)
  const [embedHttpStatus, setEmbedHttpStatus] = useState<number | null>(null)
  const [embedResponseText, setEmbedResponseText] = useState<string>('')
  const [embedErr, setEmbedErr] = useState<string | null>(null)

  const chatModelOptions = useMemo((): DashboardSelectOption[] => {
    if (!modelRows.length) {
      return [DEFAULT_DASHBOARD_MODEL, 'gpt-5.4', 'gpt-5.4-mini'].map((id) => ({
        value: id,
        label: id,
      }))
    }
    return modelRows.map((row) => ({
      value: row.id,
      label: row.id,
      badges: inputModalityBadges(row),
    }))
  }, [modelRows])

  const chatModelIds = useMemo(() => chatModelOptions.map((opt) => opt.value), [chatModelOptions])

  const anthropicModelOptions = useMemo((): DashboardSelectOption[] => {
    if (!anthropicModelRows.length) {
      return ['claude-haiku-4-5', 'claude-sonnet-5', 'claude-opus-4-8'].map((id) => ({
        value: id,
        label: id,
      }))
    }
    return anthropicModelRows.map((row) => ({
      value: row.id,
      label: row.id,
      badges: inputModalityBadges(row),
    }))
  }, [anthropicModelRows])

  const geminiModelOptions = useMemo((): DashboardSelectOption[] => {
    if (!geminiModelRows.length) {
      return ['gemini-3-flash-preview', 'gemini-2.5-flash', 'gemini-2.5-pro'].map((id) => ({
        value: id,
        label: id,
        badges: modelSupportsInputModality(id, [], 'image') ? ['Vision'] : undefined,
      }))
    }
    return geminiModelRows.map((row) => ({
      value: row.id,
      label: row.id,
      badges: inputModalityBadges(row),
    }))
  }, [geminiModelRows])

  const openaiImageEnabled = useMemo(
    () => modelSupportsInputModality(llmModel, modelRows, 'image'),
    [llmModel, modelRows],
  )
  const openaiAudioEnabled = useMemo(
    () => modelSupportsInputModality(llmModel, modelRows, 'audio'),
    [llmModel, modelRows],
  )
  const openaiVideoEnabled = useMemo(
    () => modelSupportsInputModality(llmModel, modelRows, 'video'),
    [llmModel, modelRows],
  )
  const openaiMediaEnabled = openaiImageEnabled || openaiAudioEnabled || openaiVideoEnabled

  const anthropicImageEnabled = useMemo(
    () => modelSupportsInputModality(anthropicModel, anthropicModelRows, 'image'),
    [anthropicModel, anthropicModelRows],
  )
  const anthropicAudioEnabled = useMemo(
    () => modelSupportsInputModality(anthropicModel, anthropicModelRows, 'audio'),
    [anthropicModel, anthropicModelRows],
  )
  const anthropicVideoEnabled = useMemo(
    () => modelSupportsInputModality(anthropicModel, anthropicModelRows, 'video'),
    [anthropicModel, anthropicModelRows],
  )
  const anthropicMediaEnabled =
    anthropicImageEnabled || anthropicAudioEnabled || anthropicVideoEnabled

  const geminiImageEnabled = useMemo(
    () => modelSupportsInputModality(geminiModel, geminiModelRows, 'image'),
    [geminiModel, geminiModelRows],
  )
  const geminiAudioEnabled = useMemo(
    () => modelSupportsInputModality(geminiModel, geminiModelRows, 'audio'),
    [geminiModel, geminiModelRows],
  )
  const geminiVideoEnabled = useMemo(
    () => modelSupportsInputModality(geminiModel, geminiModelRows, 'video'),
    [geminiModel, geminiModelRows],
  )
  const geminiMediaEnabled = geminiImageEnabled || geminiAudioEnabled || geminiVideoEnabled

  const respondModelOptions = useMemo(() => {
    if (!responseModelRows.length) {
      return chatModelOptions
    }
    return responseModelRows.map((row) => ({
      value: row.id,
      label: row.id,
      badges: inputModalityBadges(row),
    }))
  }, [responseModelRows, chatModelOptions])

  const embeddingModelOptions = useMemo(() => {
    return embeddingModelIds.length ? embeddingModelIds : [...EMBED_FALLBACK_IDS]
  }, [embeddingModelIds])

  const loadModels = useCallback(async () => {
    setModelsErr(null)
    try {
      const list = await fetchRouterModels(routerBaseURL, { capability: 'chat', apiEnv })
      let imageRows: ChatModelRow[] = []
      try {
        const imgResp = await fetchRouterModels(routerBaseURL, { capability: 'image', apiEnv })
        imageRows = imgResp.data
      } catch {
        /* image catalog optional for Responses picker */
      }
      const mergedResponses = mergeModelRowsUnique(list.data, imageRows)
      const filtered = openaiChatPickerRows(list.data).sort((a, b) => a.id.localeCompare(b.id))
      const anthropicFiltered = anthropicChatPickerRows(list.data).sort((a, b) =>
        a.id.localeCompare(b.id),
      )
      const geminiFiltered = geminiChatPickerRows(list.data).sort((a, b) =>
        a.id.localeCompare(b.id),
      )
      let ids = filtered.map((d) => d.id)
      if (ids.length === 0) {
        ids = [DEFAULT_DASHBOARD_MODEL, 'gpt-5.4', 'gpt-5.4-mini']
      }
      setModelRows(filtered)
      setAnthropicModelRows(anthropicFiltered)
      setGeminiModelRows(geminiFiltered)
      let aids = anthropicFiltered.map((d) => d.id)
      if (aids.length === 0) {
        aids = ['claude-haiku-4-5', 'claude-sonnet-5', 'claude-opus-4-8']
      }
      let gids = geminiFiltered.map((d) => d.id)
      if (gids.length === 0) {
        gids = ['gemini-3-flash-preview', 'gemini-2.5-flash', 'gemini-2.5-pro']
      }
      setGeminiModel((c) => pickGeminiForIds(gids, c))
      if (ids.length) {
        setLlmModel((c) => pickLlmForIds(ids, c))
        setBody((b) => {
          let cur = DEFAULT_DASHBOARD_MODEL
          try {
            const m = (JSON.parse(b) as { model?: string }).model
            if (typeof m === 'string' && m) {
              cur = m
            }
          } catch {
            /* use default */
          }
          return setModelInOpenAIChatBody(b, pickLlmForIds(ids, cur), null)
        })
        setAnthropicModel((c) => pickAnthropicForIds(aids, c))
        setAnthropicBody((b) => {
          let cur = DEFAULT_ANTHROPIC_MODEL
          try {
            const m = (JSON.parse(b) as { model?: string }).model
            if (typeof m === 'string' && m) {
              cur = m
            }
          } catch {
            /* use default */
          }
          return setModelInAnthropicBody(b, pickAnthropicForIds(aids, cur), null)
        })
        const respRows = responsesPickerRows(mergedResponses).sort((a, b) =>
          a.id.localeCompare(b.id),
        )
        let rids = respRows.map((d) => d.id)
        if (rids.length === 0) {
          rids = [...ids]
        }
        setResponseModelRows(respRows)
        setRespondModel((prev) => pickRespondForIds(rids, prev))
        setRespondBody((b) => {
          let cur = DEFAULT_DASHBOARD_MODEL
          try {
            const m = (JSON.parse(b) as { model?: string }).model
            if (typeof m === 'string' && m) {
              cur = m
            }
          } catch {
            /* use default */
          }
          return setModelInRespondBody(b, pickRespondForIds(rids, cur), null)
        })
      }
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setModelRows((prev) => (prev.length ? prev : []))
      setAnthropicModelRows((prev) => (prev.length ? prev : []))
      setGeminiModelRows((prev) => (prev.length ? prev : []))
      setResponseModelRows((prev) => (prev.length ? prev : []))
    }

    try {
      const em = await fetchEmbeddingModels(routerBaseURL, { apiEnv })
      const eids = em.data.map((d) => d.id).sort()
      setEmbeddingModelIds(eids)
      if (eids.length) {
        setEmbedModel((c) => pickEmbedForIds(eids, c))
        setEmbedBody((b) => {
          let cur = DEFAULT_EMBED_MODEL
          try {
            const m = (JSON.parse(b) as { model?: string }).model
            if (typeof m === 'string' && m) {
              cur = m
            }
          } catch {
            /* use default */
          }
          return setEmbedModelInJson(b, pickEmbedForIds(eids, cur))
        })
      }
    } catch {
      setEmbeddingModelIds([])
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / env change
    void loadModels()
  }, [loadModels])

  function applyLlmModel(m: string) {
    setLlmModel(m)
    setBody((b) => setModelInOpenAIChatBody(b, m, streamEnabled))
  }

  function applyAnthropicModel(m: string) {
    setAnthropicModel(m)
    setAnthropicBody((b) => setModelInAnthropicBody(b, m, anthropicStream))
  }

  function applyGeminiModel(m: string) {
    setGeminiModel(m)
  }

  function applyRespondModel(m: string) {
    setRespondModel(m)
    setRespondBody((b) => setModelInRespondBody(b, m, respondStreamEnabled))
  }

  function applyEmbedModel(m: string) {
    setEmbedModel(m)
    setEmbedBody((b) => setEmbedModelInJson(b, m))
  }

  async function applyOpenaiMediaFile(file: File, kind: ChatMediaKind) {
    const slot = kind === 'image' ? openaiImage : kind === 'audio' ? openaiAudio : openaiVideo
    const validationErr = validateChatMediaFile(file, kind)
    if (validationErr) {
      slot.setError(validationErr)
      return
    }
    slot.setLoading(true)
    slot.setError(null)
    try {
      const { rawB64, mediaType } = await readChatMediaFile(file, kind)
      slot.replacePreview(URL.createObjectURL(file))
      slot.setFileName(file.name)
      setBody((b) =>
        mergeMediaIntoOpenAIChatBody(
          b,
          kind,
          mediaType,
          rawB64,
          file.name,
          defaultPromptForMediaKind(kind),
        ),
      )
    } catch (e) {
      slot.setError(e instanceof Error ? e.message : String(e))
    } finally {
      slot.setLoading(false)
    }
  }

  async function applyAnthropicMediaFile(file: File, kind: ChatMediaKind) {
    const slot =
      kind === 'image' ? anthropicImage : kind === 'audio' ? anthropicAudio : anthropicVideo
    const validationErr = validateChatMediaFile(file, kind)
    if (validationErr) {
      slot.setError(validationErr)
      return
    }
    slot.setLoading(true)
    slot.setError(null)
    try {
      const { rawB64, mediaType } = await readChatMediaFile(file, kind)
      slot.replacePreview(URL.createObjectURL(file))
      slot.setFileName(file.name)
      setAnthropicBody((b) =>
        mergeMediaIntoAnthropicBody(b, kind, mediaType, rawB64, defaultPromptForMediaKind(kind)),
      )
    } catch (e) {
      slot.setError(e instanceof Error ? e.message : String(e))
    } finally {
      slot.setLoading(false)
    }
  }

  async function applyGeminiMediaFile(file: File, kind: ChatMediaKind) {
    const slot = kind === 'image' ? geminiImage : kind === 'audio' ? geminiAudio : geminiVideo
    const validationErr = validateChatMediaFile(file, kind)
    if (validationErr) {
      slot.setError(validationErr)
      return
    }
    slot.setLoading(true)
    slot.setError(null)
    try {
      const { rawB64, mediaType } = await readChatMediaFile(file, kind)
      slot.replacePreview(URL.createObjectURL(file))
      slot.setFileName(file.name)
      setGeminiBody((b) =>
        mergeInlineDataIntoGeminiBody(b, mediaType, rawB64, defaultPromptForMediaKind(kind)),
      )
    } catch (e) {
      slot.setError(e instanceof Error ? e.message : String(e))
    } finally {
      slot.setLoading(false)
    }
  }

  function clearOpenaiMedia() {
    openaiImage.clear()
    openaiAudio.clear()
    openaiVideo.clear()
  }

  function clearAnthropicMedia() {
    anthropicImage.clear()
    anthropicAudio.clear()
    anthropicVideo.clear()
  }

  function clearGeminiMedia() {
    geminiImage.clear()
    geminiAudio.clear()
    geminiVideo.clear()
  }

  function resetOpenaiChatTemplate() {
    clearOpenaiMedia()
    setBody(defaultOpenAIChatBody(llmModel, streamEnabled))
  }

  function resetAnthropicChatTemplate() {
    clearAnthropicMedia()
    setAnthropicBody(defaultAnthropicMessagesBody(anthropicModel, anthropicStream))
  }

  function resetGeminiChatTemplate() {
    clearGeminiMedia()
    setGeminiBody(defaultGeminiGenerateContentBody())
  }

  async function send() {
    setSending(true)
    setErr(null)
    setResponseText('')
    setHttpStatus(null)
    const base = routerBaseURL
    let payload: object
    try {
      payload = JSON.parse(body) as object
    } catch (e) {
      setErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setSending(false)
      return
    }
    const isStream = Boolean((payload as { stream?: boolean }).stream)
    try {
      const res = await fetch(`${base}/v1/chat/completions`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setHttpStatus(res.status)
      if (!isStream) {
        const t = await res.text()
        try {
          const j = JSON.parse(t) as object
          setResponseText(JSON.stringify(j, null, 2))
        } catch {
          setResponseText(t)
        }
        if (!res.ok) {
          setErr(`Request failed with HTTP ${res.status}`)
        }
        return
      }
      const t = await res.text()
      const { assembled, raw } = parseOpenAIChatSseDeltas(t)
      setResponseText(
        res.ok
          ? assembled || raw || '(empty stream body)'
          : `HTTP ${res.status}\n\n${t.slice(0, 4000)}`,
      )
      if (!res.ok) {
        setErr(`Request failed with HTTP ${res.status}`)
      } else if (!assembled.trim() && !raw.trim()) {
        setResponseText(raw || t)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setSending(false)
    }
  }

  async function sendAnthropic() {
    setAnthropicSending(true)
    setAnthropicErr(null)
    setAnthropicResponseText('')
    setAnthropicHttpStatus(null)
    const base = routerBaseURL
    let payload: object
    try {
      payload = JSON.parse(anthropicBody) as object
    } catch (e) {
      setAnthropicErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setAnthropicSending(false)
      return
    }
    const isStream = Boolean((payload as { stream?: boolean }).stream)
    try {
      const res = await fetch(`${base}/v1/messages`, {
        method: 'POST',
        headers: anthropicMessagesAuthHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setAnthropicHttpStatus(res.status)
      if (!isStream) {
        const t = await res.text()
        try {
          const j = JSON.parse(t) as object
          setAnthropicResponseText(JSON.stringify(j, null, 2))
        } catch {
          setAnthropicResponseText(t)
        }
        if (!res.ok) {
          setAnthropicErr(`Request failed with HTTP ${res.status}`)
        }
        return
      }
      const t = await res.text()
      const { assembled, raw } = parseAnthropicMessagesSseDeltas(t)
      setAnthropicResponseText(
        res.ok
          ? assembled || raw || '(empty stream body)'
          : `HTTP ${res.status}\n\n${t.slice(0, 4000)}`,
      )
      if (!res.ok) {
        setAnthropicErr(`Request failed with HTTP ${res.status}`)
      } else if (!assembled.trim() && !raw.trim()) {
        setAnthropicResponseText(raw || t)
      }
    } catch (e) {
      setAnthropicErr(e instanceof Error ? e.message : String(e))
    } finally {
      setAnthropicSending(false)
    }
  }

  async function sendGemini() {
    setGeminiSending(true)
    setGeminiErr(null)
    setGeminiResponseText('')
    setGeminiHttpStatus(null)
    const base = routerBaseURL
    let payload: object
    try {
      payload = JSON.parse(geminiBody) as object
    } catch (e) {
      setGeminiErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setGeminiSending(false)
      return
    }
    const action = geminiStream ? 'streamGenerateContent' : 'generateContent'
    const query = geminiStream ? '?alt=sse' : ''
    const pathSeg = `${encodeURIComponent(geminiModel)}:${action}`
    try {
      const res = await fetch(`${base}/v1beta/models/${pathSeg}${query}`, {
        method: 'POST',
        headers: geminiNativeAuthHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setGeminiHttpStatus(res.status)
      const t = await res.text()
      if (!geminiStream) {
        try {
          const j = JSON.parse(t) as object
          setGeminiResponseText(JSON.stringify(j, null, 2))
        } catch {
          setGeminiResponseText(t)
        }
        if (!res.ok) {
          setGeminiErr(`Request failed with HTTP ${res.status}`)
        }
        return
      }
      const { assembled, raw } = parseGeminiStreamGenerateSseDeltas(t)
      setGeminiResponseText(
        res.ok
          ? assembled || raw || '(empty stream body)'
          : `HTTP ${res.status}\n\n${t.slice(0, 4000)}`,
      )
      if (!res.ok) {
        setGeminiErr(`Request failed with HTTP ${res.status}`)
      } else if (!assembled.trim() && !raw.trim()) {
        setGeminiResponseText(raw || t)
      }
    } catch (e) {
      setGeminiErr(e instanceof Error ? e.message : String(e))
    } finally {
      setGeminiSending(false)
    }
  }

  async function embedRespondAudioFile(file: File | null) {
    if (!file) {
      return
    }
    try {
      setRespondErr(null)
      const next = await mergeAudioFileIntoRespondJson(respondBody, file, respondModel)
      setRespondBody(next)
    } catch (e) {
      setRespondErr(e instanceof Error ? e.message : String(e))
    } finally {
      if (respondAudioFileInputRef.current) {
        respondAudioFileInputRef.current.value = ''
      }
    }
  }

  async function sendRespond() {
    setRespondSending(true)
    replaceRespondStreamAudio(null)
    setRespondErr(null)
    setRespondResponseText('')
    setRespondResponseImages([])
    setRespondHttpStatus(null)
    const base = routerBaseURL
    let payload: object
    try {
      payload = JSON.parse(respondBody) as object
    } catch (e) {
      setRespondErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setRespondSending(false)
      return
    }
    const isStream = Boolean((payload as { stream?: boolean }).stream)
    try {
      const res = await fetch(`${base}/v1/responses`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setRespondHttpStatus(res.status)
      if (!isStream) {
        const t = await res.text()
        try {
          const j = JSON.parse(t) as Record<string, unknown>
          const imgs = extractResponsesImageSrcsFromResponseJson(j)
          setRespondResponseImages(imgs)
          setRespondResponseText(JSON.stringify(truncateRespondJsonForPreview(j), null, 2))
        } catch {
          setRespondResponseImages([])
          setRespondResponseText(t)
        }
        if (!res.ok) {
          setRespondErr(`Request failed with HTTP ${res.status}`)
        }
        return
      }
      const t = await res.text()
      if (!res.ok) {
        setRespondResponseImages([])
        setRespondResponseText(`HTTP ${res.status}\n\n${t.slice(0, 4000)}`)
        setRespondErr(`Request failed with HTTP ${res.status}`)
        return
      }
      const streamedOutputs = gatherOutputItemsFromResponsesSse(t)
      const streamedImgs = extractResponsesImageSrcsFromOutputItems(streamedOutputs)
      setRespondResponseImages(streamedImgs)
      const { text, pcm } = parseResponsesSseStream(t)
      const { assembled, raw } = parseOpenAIChatSseDeltas(t)
      let display = ''
      if (text.trim()) {
        display = text
      } else if (assembled.trim()) {
        display = assembled
      }
      if (pcm && pcm.length > 0) {
        const blob = pcm16MonoLeToWavBlob(pcm, RESPONSE_AUDIO_PCM_RATE_HZ)
        replaceRespondStreamAudio(URL.createObjectURL(blob))
        const note = `[Model audio stream: ${pcm.byteLength} bytes PCM → 24 kHz mono WAV preview below]`
        display = display ? `${display}\n\n${note}` : note
      }
      if (streamedImgs.length > 0 && display.trim()) {
        display += '\n\n[Image output: see previews below]'
      }
      if (!display) {
        display = raw.trim() || t.trim() || '(empty stream body)'
      }
      setRespondResponseText(display)
    } catch (e) {
      setRespondErr(e instanceof Error ? e.message : String(e))
    } finally {
      setRespondSending(false)
    }
  }

  async function sendEmbed() {
    setEmbedSending(true)
    setEmbedErr(null)
    setEmbedResponseText('')
    setEmbedHttpStatus(null)
    const base = routerBaseURL
    let payload: object
    try {
      payload = JSON.parse(embedBody) as object
    } catch (e) {
      setEmbedErr(`Invalid JSON: ${e instanceof Error ? e.message : String(e)}`)
      setEmbedSending(false)
      return
    }
    try {
      const res = await fetch(`${base}/v1/embeddings`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setEmbedHttpStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setEmbedResponseText(JSON.stringify(j, null, 2))
      } catch {
        setEmbedResponseText(t)
      }
      if (!res.ok) {
        setEmbedErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      setEmbedErr(e instanceof Error ? e.message : String(e))
    } finally {
      setEmbedSending(false)
    }
  }

  const originOrBase =
    routerBaseURL || (typeof window !== 'undefined' ? window.location.origin : '')

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Chat</h1>
        <p className="mt-1 text-sm text-slate-500">
          Exercise the router over <code className="text-cyan-500/80">/v1/chat/completions</code>{' '}
          (OpenAI Chat), <code className="text-amber-400/80">/v1/messages</code> (Anthropic),{' '}
          <code className="text-violet-400/80">/v1beta/models/…:generateContent</code> (Gemini
          native), <code className="text-sky-400/80">/v1/responses</code> (Response), and{' '}
          <code className="text-indigo-400/80">/v1/embeddings</code> (Embedding). Images (OpenAI{' '}
          <code className="text-amber-400/75">POST /images</code> plus Gemini{' '}
          <code className="text-violet-400/75">:generateContent</code>):{' '}
          <Link className="text-amber-400/90 hover:underline" to="../image">
            Image
          </Link>
          . TTS and STT:{' '}
          <Link className="text-emerald-400/90 hover:underline" to="../audio">
            Audio
          </Link>
          . Video generation surfaces (OpenAI{' '}
          <code className="text-fuchsia-400/80">/v1/videos</code>, LTX native, Veo LRO):{' '}
          <Link className="text-rose-400/90 hover:underline" to="../video">
            Video
          </Link>
          . WebSocket Realtime: sidebar. API keys:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          . Model ids:{' '}
          <Link className="text-slate-300/90 hover:underline" to="../models">
            Models
          </Link>
          ;{' '}
          <Link className="text-violet-400/90 hover:underline" to="../realtime">
            Realtime API
          </Link>
          .
        </p>
      </div>

      <div
        className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
        role="tablist"
        aria-label="Chat surface"
      >
        <button
          type="button"
          role="tab"
          id="tab-chat"
          aria-selected={tab === 'chat'}
          onClick={() => setTab('chat')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (tab === 'chat'
              ? 'border-cyan-500/50 bg-cyan-950/40 text-cyan-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <MessageSquareText className="h-4 w-4 shrink-0" />
          Chat
        </button>
        <button
          type="button"
          role="tab"
          id="tab-response"
          aria-selected={tab === 'response'}
          onClick={() => setTab('response')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (tab === 'response'
              ? 'border-sky-500/50 bg-sky-950/40 text-sky-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Reply className="h-4 w-4 shrink-0" />
          Response
        </button>
        <button
          type="button"
          role="tab"
          id="tab-embed"
          aria-selected={tab === 'embed'}
          onClick={() => setTab('embed')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (tab === 'embed'
              ? 'border-indigo-500/50 bg-indigo-950/40 text-indigo-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <Braces className="h-4 w-4 shrink-0" />
          Embedding
        </button>
      </div>

      {tab === 'chat' ? (
        <div className="space-y-4" role="tabpanel" id="tabpanel-chat" aria-labelledby="tab-chat">
          <div
            className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
            role="tablist"
            aria-label="Chat HTTP surface"
          >
            <button
              type="button"
              role="tab"
              aria-selected={chatHttpSubTab === 'openai'}
              onClick={() => setChatHttpSubTab('openai')}
              className={
                'inline-flex min-h-8 items-center rounded-md border px-3 py-1.5 text-xs font-medium transition ' +
                (chatHttpSubTab === 'openai'
                  ? 'border-cyan-500/50 bg-cyan-950/40 text-cyan-100'
                  : 'border-transparent text-slate-400 hover:text-slate-200')
              }
            >
              OpenAI Chat
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={chatHttpSubTab === 'anthropic'}
              onClick={() => setChatHttpSubTab('anthropic')}
              className={
                'inline-flex min-h-8 items-center rounded-md border px-3 py-1.5 text-xs font-medium transition ' +
                (chatHttpSubTab === 'anthropic'
                  ? 'border-amber-500/50 bg-amber-950/40 text-amber-100'
                  : 'border-transparent text-slate-400 hover:text-slate-200')
              }
            >
              Anthropic Messages
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={chatHttpSubTab === 'gemini'}
              onClick={() => setChatHttpSubTab('gemini')}
              className={
                'inline-flex min-h-8 items-center rounded-md border px-3 py-1.5 text-xs font-medium transition ' +
                (chatHttpSubTab === 'gemini'
                  ? 'border-violet-500/50 bg-violet-950/40 text-violet-100'
                  : 'border-transparent text-slate-400 hover:text-slate-200')
              }
            >
              Gemini native
            </button>
          </div>

          {chatHttpSubTab === 'openai' ? (
            <div className="space-y-6" role="tabpanel">
              <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
                <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
                  <Terminal className="h-4 w-4 text-cyan-400/90" />
                  Chat (HTTP)
                </h2>
                {modelsErr ? (
                  <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                    <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Could not load chat models: {modelsErr}. Using fallback ids — check{' '}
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
                <div className="mt-3">
                  <label className="text-xs font-medium text-slate-500" htmlFor="model-sel">
                    Model
                  </label>
                  <div className="mt-1 flex flex-wrap items-center gap-3">
                    <div className="min-w-0 flex-1 sm:max-w-md">
                      <DashboardSelect
                        id="model-sel"
                        value={llmModel}
                        onChange={applyLlmModel}
                        options={chatModelOptions}
                        className="focus:border-cyan-500/50"
                      />
                    </div>
                    <label className="flex shrink-0 cursor-pointer items-center gap-2 text-sm text-slate-300">
                      <input
                        type="checkbox"
                        className="rounded border-slate-600"
                        checked={streamEnabled}
                        onChange={(e) => {
                          const on = e.target.checked
                          setStreamEnabled(on)
                          setBody((b) => setModelInOpenAIChatBody(b, llmModel, on))
                        }}
                      />
                      Stream (SSE)
                    </label>
                  </div>
                  <p className="mt-1 text-[11px] text-slate-500">
                    Vision/Audio/Video badges show accepted input modalities.
                  </p>
                </div>
                {chatModelIds.length > 0 &&
                chatModelIds.every((id) => isRouterRealtimeModel(id)) ? (
                  <p className="mt-2 text-xs text-amber-200/85">
                    Every model in the picker looks like a Realtime id. For HTTP chat, add a
                    chat-capable model in the router config, or use the{' '}
                    <Link className="text-violet-400/90 hover:underline" to="../realtime">
                      Realtime API
                    </Link>{' '}
                    page.
                  </p>
                ) : null}
                <p className="mt-2 font-mono text-[11px] text-slate-500">
                  {originOrBase}
                  /v1/chat/completions
                </p>
                <div
                  className={
                    'mt-2 grid gap-3 ' +
                    (openaiMediaEnabled
                      ? 'lg:grid-cols-[minmax(0,1fr)_minmax(17.5rem,19rem)] lg:items-stretch'
                      : '')
                  }
                >
                  <div className="flex min-h-0 min-w-0 flex-col">
                    <label
                      className="flex h-7 shrink-0 items-center text-xs font-medium text-slate-500"
                      htmlFor="req-body"
                    >
                      JSON body
                    </label>
                    <textarea
                      id="req-body"
                      value={body}
                      onChange={(e) => setBody(e.target.value)}
                      rows={14}
                      spellCheck={false}
                      className="mt-1 min-h-[18rem] w-full flex-1 resize-y rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-cyan-500/50 focus:outline-none"
                    />
                  </div>
                  {openaiMediaEnabled ? (
                    <ChatMediaInputTabs
                      idPrefix="openai"
                      accent="cyan"
                      imageEnabled={openaiImageEnabled}
                      audioEnabled={openaiAudioEnabled}
                      videoEnabled={openaiVideoEnabled}
                      image={{
                        loading: openaiImage.loading,
                        error: openaiImage.error,
                        previewUrl: openaiImage.previewUrl,
                        fileName: openaiImage.fileName,
                        onFile: (file) => void applyOpenaiMediaFile(file, 'image'),
                        onClear: openaiImage.clear,
                      }}
                      audio={{
                        loading: openaiAudio.loading,
                        error: openaiAudio.error,
                        previewUrl: openaiAudio.previewUrl,
                        fileName: openaiAudio.fileName,
                        onFile: (file) => void applyOpenaiMediaFile(file, 'audio'),
                        onClear: openaiAudio.clear,
                      }}
                      video={{
                        loading: openaiVideo.loading,
                        error: openaiVideo.error,
                        previewUrl: openaiVideo.previewUrl,
                        fileName: openaiVideo.fileName,
                        onFile: (file) => void applyOpenaiMediaFile(file, 'video'),
                        onClear: openaiVideo.clear,
                      }}
                    />
                  ) : null}
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => void send()}
                    disabled={sending || isRouterRealtimeModel(llmModel)}
                    className="inline-flex items-center gap-2 rounded-md border border-cyan-500/40 bg-cyan-950/30 px-4 py-2 text-sm font-medium text-cyan-100 hover:bg-cyan-900/40 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    {sending ? (
                      <Loader2 className="h-4 w-4 animate-spin" />
                    ) : (
                      <Play className="h-4 w-4" />
                    )}
                    Send
                  </button>
                  <button
                    type="button"
                    onClick={resetOpenaiChatTemplate}
                    className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
                  >
                    Reset template
                  </button>
                </div>
              </div>

              <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
                <h2 className="text-sm font-medium text-slate-300">Response</h2>
                {err ? <p className="mt-2 text-sm text-amber-300/90">{err}</p> : null}
                {httpStatus !== null ? (
                  <p className="mt-2 font-mono text-xs text-slate-500">HTTP {httpStatus}</p>
                ) : null}
                <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
                  {responseText || (sending ? '…' : '—')}
                </pre>
              </div>
            </div>
          ) : chatHttpSubTab === 'anthropic' ? (
            <div className="space-y-6" role="tabpanel">
              <div className="rounded-xl border border-amber-500/15 bg-slate-900/50 p-4">
                <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
                  <MessageSquareText className="h-4 w-4 text-amber-400/90" />
                  Anthropic Messages (HTTP)
                </h2>
                {modelsErr ? (
                  <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                    <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Could not load models: {modelsErr}. Using fallback Claude ids — check{' '}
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
                <div className="mt-3">
                  <label
                    className="text-xs font-medium text-slate-500"
                    htmlFor="anthropic-model-sel"
                  >
                    Model
                  </label>
                  <div className="mt-1 flex flex-wrap items-center gap-3">
                    <div className="min-w-0 flex-1 sm:max-w-md">
                      <DashboardSelect
                        id="anthropic-model-sel"
                        value={anthropicModel}
                        onChange={applyAnthropicModel}
                        options={anthropicModelOptions}
                        className="focus:border-amber-500/50"
                      />
                    </div>
                    <label className="flex shrink-0 cursor-pointer items-center gap-2 text-sm text-slate-300">
                      <input
                        type="checkbox"
                        className="rounded border-slate-600"
                        checked={anthropicStream}
                        onChange={(e) => {
                          const on = e.target.checked
                          setAnthropicStream(on)
                          setAnthropicBody((b) => setModelInAnthropicBody(b, anthropicModel, on))
                        }}
                      />
                      Stream (SSE)
                    </label>
                  </div>
                  <p className="mt-1 text-[11px] text-slate-500">
                    Vision/Audio/Video badges show accepted input modalities.
                  </p>
                </div>
                <p className="mt-2 font-mono text-[11px] text-slate-500">
                  {originOrBase}
                  /v1/messages
                </p>
                <div
                  className={
                    'mt-2 grid gap-3 ' +
                    (anthropicMediaEnabled
                      ? 'lg:grid-cols-[minmax(0,1fr)_minmax(17.5rem,19rem)] lg:items-stretch'
                      : '')
                  }
                >
                  <div className="flex min-h-0 min-w-0 flex-col">
                    <label
                      className="flex h-7 shrink-0 items-center text-xs font-medium text-slate-500"
                      htmlFor="anthropic-req-body"
                    >
                      JSON body
                    </label>
                    <textarea
                      id="anthropic-req-body"
                      value={anthropicBody}
                      onChange={(e) => setAnthropicBody(e.target.value)}
                      rows={14}
                      spellCheck={false}
                      className="mt-1 min-h-[18rem] w-full flex-1 resize-y rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-amber-500/50 focus:outline-none"
                    />
                  </div>
                  {anthropicMediaEnabled ? (
                    <ChatMediaInputTabs
                      idPrefix="anthropic"
                      accent="amber"
                      imageEnabled={anthropicImageEnabled}
                      audioEnabled={anthropicAudioEnabled}
                      videoEnabled={anthropicVideoEnabled}
                      image={{
                        loading: anthropicImage.loading,
                        error: anthropicImage.error,
                        previewUrl: anthropicImage.previewUrl,
                        fileName: anthropicImage.fileName,
                        onFile: (file) => void applyAnthropicMediaFile(file, 'image'),
                        onClear: anthropicImage.clear,
                      }}
                      audio={{
                        loading: anthropicAudio.loading,
                        error: anthropicAudio.error,
                        previewUrl: anthropicAudio.previewUrl,
                        fileName: anthropicAudio.fileName,
                        onFile: (file) => void applyAnthropicMediaFile(file, 'audio'),
                        onClear: anthropicAudio.clear,
                      }}
                      video={{
                        loading: anthropicVideo.loading,
                        error: anthropicVideo.error,
                        previewUrl: anthropicVideo.previewUrl,
                        fileName: anthropicVideo.fileName,
                        onFile: (file) => void applyAnthropicMediaFile(file, 'video'),
                        onClear: anthropicVideo.clear,
                      }}
                    />
                  ) : null}
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => void sendAnthropic()}
                    disabled={anthropicSending}
                    className="inline-flex items-center gap-2 rounded-md border border-amber-500/40 bg-amber-950/30 px-4 py-2 text-sm font-medium text-amber-100 hover:bg-amber-900/40 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    {anthropicSending ? (
                      <Loader2 className="h-4 w-4 animate-spin" />
                    ) : (
                      <Play className="h-4 w-4" />
                    )}
                    Send
                  </button>
                  <button
                    type="button"
                    onClick={resetAnthropicChatTemplate}
                    className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
                  >
                    Reset template
                  </button>
                </div>
              </div>

              <div className="rounded-xl border border-amber-500/15 bg-slate-900/50 p-4">
                <h2 className="text-sm font-medium text-slate-300">Response</h2>
                {anthropicErr ? (
                  <p className="mt-2 text-sm text-amber-300/90">{anthropicErr}</p>
                ) : null}
                {anthropicHttpStatus !== null ? (
                  <p className="mt-2 font-mono text-xs text-slate-500">
                    HTTP {anthropicHttpStatus}
                  </p>
                ) : null}
                <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
                  {anthropicResponseText || (anthropicSending ? '…' : '—')}
                </pre>
              </div>
            </div>
          ) : (
            <div className="space-y-6" role="tabpanel">
              <div className="rounded-xl border border-violet-500/15 bg-slate-900/50 p-4">
                <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
                  <MessageSquareText className="h-4 w-4 text-violet-400/90" />
                  Gemini native (HTTP)
                </h2>
                {modelsErr ? (
                  <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                    <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Could not load models: {modelsErr}. Using fallback Gemini ids — check{' '}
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
                <div className="mt-3">
                  <label className="text-xs font-medium text-slate-500" htmlFor="gemini-model-sel">
                    Model
                  </label>
                  <div className="mt-1 flex flex-wrap items-center gap-3">
                    <div className="min-w-0 flex-1 sm:max-w-md">
                      <DashboardSelect
                        id="gemini-model-sel"
                        value={geminiModel}
                        onChange={applyGeminiModel}
                        options={geminiModelOptions}
                        className="focus:border-violet-500/50"
                      />
                    </div>
                    <label className="flex shrink-0 cursor-pointer items-center gap-2 text-sm text-slate-300">
                      <input
                        type="checkbox"
                        className="rounded border-slate-600"
                        checked={geminiStream}
                        onChange={(e) => setGeminiStream(e.target.checked)}
                      />
                      Stream (SSE)
                    </label>
                  </div>
                  <p className="mt-1 text-[11px] text-slate-500">
                    Tests vertexai-native / google-native providers via Gemini REST.
                  </p>
                </div>
                <p className="mt-2 font-mono text-[11px] text-slate-500">
                  {originOrBase}
                  /v1beta/models/{geminiModel}:
                  {geminiStream ? 'streamGenerateContent?alt=sse' : 'generateContent'}
                </p>
                <div
                  className={
                    'mt-2 grid gap-3 ' +
                    (geminiMediaEnabled
                      ? 'lg:grid-cols-[minmax(0,1fr)_minmax(17.5rem,19rem)] lg:items-stretch'
                      : '')
                  }
                >
                  <div className="flex min-h-0 min-w-0 flex-col">
                    <label
                      className="flex h-7 shrink-0 items-center text-xs font-medium text-slate-500"
                      htmlFor="gemini-req-body"
                    >
                      JSON body
                    </label>
                    <textarea
                      id="gemini-req-body"
                      value={geminiBody}
                      onChange={(e) => setGeminiBody(e.target.value)}
                      rows={14}
                      spellCheck={false}
                      className="mt-1 min-h-[18rem] w-full flex-1 resize-y rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-violet-500/50 focus:outline-none"
                    />
                  </div>
                  {geminiMediaEnabled ? (
                    <ChatMediaInputTabs
                      idPrefix="gemini"
                      accent="violet"
                      imageEnabled={geminiImageEnabled}
                      audioEnabled={geminiAudioEnabled}
                      videoEnabled={geminiVideoEnabled}
                      image={{
                        loading: geminiImage.loading,
                        error: geminiImage.error,
                        previewUrl: geminiImage.previewUrl,
                        fileName: geminiImage.fileName,
                        onFile: (file) => void applyGeminiMediaFile(file, 'image'),
                        onClear: geminiImage.clear,
                      }}
                      audio={{
                        loading: geminiAudio.loading,
                        error: geminiAudio.error,
                        previewUrl: geminiAudio.previewUrl,
                        fileName: geminiAudio.fileName,
                        onFile: (file) => void applyGeminiMediaFile(file, 'audio'),
                        onClear: geminiAudio.clear,
                      }}
                      video={{
                        loading: geminiVideo.loading,
                        error: geminiVideo.error,
                        previewUrl: geminiVideo.previewUrl,
                        fileName: geminiVideo.fileName,
                        onFile: (file) => void applyGeminiMediaFile(file, 'video'),
                        onClear: geminiVideo.clear,
                      }}
                    />
                  ) : null}
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => void sendGemini()}
                    disabled={geminiSending}
                    className="inline-flex items-center gap-2 rounded-md border border-violet-500/40 bg-violet-950/30 px-4 py-2 text-sm font-medium text-violet-100 hover:bg-violet-900/40 disabled:cursor-not-allowed disabled:opacity-50"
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
                    onClick={resetGeminiChatTemplate}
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
                <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
                  {geminiResponseText || (geminiSending ? '…' : '—')}
                </pre>
              </div>
            </div>
          )}
        </div>
      ) : null}

      {tab === 'response' ? (
        <div
          className="space-y-6"
          role="tabpanel"
          id="tabpanel-response"
          aria-labelledby="tab-response"
        >
          <div className="rounded-xl border border-sky-500/15 bg-slate-900/50 p-4">
            <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
              <Reply className="h-4 w-4 text-sky-400/90" />
              Response (HTTP)
            </h2>
            {modelsErr ? (
              <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>Could not load models: {modelsErr}.</span>
              </p>
            ) : null}
            <div className="mt-3">
              <label className="text-xs font-medium text-slate-500" htmlFor="respond-model-sel">
                Model
              </label>
              <div className="mt-1 flex flex-wrap items-center gap-3">
                <div className="min-w-0 flex-1 sm:max-w-md">
                  <DashboardSelect
                    id="respond-model-sel"
                    value={respondModel}
                    onChange={applyRespondModel}
                    options={respondModelOptions}
                    className="focus:border-sky-500/50"
                  />
                </div>
                <label className="flex shrink-0 cursor-pointer items-center gap-2 text-sm text-slate-300">
                  <input
                    type="checkbox"
                    className="rounded border-slate-600"
                    checked={respondStreamEnabled}
                    onChange={(e) => {
                      const on = e.target.checked
                      setRespondStreamEnabled(on)
                      setRespondBody((b) => setModelInRespondBody(b, respondModel, on))
                    }}
                  />
                  Stream (SSE)
                </label>
              </div>
              <p className="mt-1 text-[11px] text-slate-500">
                Vision/Audio/Video badges show accepted input modalities.
              </p>
            </div>
            <p className="mt-2 text-[11px] leading-relaxed text-slate-500">
              Text, audio (<span className="font-mono text-slate-400">gpt-audio-*</span>), and
              Responses image-generation (
              <span className="font-mono text-slate-400">gpt-image-*</span>,{' '}
              <span className="font-mono text-slate-400">
                tools: [&quot;image_generation&quot;]
              </span>
              ): stream audio from{' '}
              <span className="font-mono text-slate-400">response.output_audio.delta</span>; images
              from{' '}
              <span className="font-mono text-slate-400">
                output[].type === &quot;image_generation_call&quot;
              </span>
              .
            </p>
            <p className="mt-2 font-mono text-[11px] text-slate-500">{originOrBase}/v1/responses</p>
            <div className="mt-3">
              <label className="text-xs font-medium text-slate-500" htmlFor="respond-audio-file">
                Optional audio in — embed as base64 <span className="font-mono">input_audio</span>{' '}
                (replaces <span className="font-mono">input</span> with a user message)
              </label>
              <input
                id="respond-audio-file"
                ref={respondAudioFileInputRef}
                type="file"
                accept="audio/*,.mp3,.wav,.m4a,.webm,.ogg,.flac"
                className="mt-1 block w-full max-w-md text-xs text-slate-300 file:mr-2 file:rounded-md file:border file:border-sky-500/30 file:bg-sky-950/40 file:px-2 file:py-1 file:text-sky-100"
                onChange={(e) => {
                  const f = e.target.files?.[0] ?? null
                  void embedRespondAudioFile(f)
                }}
              />
            </div>
            <label
              className="mt-2 block text-xs font-medium text-slate-500"
              htmlFor="respond-req-body"
            >
              JSON body
            </label>
            <textarea
              id="respond-req-body"
              value={respondBody}
              onChange={(e) => setRespondBody(e.target.value)}
              rows={14}
              spellCheck={false}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-sky-500/50 focus:outline-none"
            />
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void sendRespond()}
                disabled={respondSending || isRouterRealtimeModel(respondModel)}
                className="inline-flex items-center gap-2 rounded-md border border-sky-500/40 bg-sky-950/30 px-4 py-2 text-sm font-medium text-sky-100 hover:bg-sky-900/40 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {respondSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() =>
                  setRespondBody(defaultRespondBody(respondModel, respondStreamEnabled))
                }
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Reset template
              </button>
            </div>
          </div>
          <div className="rounded-xl border border-sky-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {respondErr ? <p className="mt-2 text-sm text-amber-300/90">{respondErr}</p> : null}
            {respondHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {respondHttpStatus}</p>
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {respondResponseText || (respondSending ? '…' : '—')}
            </pre>
            {respondResponseImages.length > 0 ? (
              <div className="mt-3 space-y-3">
                <p className="text-xs font-medium text-slate-500">Generated image(s)</p>
                <div className="flex flex-wrap gap-3">
                  {respondResponseImages.map((src, i) => (
                    <img
                      key={`respond-img-${i}`}
                      src={src}
                      alt={`Responses output ${i + 1}`}
                      className="max-h-[min(24rem,70vh)] max-w-full rounded-lg border border-slate-700/60 bg-black/40 object-contain"
                    />
                  ))}
                </div>
              </div>
            ) : null}
            {respondStreamAudioURL ? (
              <div className="mt-3">
                <p className="text-xs font-medium text-slate-500">Streamed model audio</p>
                <audio className="mt-2 w-full max-w-md" controls src={respondStreamAudioURL} />
              </div>
            ) : null}
          </div>
        </div>
      ) : null}

      {tab === 'embed' ? (
        <div className="space-y-6" role="tabpanel" id="tabpanel-embed" aria-labelledby="tab-embed">
          <div className="rounded-xl border border-indigo-500/15 bg-slate-900/50 p-4">
            <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
              <Braces className="h-4 w-4 text-indigo-400/90" />
              Embeddings (HTTP)
            </h2>
            <div className="mt-3">
              <label className="text-xs font-medium text-slate-500" htmlFor="embed-model-sel">
                Model
              </label>
              <div className="mt-1 max-w-md">
                <DashboardSelect
                  id="embed-model-sel"
                  value={embedModel}
                  onChange={applyEmbedModel}
                  options={embeddingModelOptions.map((id) => ({ value: id, label: id }))}
                  className="focus:border-indigo-500/50"
                />
              </div>
            </div>
            <p className="mt-2 font-mono text-[11px] text-slate-500">
              {originOrBase}/v1/embeddings
            </p>
            <label
              className="mt-2 block text-xs font-medium text-slate-500"
              htmlFor="embed-req-body"
            >
              JSON body
            </label>
            <textarea
              id="embed-req-body"
              value={embedBody}
              onChange={(e) => setEmbedBody(e.target.value)}
              rows={12}
              spellCheck={false}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-indigo-500/50 focus:outline-none"
            />
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void sendEmbed()}
                disabled={embedSending}
                className="inline-flex items-center gap-2 rounded-md border border-indigo-500/40 bg-indigo-950/30 px-4 py-2 text-sm font-medium text-indigo-100 hover:bg-indigo-900/40 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {embedSending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                Send
              </button>
              <button
                type="button"
                onClick={() => setEmbedBody(defaultEmbeddingJsonBody(embedModel))}
                className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
              >
                Reset template
              </button>
            </div>
          </div>
          <div className="rounded-xl border border-indigo-500/15 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-300">Response</h2>
            {embedErr ? <p className="mt-2 text-sm text-amber-300/90">{embedErr}</p> : null}
            {embedHttpStatus !== null ? (
              <p className="mt-2 font-mono text-xs text-slate-500">HTTP {embedHttpStatus}</p>
            ) : null}
            <pre className="mt-2 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
              {embedResponseText || (embedSending ? '…' : '—')}
            </pre>
          </div>
        </div>
      ) : null}
    </div>
  )
}
