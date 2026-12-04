import type { UsageRangePreset } from '../usage/usageFormat'
import { rangePresetToQuery } from '../usage/usageFormat'

export function formatBodyBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '—'
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MiB`
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KiB`
  return `${n} B`
}

/** Decode base64 body for display; returns text or a binary summary. */
export function decodeDebugBody(base64?: string): { text: string; binary: boolean } {
  if (!base64) {
    return { text: '(empty)', binary: false }
  }
  try {
    const binary = atob(base64)
    const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0))
    try {
      const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
      return { text, binary: false }
    } catch {
      const preview = Array.from(bytes.slice(0, 64))
        .map((b) => b.toString(16).padStart(2, '0'))
        .join(' ')
      const suffix =
        bytes.length > 64
          ? ` … (${bytes.length} bytes total, binary)`
          : ` (${bytes.length} bytes, binary)`
      return { text: preview + suffix, binary: true }
    }
  } catch {
    return { text: '(failed to decode body)', binary: true }
  }
}

export function debugQueryFromFilters(
  preset: Exclude<UsageRangePreset, 'custom'>,
  endpoint: string,
  provider: string,
  accountId: string,
  requestId: string,
) {
  const range = rangePresetToQuery(preset)
  return {
    from: range.from,
    to: range.to,
    endpoint: endpoint || undefined,
    provider_id: provider || undefined,
    account_id: accountId || undefined,
    request_id: requestId || undefined,
  }
}
