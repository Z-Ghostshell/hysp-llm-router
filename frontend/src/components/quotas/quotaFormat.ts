import type { QuotaState } from '../../api/client'

/** Above this share of the effective limit a quota is about to throttle. */
export const QUOTA_WARN_UTILIZATION = 0.8

export const QUOTA_CHART_COLORS = {
  peak: '#a78bfa',
  limit: '#f472b6',
  /** Cyan for our own traffic, amber for the rest of the fleet's. */
  local: '#22d3ee',
  peer: '#fbbf24',
  effectiveLimit: '#94a3b8',
}

export function utilizationTone(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio <= 0) return 'text-slate-500'
  if (ratio >= 1) return 'text-rose-300'
  if (ratio >= QUOTA_WARN_UTILIZATION) return 'text-amber-300'
  return 'text-slate-300'
}

export function utilizationBarTone(ratio: number): string {
  if (ratio >= 1) return 'bg-rose-400/80'
  if (ratio >= QUOTA_WARN_UTILIZATION) return 'bg-amber-400/80'
  return 'bg-cyan-400/70'
}

/** Sorts by the utilization that will throttle first, unlimited quotas last. */
export function sortQuotasByPressure(quotas: QuotaState[]): QuotaState[] {
  return [...quotas].sort((a, b) => {
    if (b.utilization !== a.utilization) return b.utilization - a.utilization
    const aTraffic = a.rpm_in_window + a.tpm_in_window
    const bTraffic = b.rpm_in_window + b.tpm_in_window
    if (bTraffic !== aTraffic) return bTraffic - aTraffic
    return a.quota_key.localeCompare(b.quota_key)
  })
}

/**
 * The window attributed per instance, newest data first by size. Uses the
 * fleet-scope breakdown when the snapshot carries one and falls back to the
 * local view's peer map, so the table renders the same either way.
 */
export function instanceBreakdown(
  q: QuotaState,
  localInstanceID: string,
): { id: string; rpm: number; tpm: number; isLocal: boolean }[] {
  const rows = q.by_instance
    ? Object.entries(q.by_instance).map(([id, u]) => ({
        id,
        rpm: u.rpm,
        tpm: u.tpm,
        isLocal: id === localInstanceID,
      }))
    : [
        {
          id: localInstanceID || 'this instance',
          rpm: q.local_rpm_in_window,
          tpm: q.local_tpm_in_window,
          isLocal: true,
        },
        ...Object.entries(q.peers ?? {}).map(([id, u]) => ({
          id,
          rpm: u.rpm,
          tpm: u.tpm,
          isLocal: false,
        })),
      ]
  return rows.sort((a, b) => {
    if (a.isLocal !== b.isLocal) return a.isLocal ? -1 : 1
    return b.rpm + b.tpm - (a.rpm + a.tpm)
  })
}

/** Free-text match over the quota key and the routing rows sharing it. */
export function quotaMatchesFilter(q: QuotaState, filter: string): boolean {
  const needle = filter.trim().toLowerCase()
  if (!needle) return true
  if (q.quota_key.toLowerCase().includes(needle)) return true
  return q.members.some(
    (m) =>
      m.model.toLowerCase().includes(needle) ||
      m.provider.toLowerCase().includes(needle) ||
      (m.kind ?? '').toLowerCase().includes(needle),
  )
}
