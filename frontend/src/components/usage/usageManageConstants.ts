import type { UsageRangePreset } from './usageFormat'
import type { UsageModality } from '../../api/client'

export const USAGE_RANGE_PRESETS: { value: UsageRangePreset; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
  { value: '30d', label: '30d' },
  { value: 'custom', label: 'Custom' },
]

export const USAGE_MODALITY_TABS: { value: UsageModality; label: string }[] = [
  { value: 'lm', label: 'LM' },
  { value: 'tts', label: 'TTS' },
  { value: 'image', label: 'Image generation' },
  { value: 'video', label: 'Video generation' },
]

export const USAGE_ENDPOINT_OPTIONS_BY_MODALITY: Record<
  UsageModality,
  { value: string; label: string }[]
> = {
  lm: [
    { value: '', label: 'All endpoints' },
    { value: 'chat', label: 'chat' },
    { value: 'responses', label: 'responses' },
    { value: 'messages', label: 'messages' },
  ],
  tts: [
    { value: '', label: 'All endpoints' },
    { value: 'audio_speech', label: 'audio_speech' },
  ],
  image: [
    { value: '', label: 'All endpoints' },
    { value: 'images', label: 'images' },
    { value: 'images_edits', label: 'images_edits' },
  ],
  video: [
    { value: '', label: 'All endpoints' },
    { value: 'videos', label: 'videos' },
  ],
}

export const USAGE_ENDPOINT_OPTIONS = USAGE_ENDPOINT_OPTIONS_BY_MODALITY.lm

export type UsageManageRangeMode = 'custom' | '1d' | '7d' | '30d' | 'all'

export const USAGE_MANAGE_RANGE_SHORTCUTS: {
  value: Exclude<UsageManageRangeMode, 'custom'>
  label: string
}[] = [
  { value: '1d', label: '1d' },
  { value: '7d', label: '7d' },
  { value: '30d', label: '30d' },
  { value: 'all', label: 'All' },
]

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

/** Value for `<input type="datetime-local" />`. */
export function toDateTimeLocalValue(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function daysAgoDateTimeLocal(days: number): { from: string; to: string } {
  const to = new Date()
  const from = new Date(to.getTime() - days * 24 * 60 * 60 * 1000)
  return { from: toDateTimeLocalValue(from), to: toDateTimeLocalValue(to) }
}

export function dateTimeLocalToRFC3339(local: string): string {
  if (!local) return ''
  return new Date(local).toISOString()
}
