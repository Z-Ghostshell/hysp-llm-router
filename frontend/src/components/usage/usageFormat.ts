import type { UsageGroupBy, UsageModality, UsageRecord } from '../../api/client'

/** Matches `accounts.LegacyAccountID` in hysp-llm-router. */
export const LEGACY_USAGE_ACCOUNT_ID = 'legacy'

export type ApiKeyLabels = Map<number, string>

export type UsageAccountDisplay = {
  primary: string
  secondary?: string
  kind: 'legacy' | 'account' | 'unknown'
}

export function buildApiKeyLabelMap(keys: { id: number; label?: string | null }[]): ApiKeyLabels {
  const map: ApiKeyLabels = new Map()
  for (const key of keys) {
    const label = key.label?.trim()
    if (label) {
      map.set(key.id, label)
    }
  }
  return map
}

export function formatApiKeyId(id: number, keyLabels?: ApiKeyLabels): string {
  const label = keyLabels?.get(id)
  if (label) return label
  return `Key #${id}`
}

export function formatUsageBreakdownKey(
  row: { key: string },
  groupBy: UsageGroupBy,
  keyLabels?: ApiKeyLabels,
): string {
  if (groupBy !== 'api_key_id') {
    return row.key
  }
  const id = Number.parseInt(row.key, 10)
  if (!Number.isFinite(id) || id <= 0) {
    return row.key
  }
  return formatApiKeyId(id, keyLabels)
}

export function formatUsageAccount(
  record: Pick<UsageRecord, 'account_id' | 'api_key_id'>,
  keyLabels?: ApiKeyLabels,
): UsageAccountDisplay {
  const accountId = record.account_id?.trim() ?? ''
  const keyId = record.api_key_id

  if (accountId === LEGACY_USAGE_ACCOUNT_ID) {
    return { primary: 'Legacy API key', kind: 'legacy' }
  }
  if (accountId) {
    const keyLabel = keyId != null && keyId > 0 ? keyLabels?.get(keyId) : undefined
    return {
      primary: accountId,
      secondary:
        keyLabel ?? (keyId != null && keyId > 0 ? formatApiKeyId(keyId, keyLabels) : undefined),
      kind: 'account',
    }
  }
  if (keyId != null && keyId > 0) {
    return { primary: formatApiKeyId(keyId, keyLabels), kind: 'account' }
  }
  return { primary: '—', kind: 'unknown' }
}

/** Compact number formatting for token counts. */
export function formatTokenCount(n: number): string {
  if (!Number.isFinite(n)) return '—'
  const abs = Math.abs(n)
  if (abs >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(1)}B`
  if (abs >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (abs >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return String(Math.round(n))
}

export function formatPercent(ratio: number): string {
  if (!Number.isFinite(ratio)) return '—'
  return `${(ratio * 100).toFixed(1)}%`
}

export function formatMs(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms)) return '—'
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`
  return `${Math.round(ms)}ms`
}

/** Queue / run / end-to-end durations that are often minutes, not milliseconds. */
export function formatDurationMs(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)}ms`
  const totalSec = Math.round(ms / 1000)
  if (totalSec < 60) return `${(ms / 1000).toFixed(1)}s`
  const hours = Math.floor(totalSec / 3600)
  const minutes = Math.floor((totalSec % 3600) / 60)
  const seconds = totalSec % 60
  if (hours > 0) return seconds > 0 ? `${hours}h ${minutes}m ${seconds}s` : `${hours}h ${minutes}m`
  return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`
}

export function formatDateTime(iso: string): string {
  try {
    return new Date(iso).toLocaleString()
  } catch {
    return iso
  }
}

export const USAGE_CHART_COLORS = {
  input: '#22d3ee',
  output: '#a78bfa',
  cache: '#34d399',
  requests: '#f472b6',
  pie: ['#22d3ee', '#a78bfa', '#34d399', '#fbbf24', '#f472b6', '#fb7185', '#60a5fa', '#c084fc'],
}

export type UsageRangePreset = '1h' | '24h' | '7d' | '30d' | 'custom'

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

/** Value for `<input type="date" />` (local calendar day). */
export function toDateInputValue(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

/** Default custom range: last 7 local calendar days inclusive. */
export function defaultCustomDateRange(): { from: string; to: string } {
  const to = new Date()
  const from = new Date(to)
  from.setDate(from.getDate() - 6)
  return { from: toDateInputValue(from), to: toDateInputValue(to) }
}

/**
 * Convert YYYY-MM-DD (local) to RFC3339 query bounds.
 * `to` is exclusive start-of-next-day so the selected end date is fully included
 * (`created_at < to` on the backend).
 */
export function customDateRangeToQuery(
  fromDate: string,
  toDate: string,
): { from: string; to: string } {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(fromDate) || !/^\d{4}-\d{2}-\d{2}$/.test(toDate)) {
    throw new Error('custom range requires from/to dates')
  }
  const from = new Date(`${fromDate}T00:00:00`)
  const toExclusive = new Date(`${toDate}T00:00:00`)
  toExclusive.setDate(toExclusive.getDate() + 1)
  if (Number.isNaN(from.getTime()) || Number.isNaN(toExclusive.getTime())) {
    throw new Error('invalid custom date')
  }
  if (!(from < toExclusive)) {
    throw new Error('from must be on or before to')
  }
  const maxMs = 90 * 24 * 60 * 60 * 1000
  if (toExclusive.getTime() - from.getTime() > maxMs) {
    throw new Error('range exceeds maximum of 90 days')
  }
  return { from: from.toISOString(), to: toExclusive.toISOString() }
}

export function rangePresetToQuery(preset: Exclude<UsageRangePreset, 'custom'>): {
  from: string
  to: string
} {
  return { from: `now-${preset}`, to: 'now' }
}

export function usageQueryFromFilters(
  preset: UsageRangePreset,
  groupBy: UsageGroupBy,
  modality: UsageModality,
  endpoint: string,
  provider: string,
  accountId?: string,
  customFrom?: string,
  customTo?: string,
) {
  const range =
    preset === 'custom'
      ? customDateRangeToQuery(customFrom ?? '', customTo ?? '')
      : rangePresetToQuery(preset)
  return {
    from: range.from,
    to: range.to,
    modality,
    group_by: groupBy,
    endpoint: endpoint || undefined,
    provider_id: provider || undefined,
    account_id: accountId?.trim() || undefined,
  }
}

export function primaryUnitLabel(modality: UsageModality): string {
  switch (modality) {
    case 'tts':
      return 'Characters'
    case 'image':
      return 'Images'
    case 'video':
      return 'Videos'
    default:
      return 'Units'
  }
}

export function secondaryUnitLabel(modality: UsageModality): string | null {
  switch (modality) {
    case 'tts':
      return 'Audio bytes'
    case 'video':
      return 'Video seconds'
    default:
      return null
  }
}
