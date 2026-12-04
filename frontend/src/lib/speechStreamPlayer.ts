/**
 * Live playback for streamed /v1/audio/speech bodies: PCM via Web Audio (gapless queue),
 * optional MediaSource append for MSE-friendly MIME types, or none (buffer-only).
 */

export const OPENAI_TTS_PCM_SAMPLE_RATE_HZ = 24000

export type SpeechLiveKind = 'pcm' | 'mse' | 'none'

export function responseFormatFromPayload(payload: object): string {
  const rf = (payload as { response_format?: unknown }).response_format
  return typeof rf === 'string' ? rf.trim().toLowerCase() : ''
}

/** Raw little-endian PCM16 mono → WAV for final &lt;audio&gt; preview. */
export function pcm16MonoLeToWavBlob(pcm: Uint8Array, sampleRateHz: number): Blob {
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

/**
 * Whether to treat the stream as raw PCM16 mono LE at OPENAI_TTS_PCM_SAMPLE_RATE_HZ.
 * `contentTypeLower` may be empty before the response arrives (then only response_format is used).
 */
export function wantsPcmLivePlayback(payload: object, contentTypeLower: string): boolean {
  const rf = responseFormatFromPayload(payload)
  const ct = contentTypeLower
  if (ct.includes('audio/pcm')) return true
  if (rf !== 'pcm') return false
  if (!ct) return true
  if (ct.includes('audio/mpeg') || ct.includes('audio/mp3')) return false
  if (
    ct.includes('audio/ogg') ||
    ct.includes('audio/webm') ||
    ct.includes('audio/flac') ||
    ct.includes('audio/aac')
  )
    return false
  return true
}

export function mseMimeForContentType(contentTypeLower: string): string | null {
  if (typeof MediaSource === 'undefined' || typeof MediaSource.isTypeSupported !== 'function') {
    return null
  }
  const ct = contentTypeLower.split(';')[0]?.trim() ?? ''
  const candidates: string[] = []
  if (ct === 'audio/mp4' || ct === 'audio/m4a') {
    candidates.push('audio/mp4; codecs="mp4a.40.2"')
  }
  if (ct === 'audio/ogg') {
    candidates.push('audio/ogg; codecs=opus')
  }
  if (ct === 'audio/webm') {
    candidates.push('audio/webm; codecs=opus')
  }
  if (ct === 'audio/mpeg' || ct === 'audio/mp3') {
    candidates.push('audio/mpeg')
  }
  for (const c of candidates) {
    if (MediaSource.isTypeSupported(c)) {
      return c
    }
  }
  return null
}

function s16leToF32(u8: Uint8Array): Float32Array {
  const n = Math.floor(u8.byteLength / 2)
  const f32 = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    const lo = u8[i * 2]!
    const hi = u8[i * 2 + 1]!
    let v = lo | (hi << 8)
    if (v & 0x8000) v -= 0x10000
    f32[i] = v / 0x8000
  }
  return f32
}

export class PcmLivePlayer {
  private ctx: AudioContext | null = null
  private nextPlayTime = 0
  private carry = new Uint8Array(0)
  private readonly sampleRate: number

  constructor(sampleRateHz: number) {
    this.sampleRate = sampleRateHz
  }

  /** Synchronous user-gesture path: create context and resume before any await. */
  armFromUserGesture(): void {
    if (typeof AudioContext === 'undefined') {
      return
    }
    if (!this.ctx) {
      this.ctx = new AudioContext({ sampleRate: this.sampleRate })
    }
    if (this.ctx.state === 'suspended') {
      void this.ctx.resume()
    }
  }

  pushDelta(chunk: Uint8Array): void {
    const ctx = this.ctx
    if (!ctx || chunk.byteLength === 0) return

    let merged: Uint8Array
    if (this.carry.byteLength === 0) {
      merged = chunk
    } else {
      merged = new Uint8Array(this.carry.byteLength + chunk.byteLength)
      merged.set(this.carry, 0)
      merged.set(chunk, this.carry.byteLength)
      this.carry = new Uint8Array(0)
    }

    const pairBytes = merged.byteLength - (merged.byteLength % 2)
    if (pairBytes === 0) {
      this.carry = new Uint8Array(merged)
      return
    }
    const pcmU8 = new Uint8Array(merged.subarray(0, pairBytes))
    if (merged.byteLength > pairBytes) {
      this.carry = new Uint8Array(merged.subarray(pairBytes))
    } else {
      this.carry = new Uint8Array(0)
    }

    const f32 = s16leToF32(pcmU8)
    if (f32.length === 0) return

    const ab = ctx.createBuffer(1, f32.length, this.sampleRate)
    ab.copyToChannel(new Float32Array(f32), 0, 0)
    const src = ctx.createBufferSource()
    src.buffer = ab
    src.connect(ctx.destination)
    const startAt = Math.max(this.nextPlayTime, ctx.currentTime)
    src.start(startAt)
    this.nextPlayTime = startAt + ab.duration
  }

  async finish(): Promise<void> {
    const ctx = this.ctx
    if (!ctx || this.nextPlayTime <= 0) return
    const waitMs = Math.max(0, Math.ceil((this.nextPlayTime - ctx.currentTime) * 1000)) + 120
    await new Promise((r) => setTimeout(r, waitMs))
  }

  dispose(): void {
    const c = this.ctx
    this.ctx = null
    this.nextPlayTime = 0
    this.carry = new Uint8Array(0)
    if (c) {
      void c.close().catch(() => undefined)
    }
  }
}

export class MseLivePlayer {
  private mediaSource: MediaSource | null = null
  private sourceBuffer: SourceBuffer | null = null
  private objectUrl: string | null = null
  private readonly mime: string
  private readonly setUrl: (url: string | null) => void
  private queue: Uint8Array[] = []

  constructor(mime: string, setUrl: (url: string | null) => void) {
    this.mime = mime
    this.setUrl = setUrl
  }

  async start(): Promise<void> {
    if (typeof MediaSource === 'undefined') {
      return
    }
    const ms = new MediaSource()
    this.mediaSource = ms
    const url = URL.createObjectURL(ms)
    this.objectUrl = url
    this.setUrl(url)

    await new Promise<void>((resolve, reject) => {
      const onError = () => {
        ms.removeEventListener('sourceopen', onOpen)
        reject(new Error('MediaSource error'))
      }
      const onOpen = () => {
        ms.removeEventListener('sourceopen', onOpen)
        ms.removeEventListener('error', onError)
        try {
          const sb = ms.addSourceBuffer(this.mime)
          this.sourceBuffer = sb
          sb.addEventListener('updateend', () => this.drainQueue())
          resolve()
        } catch (e) {
          reject(e instanceof Error ? e : new Error(String(e)))
        }
      }
      ms.addEventListener('sourceopen', onOpen, { once: true })
      ms.addEventListener('error', onError, { once: true })
    })
  }

  private drainQueue(): void {
    const sb = this.sourceBuffer
    const ms = this.mediaSource
    if (!sb || !ms || ms.readyState !== 'open') {
      return
    }
    if (sb.updating) {
      return
    }
    const next = this.queue.shift()
    if (!next) {
      return
    }
    try {
      const copy = new Uint8Array(next.byteLength)
      copy.set(next)
      const ab = copy.buffer.slice(
        copy.byteOffset,
        copy.byteOffset + copy.byteLength,
      ) as ArrayBuffer
      sb.appendBuffer(ab)
    } catch {
      /* ignore append errors */
    }
  }

  pushDelta(chunk: Uint8Array): void {
    if (chunk.byteLength === 0) return
    this.queue.push(chunk)
    const sb = this.sourceBuffer
    if (sb && !sb.updating) {
      this.drainQueue()
    }
  }

  async finish(): Promise<void> {
    const sb = this.sourceBuffer
    const ms = this.mediaSource
    if (!sb || !ms || ms.readyState !== 'open') {
      return
    }
    await new Promise<void>((resolve) => {
      const tryEnd = () => {
        if (sb.updating || this.queue.length > 0) {
          setTimeout(tryEnd, 40)
          return
        }
        try {
          ms.endOfStream()
        } catch {
          /* ignore */
        }
        resolve()
      }
      tryEnd()
    })
  }

  dispose(): void {
    this.queue = []
    this.sourceBuffer = null
    const ms = this.mediaSource
    this.mediaSource = null
    if (ms && ms.readyState === 'open') {
      try {
        ms.endOfStream()
      } catch {
        /* ignore */
      }
    }
    if (this.objectUrl) {
      URL.revokeObjectURL(this.objectUrl)
      this.objectUrl = null
    }
    this.setUrl(null)
  }
}

export interface SpeechLivePlayback {
  readonly kind: SpeechLiveKind
  armBeforeFetch(): void
  pushDelta(chunk: Uint8Array): void
  finish(): Promise<void>
  dispose(): void
}

class NoneLivePlayback implements SpeechLivePlayback {
  readonly kind: SpeechLiveKind = 'none'
  armBeforeFetch(): void {}
  pushDelta(_chunk: Uint8Array): void {}
  async finish(): Promise<void> {}
  dispose(): void {}
}

class PcmLivePlayback implements SpeechLivePlayback {
  readonly kind: SpeechLiveKind = 'pcm'
  constructor(private readonly pcm: PcmLivePlayer) {}

  armBeforeFetch(): void {
    this.pcm.armFromUserGesture()
  }

  pushDelta(chunk: Uint8Array): void {
    this.pcm.pushDelta(chunk)
  }

  finish(): Promise<void> {
    return this.pcm.finish()
  }

  dispose(): void {
    this.pcm.dispose()
  }
}

class MseLivePlayback implements SpeechLivePlayback {
  readonly kind: SpeechLiveKind = 'mse'
  constructor(private readonly mse: MseLivePlayer) {}

  armBeforeFetch(): void {}

  pushDelta(chunk: Uint8Array): void {
    this.mse.pushDelta(chunk)
  }

  finish(): Promise<void> {
    return this.mse.finish()
  }

  dispose(): void {
    this.mse.dispose()
  }
}

/** Build live playback after response headers (and optional early PCM player from before fetch). */
export async function attachSpeechLivePlayback(opts: {
  payload: object
  contentTypeHeader: string
  pcmEarly: PcmLivePlayer | null
  setLiveMseUrl: (url: string | null) => void
}): Promise<SpeechLivePlayback> {
  const ctLower = (opts.contentTypeHeader || '').toLowerCase()

  if (opts.pcmEarly && wantsPcmLivePlayback(opts.payload, ctLower)) {
    return new PcmLivePlayback(opts.pcmEarly)
  }
  if (opts.pcmEarly) {
    opts.pcmEarly.dispose()
  }

  const mime = mseMimeForContentType(ctLower)
  if (mime) {
    const m = new MseLivePlayer(mime, opts.setLiveMseUrl)
    try {
      await m.start()
      return new MseLivePlayback(m)
    } catch {
      m.dispose()
      return new NoneLivePlayback()
    }
  }

  return new NoneLivePlayback()
}
