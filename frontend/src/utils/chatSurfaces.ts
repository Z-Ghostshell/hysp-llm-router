import type { DashboardApiEnv, ModelsListResponse } from '../api/client'
import { getStoredRouterApiKey } from '../api/client'

export type ChatModelRow = ModelsListResponse['data'][number]

export const DEFAULT_ANTHROPIC_MODEL = 'claude-haiku-4-5'

export function rowHasCapability(row: ChatModelRow, cap: string): boolean {
  return (row.capabilities ?? []).includes(cap)
}

export function rowHasInboundApi(row: ChatModelRow, apiId: string): boolean {
  return (row.inbound_client_apis ?? []).some((a) => a.id === apiId)
}

/** Chat tab: OpenAI-shaped /v1/chat/completions (excludes Anthropic-only rows). */
export function openaiChatPickerRows(rows: ChatModelRow[]): ChatModelRow[] {
  return rows.filter(
    (m) =>
      rowHasInboundApi(m, 'openai_chat') &&
      rowHasCapability(m, 'chat') &&
      !rowHasCapability(m, 'video') &&
      !(rowHasCapability(m, 'audio') && !rowHasCapability(m, 'chat')),
  )
}

/** Chat tab: Anthropic Messages /v1/messages. */
export function anthropicChatPickerRows(rows: ChatModelRow[]): ChatModelRow[] {
  return rows.filter(
    (m) => rowHasInboundApi(m, 'anthropic_messages') && rowHasCapability(m, 'chat'),
  )
}

/** Chat tab: Gemini native POST /v1beta/models/{id}:generateContent. */
export function geminiChatPickerRows(rows: ChatModelRow[]): ChatModelRow[] {
  return rows.filter(
    (m) =>
      rowHasInboundApi(m, 'gemini_native') &&
      rowHasCapability(m, 'chat') &&
      !rowHasCapability(m, 'video'),
  )
}

export const DEFAULT_GEMINI_MODEL = 'gemini-3-flash-preview'

export function modelIsGPTAudio(model: string): boolean {
  return model.toLowerCase().includes('gpt-audio')
}

export function defaultOpenAIChatBody(model: string, stream: boolean): string {
  if (modelIsGPTAudio(model)) {
    return JSON.stringify(
      {
        model,
        modalities: ['text', 'audio'],
        audio: { voice: 'alloy', format: 'pcm16' },
        messages: [{ role: 'user', content: 'Say hi in one short sentence.' }],
        max_completion_tokens: 256,
        stream,
      },
      null,
      2,
    )
  }
  return JSON.stringify(
    {
      model,
      messages: [{ role: 'user', content: 'Say hi in one short sentence.' }],
      max_completion_tokens: 256,
      stream,
    },
    null,
    2,
  )
}

export function setModelInOpenAIChatBody(
  jsonText: string,
  model: string,
  stream: boolean | null,
): string {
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
    } else {
      delete o.modalities
      delete o.audio
    }
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultOpenAIChatBody(model, stream ?? false)
  }
}

export function defaultAnthropicMessagesBody(model: string, stream: boolean): string {
  return JSON.stringify(
    {
      model,
      max_tokens: 1024,
      system: 'You are a helpful assistant.',
      messages: [{ role: 'user', content: 'Say hi in one short sentence.' }],
      stream,
    },
    null,
    2,
  )
}

export function setModelInAnthropicBody(
  jsonText: string,
  model: string,
  stream: boolean | null,
): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    if (stream !== null) {
      o.stream = stream
    }
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultAnthropicMessagesBody(model, stream ?? false)
  }
}

export function defaultGeminiGenerateContentBody(): string {
  return JSON.stringify(
    {
      contents: [
        {
          role: 'user',
          parts: [{ text: 'Say hi in one short sentence.' }],
        },
      ],
      generationConfig: {
        maxOutputTokens: 256,
      },
    },
    null,
    2,
  )
}

export function parseOpenAIChatSseDeltas(raw: string): { assembled: string; raw: string } {
  let assembled = ''
  for (const line of raw.split('\n')) {
    const t = line.trim()
    if (!t.startsWith('data: ')) {
      continue
    }
    const data = t.slice(6)
    if (data === '[DONE]') {
      break
    }
    try {
      const j = JSON.parse(data) as {
        choices?: { delta?: { content?: string | unknown } }[]
      }
      const c = j.choices?.[0]?.delta?.content
      if (typeof c === 'string') {
        assembled += c
      }
    } catch {
      /* skip bad chunk */
    }
  }
  return { assembled, raw }
}

export function parseAnthropicMessagesSseDeltas(raw: string): { assembled: string; raw: string } {
  let assembled = ''
  for (const line of raw.split('\n')) {
    const t = line.trim()
    if (!t.startsWith('data: ')) {
      continue
    }
    const data = t.slice(6)
    if (data === '[DONE]') {
      break
    }
    try {
      const j = JSON.parse(data) as {
        type?: string
        delta?: { type?: string; text?: string }
      }
      if (j.type === 'content_block_delta' && j.delta?.type === 'text_delta') {
        const text = j.delta.text
        if (typeof text === 'string') {
          assembled += text
        }
      }
    } catch {
      /* skip bad chunk */
    }
  }
  return { assembled, raw }
}

export function parseGeminiStreamGenerateSseDeltas(raw: string): {
  assembled: string
  raw: string
} {
  let assembled = ''
  for (const line of raw.split('\n')) {
    const t = line.trim()
    if (!t.startsWith('data: ')) {
      continue
    }
    const data = t.slice(6)
    if (data === '[DONE]') {
      break
    }
    try {
      const j = JSON.parse(data) as {
        candidates?: { content?: { parts?: { text?: string }[] } }[]
      }
      const parts = j.candidates?.[0]?.content?.parts ?? []
      for (const part of parts) {
        if (typeof part.text === 'string') {
          assembled += part.text
        }
      }
    } catch {
      /* skip bad chunk */
    }
  }
  return { assembled, raw }
}

export function openAIChatAuthHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  const k = getStoredRouterApiKey(apiEnv).trim()
  if (k) {
    headers.Authorization = `Bearer ${k}`
  }
  return headers
}

export function anthropicMessagesAuthHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  return {
    ...openAIChatAuthHeaders(apiEnv),
    'anthropic-version': '2023-06-01',
  }
}

export function geminiNativeAuthHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  return openAIChatAuthHeaders(apiEnv)
}

export function pickModelForIds(ids: string[], cur: string, fallback: string): string {
  if (ids.length) {
    return ids.includes(cur) ? cur : ids[0]!
  }
  return fallback
}

export function inputModalityBadges(row: ChatModelRow | undefined): string[] {
  const mods = new Set(row?.input_modalities ?? [])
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

export type ChatMediaKind = 'image' | 'audio' | 'video'
export type ChatInputModality = 'text' | ChatMediaKind

export const VISION_IMAGE_ACCEPT =
  'image/png,image/jpeg,image/webp,image/gif,.png,.jpg,.jpeg,.webp,.gif'
export const VISION_IMAGE_HINT = 'PNG, JPEG, WebP, GIF · up to ~20 MB'

export const CHAT_AUDIO_ACCEPT =
  'audio/wav,audio/wave,audio/x-wav,audio/mpeg,audio/mp3,audio/mp4,audio/m4a,audio/webm,audio/ogg,.wav,.mp3,.m4a,.webm,.ogg'
export const CHAT_AUDIO_HINT = 'WAV, MP3, M4A, WebM, OGG · up to ~25 MB'

export const CHAT_VIDEO_ACCEPT = 'video/mp4,video/webm,video/quicktime,.mp4,.webm,.mov'
export const CHAT_VIDEO_HINT = 'MP4, WebM, MOV · up to ~50 MB'

export const DEFAULT_VISION_PROMPT = "What's in this image? Describe it briefly."
export const DEFAULT_AUDIO_PROMPT = 'Transcribe or describe this audio briefly.'
export const DEFAULT_VIDEO_PROMPT = 'Describe what happens in this video briefly.'

const MAX_VISION_IMAGE_BYTES = 20 * 1024 * 1024
const MAX_CHAT_AUDIO_BYTES = 25 * 1024 * 1024
const MAX_CHAT_VIDEO_BYTES = 50 * 1024 * 1024

export function rowSupportsInputModality(
  row: ChatModelRow | undefined,
  modality: ChatMediaKind,
): boolean {
  return (row?.input_modalities ?? []).includes(modality)
}

export function rowSupportsVisionInput(row: ChatModelRow | undefined): boolean {
  return rowSupportsInputModality(row, 'image')
}

export function rowSupportsAudioInput(row: ChatModelRow | undefined): boolean {
  return rowSupportsInputModality(row, 'audio')
}

export function rowSupportsVideoInput(row: ChatModelRow | undefined): boolean {
  return rowSupportsInputModality(row, 'video')
}

/** Heuristic when the router catalog is empty or the row is missing (image only). */
export function modelIdLikelySupportsVision(modelId: string): boolean {
  const m = modelId.toLowerCase()
  if (m.startsWith('claude-') || m.includes('gpt-5') || m.includes('gpt-4')) {
    return true
  }
  if (!m.startsWith('gemini-')) {
    return false
  }
  if (m.includes('flash-image') || m.includes('pro-image') || m.includes('live')) {
    return false
  }
  return true
}

function badgeForModality(modality: ChatMediaKind): string {
  if (modality === 'image') return 'Vision'
  if (modality === 'audio') return 'Audio'
  return 'Video'
}

/** Catalog-driven: show panel when input_modalities includes the kind. */
export function modelSupportsInputModality(
  modelId: string,
  rows: ChatModelRow[],
  modality: ChatMediaKind,
  optionBadges?: string[],
): boolean {
  const row = rows.find((r) => r.id === modelId)
  if (row) {
    return rowSupportsInputModality(row, modality)
  }
  if (optionBadges?.includes(badgeForModality(modality))) {
    return true
  }
  if (modality === 'image') {
    return modelIdLikelySupportsVision(modelId)
  }
  return false
}

export function modelSupportsVisionInput(
  modelId: string,
  rows: ChatModelRow[],
  optionBadges?: string[],
): boolean {
  return modelSupportsInputModality(modelId, rows, 'image', optionBadges)
}

export function validateChatMediaFile(file: File, kind: ChatMediaKind): string | null {
  if (kind === 'image') {
    return validateVisionImageFile(file)
  }
  if (kind === 'audio') {
    if (!file.type.startsWith('audio/')) {
      const ext = file.name.split('.').pop()?.toLowerCase() ?? ''
      if (!['wav', 'mp3', 'm4a', 'webm', 'ogg'].includes(ext)) {
        return 'Please upload a WAV, MP3, M4A, WebM, or OGG audio file.'
      }
    }
    if (file.size > MAX_CHAT_AUDIO_BYTES) {
      return `Audio is too large (${Math.round(file.size / (1024 * 1024))} MB). Max ~25 MB.`
    }
    return null
  }
  if (!file.type.startsWith('video/')) {
    const ext = file.name.split('.').pop()?.toLowerCase() ?? ''
    if (!['mp4', 'webm', 'mov'].includes(ext)) {
      return 'Please upload an MP4, WebM, or MOV video file.'
    }
  }
  if (file.size > MAX_CHAT_VIDEO_BYTES) {
    return `Video is too large (${Math.round(file.size / (1024 * 1024))} MB). Max ~50 MB.`
  }
  return null
}

export function validateVisionImageFile(file: File): string | null {
  if (!file.type.startsWith('image/')) {
    const ext = file.name.split('.').pop()?.toLowerCase() ?? ''
    if (!['png', 'jpg', 'jpeg', 'webp', 'gif'].includes(ext)) {
      return 'Please upload a PNG, JPEG, WebP, or GIF image.'
    }
  }
  if (file.size > MAX_VISION_IMAGE_BYTES) {
    return `Image is too large (${Math.round(file.size / (1024 * 1024))} MB). Max ~20 MB.`
  }
  return null
}

export async function fileToRawBase64(file: File): Promise<string> {
  const buf = await file.arrayBuffer()
  const bytes = new Uint8Array(buf)
  let bin = ''
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]!)
  }
  return btoa(bin)
}

export function imageMimeFromFile(file: File): string {
  if (file.type && file.type.startsWith('image/')) {
    return file.type
  }
  const ext = file.name.split('.').pop()?.toLowerCase()
  switch (ext) {
    case 'png':
      return 'image/png'
    case 'gif':
      return 'image/gif'
    case 'webp':
      return 'image/webp'
    case 'jpg':
    case 'jpeg':
      return 'image/jpeg'
    default:
      return 'image/jpeg'
  }
}

export function audioMimeFromFile(file: File): string {
  if (file.type && file.type.startsWith('audio/')) {
    if (file.type === 'audio/wave' || file.type === 'audio/x-wav') {
      return 'audio/wav'
    }
    return file.type
  }
  const ext = file.name.split('.').pop()?.toLowerCase()
  switch (ext) {
    case 'mp3':
      return 'audio/mpeg'
    case 'm4a':
      return 'audio/mp4'
    case 'webm':
      return 'audio/webm'
    case 'ogg':
      return 'audio/ogg'
    case 'wav':
    default:
      return 'audio/wav'
  }
}

export function videoMimeFromFile(file: File): string {
  if (file.type && file.type.startsWith('video/')) {
    return file.type
  }
  const ext = file.name.split('.').pop()?.toLowerCase()
  switch (ext) {
    case 'webm':
      return 'video/webm'
    case 'mov':
      return 'video/quicktime'
    case 'mp4':
    default:
      return 'video/mp4'
  }
}

export function mediaMimeFromFile(file: File, kind: ChatMediaKind): string {
  if (kind === 'image') return imageMimeFromFile(file)
  if (kind === 'audio') return audioMimeFromFile(file)
  return videoMimeFromFile(file)
}

export function defaultPromptForMediaKind(kind: ChatMediaKind): string {
  if (kind === 'audio') return DEFAULT_AUDIO_PROMPT
  if (kind === 'video') return DEFAULT_VIDEO_PROMPT
  return DEFAULT_VISION_PROMPT
}

export async function readVisionImageFile(
  file: File,
): Promise<{ dataUrl: string; rawB64: string; mediaType: string }> {
  const mediaType = imageMimeFromFile(file)
  const rawB64 = await fileToRawBase64(file)
  return { dataUrl: `data:${mediaType};base64,${rawB64}`, rawB64, mediaType }
}

export async function readChatMediaFile(
  file: File,
  kind: ChatMediaKind,
): Promise<{ dataUrl: string; rawB64: string; mediaType: string }> {
  const mediaType = mediaMimeFromFile(file, kind)
  const rawB64 = await fileToRawBase64(file)
  return { dataUrl: `data:${mediaType};base64,${rawB64}`, rawB64, mediaType }
}

function extractTextFromOpenAIUserContent(content: unknown): string {
  if (typeof content === 'string' && content.trim()) {
    return content.trim()
  }
  if (Array.isArray(content)) {
    for (const part of content) {
      if (part && typeof part === 'object' && (part as { type?: string }).type === 'text') {
        const t = (part as { text?: string }).text
        if (typeof t === 'string' && t.trim()) {
          return t.trim()
        }
      }
    }
  }
  return DEFAULT_VISION_PROMPT
}

function extractTextFromAnthropicUserContent(content: unknown): string {
  if (typeof content === 'string' && content.trim()) {
    return content.trim()
  }
  if (Array.isArray(content)) {
    for (const part of content) {
      if (part && typeof part === 'object' && (part as { type?: string }).type === 'text') {
        const t = (part as { text?: string }).text
        if (typeof t === 'string' && t.trim()) {
          return t.trim()
        }
      }
    }
  }
  return DEFAULT_VISION_PROMPT
}

function findLastUserMessageIndex(messages: unknown[]): number {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i] as { role?: string }
    if (m?.role === 'user') {
      return i
    }
  }
  return -1
}

/** Embed a vision image into the last user message (OpenAI Chat shape). */
export function mergeImageIntoOpenAIChatBody(
  jsonText: string,
  dataUrl: string,
  prompt?: string,
): string {
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultOpenAIChatBody('gpt-5.4-mini', false)) as Record<string, unknown>
  }
  const messages = Array.isArray(o.messages) ? [...o.messages] : []
  const userIdx = findLastUserMessageIndex(messages)
  const text =
    prompt ??
    (userIdx >= 0
      ? extractTextFromOpenAIUserContent((messages[userIdx] as { content?: unknown }).content)
      : DEFAULT_VISION_PROMPT)
  const userMsg = {
    role: 'user',
    content: [
      { type: 'text', text },
      { type: 'image_url', image_url: { url: dataUrl } },
    ],
  }
  if (userIdx >= 0) {
    messages[userIdx] = userMsg
  } else {
    messages.push(userMsg)
  }
  o.messages = messages
  return JSON.stringify(o, null, 2)
}

/** Embed a vision image into the last user message (Anthropic Messages shape). */
export function mergeImageIntoAnthropicBody(
  jsonText: string,
  mediaType: string,
  rawB64: string,
  prompt?: string,
): string {
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultAnthropicMessagesBody(DEFAULT_ANTHROPIC_MODEL, false)) as Record<
      string,
      unknown
    >
  }
  const messages = Array.isArray(o.messages) ? [...o.messages] : []
  const userIdx = findLastUserMessageIndex(messages)
  const text =
    prompt ??
    (userIdx >= 0
      ? extractTextFromAnthropicUserContent((messages[userIdx] as { content?: unknown }).content)
      : DEFAULT_VISION_PROMPT)
  const userMsg = {
    role: 'user',
    content: [
      {
        type: 'image',
        source: { type: 'base64', media_type: mediaType, data: rawB64 },
      },
      { type: 'text', text },
    ],
  }
  if (userIdx >= 0) {
    messages[userIdx] = userMsg
  } else {
    messages.push(userMsg)
  }
  o.messages = messages
  return JSON.stringify(o, null, 2)
}

function extractTextFromGeminiUserParts(parts: unknown): string {
  if (!Array.isArray(parts)) {
    return DEFAULT_VISION_PROMPT
  }
  for (const part of parts) {
    if (part && typeof part === 'object' && typeof (part as { text?: unknown }).text === 'string') {
      const t = (part as { text: string }).text.trim()
      if (t) {
        return t
      }
    }
  }
  return DEFAULT_VISION_PROMPT
}

function findLastGeminiUserContentIndex(contents: unknown[]): number {
  for (let i = contents.length - 1; i >= 0; i--) {
    const c = contents[i] as { role?: string }
    if (!c?.role || c.role === 'user') {
      return i
    }
  }
  return -1
}

/** Embed a vision image into the last user turn (Gemini generateContent shape). */
export function mergeImageIntoGeminiBody(
  jsonText: string,
  mediaType: string,
  rawB64: string,
  prompt?: string,
): string {
  return mergeInlineDataIntoGeminiBody(jsonText, mediaType, rawB64, prompt ?? DEFAULT_VISION_PROMPT)
}

/** Embed inlineData (image/audio/video) into the last user turn (Gemini generateContent). */
export function mergeInlineDataIntoGeminiBody(
  jsonText: string,
  mediaType: string,
  rawB64: string,
  prompt?: string,
): string {
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultGeminiGenerateContentBody()) as Record<string, unknown>
  }
  const contents = Array.isArray(o.contents) ? [...o.contents] : []
  const userIdx = findLastGeminiUserContentIndex(contents)
  const text =
    prompt ??
    (userIdx >= 0
      ? extractTextFromGeminiUserParts((contents[userIdx] as { parts?: unknown }).parts)
      : DEFAULT_VISION_PROMPT)
  const userTurn = {
    role: 'user',
    parts: [{ inlineData: { mimeType: mediaType, data: rawB64 } }, { text }],
  }
  if (userIdx >= 0) {
    contents[userIdx] = userTurn
  } else {
    contents.push(userTurn)
  }
  o.contents = contents
  return JSON.stringify(o, null, 2)
}

function openaiAudioFormatFromMime(mediaType: string): string {
  const m = mediaType.toLowerCase()
  if (m.includes('mpeg') || m.includes('mp3')) return 'mp3'
  if (m.includes('mp4') || m.includes('m4a')) return 'mp4'
  if (m.includes('webm')) return 'webm'
  if (m.includes('ogg')) return 'ogg'
  return 'wav'
}

/** Embed audio/video/image into the last OpenAI chat user message. */
export function mergeMediaIntoOpenAIChatBody(
  jsonText: string,
  kind: ChatMediaKind,
  mediaType: string,
  rawB64: string,
  fileName?: string,
  prompt?: string,
): string {
  if (kind === 'image') {
    return mergeImageIntoOpenAIChatBody(jsonText, `data:${mediaType};base64,${rawB64}`, prompt)
  }
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultOpenAIChatBody('gpt-5.4-mini', false)) as Record<string, unknown>
  }
  const messages = Array.isArray(o.messages) ? [...o.messages] : []
  const userIdx = findLastUserMessageIndex(messages)
  const text =
    prompt ??
    (userIdx >= 0
      ? extractTextFromOpenAIUserContent((messages[userIdx] as { content?: unknown }).content)
      : defaultPromptForMediaKind(kind))
  const mediaPart =
    kind === 'audio'
      ? {
          type: 'input_audio',
          input_audio: {
            data: rawB64,
            format: openaiAudioFormatFromMime(mediaType),
          },
        }
      : {
          type: 'file',
          file: {
            filename: fileName || 'upload.mp4',
            file_data: `data:${mediaType};base64,${rawB64}`,
          },
        }
  const userMsg = {
    role: 'user',
    content: [{ type: 'text', text }, mediaPart],
  }
  if (userIdx >= 0) {
    messages[userIdx] = userMsg
  } else {
    messages.push(userMsg)
  }
  o.messages = messages
  return JSON.stringify(o, null, 2)
}

/** Embed audio/video/image into the last Anthropic Messages user message. */
export function mergeMediaIntoAnthropicBody(
  jsonText: string,
  kind: ChatMediaKind,
  mediaType: string,
  rawB64: string,
  prompt?: string,
): string {
  if (kind === 'image') {
    return mergeImageIntoAnthropicBody(jsonText, mediaType, rawB64, prompt)
  }
  let o: Record<string, unknown>
  try {
    o = JSON.parse(jsonText) as Record<string, unknown>
  } catch {
    o = JSON.parse(defaultAnthropicMessagesBody(DEFAULT_ANTHROPIC_MODEL, false)) as Record<
      string,
      unknown
    >
  }
  const messages = Array.isArray(o.messages) ? [...o.messages] : []
  const userIdx = findLastUserMessageIndex(messages)
  const text =
    prompt ??
    (userIdx >= 0
      ? extractTextFromAnthropicUserContent((messages[userIdx] as { content?: unknown }).content)
      : defaultPromptForMediaKind(kind))
  // Document-shaped base64 block for non-image chat inputs (catalog-driven testing).
  const mediaPart = {
    type: 'document',
    source: { type: 'base64', media_type: mediaType, data: rawB64 },
  }
  const userMsg = {
    role: 'user',
    content: [mediaPart, { type: 'text', text }],
  }
  if (userIdx >= 0) {
    messages[userIdx] = userMsg
  } else {
    messages.push(userMsg)
  }
  o.messages = messages
  return JSON.stringify(o, null, 2)
}
