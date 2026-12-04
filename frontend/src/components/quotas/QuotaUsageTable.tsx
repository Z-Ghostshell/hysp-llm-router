import { ChevronDown, ChevronRight, ZapOff } from 'lucide-react'
import { Fragment, useState } from 'react'
import type { QuotaState } from '../../api/client'
import { formatPercent, formatTokenCount } from '../usage/usageFormat'
import { instanceBreakdown, utilizationBarTone, utilizationTone } from './quotaFormat'

type Props = {
  quotas: QuotaState[]
  selected: string | null
  onSelect: (quotaKey: string) => void
  /** Names the local instance so the breakdown can label its own row. */
  instanceID: string
}

/**
 * Usage against a limit, with this instance's share stacked under the rest of
 * the fleet's. The vendor allowance is the full width; the effective ceiling
 * (allowance minus the cross-instance headroom) is a tick inside it.
 */
function UtilizationBar({
  local,
  peer,
  limit,
  effectiveLimit,
}: {
  local: number
  peer: number
  limit: number
  effectiveLimit: number
}) {
  if (limit <= 0) {
    return <div className="h-1.5 rounded-full bg-slate-800" title="No limit configured" />
  }
  const pct = (n: number) => Math.min(100, Math.max(0, (n / limit) * 100))
  const localWidth = pct(local)
  const peerWidth = Math.min(100 - localWidth, pct(peer))
  const overall = (local + peer) / limit
  const tick = effectiveLimit > 0 && effectiveLimit < limit ? pct(effectiveLimit) : null
  return (
    <div className="relative h-1.5 overflow-hidden rounded-full bg-slate-800">
      <div className="flex h-full">
        <div className={utilizationBarTone(overall)} style={{ width: `${localWidth}%` }} />
        {peerWidth > 0 ? (
          <div className="bg-amber-400/45" style={{ width: `${peerWidth}%` }} />
        ) : null}
      </div>
      {tick !== null ? (
        <div
          className="absolute inset-y-0 w-px bg-slate-400/70"
          style={{ left: `${tick}%` }}
          title={`Admission stops at ${effectiveLimit.toLocaleString()} while quotas are shared`}
        />
      ) : null}
    </div>
  )
}

function WindowCell({
  used,
  local,
  peer,
  limit,
  effectiveLimit,
  ratio,
  compact,
}: {
  used: number
  local: number
  peer: number
  limit: number
  effectiveLimit: number
  ratio: number
  compact?: boolean
}) {
  const fmt = compact ? formatTokenCount : (n: number) => n.toLocaleString()
  return (
    <div className="min-w-28 space-y-1">
      <div className="flex items-baseline justify-between gap-2 font-mono text-xs">
        <span className={utilizationTone(ratio)}>{fmt(used)}</span>
        <span className="text-slate-500">/ {limit > 0 ? fmt(limit) : '∞'}</span>
      </div>
      <UtilizationBar local={local} peer={peer} limit={limit} effectiveLimit={effectiveLimit} />
      {limit > 0 ? (
        <div className="flex items-baseline justify-between gap-2">
          <span className={`text-[10px] ${utilizationTone(ratio)}`}>{formatPercent(ratio)}</span>
          {peer > 0 ? (
            <span className="text-[10px] text-amber-300/80" title="Reported by other instances">
              {fmt(peer)} elsewhere
            </span>
          ) : null}
        </div>
      ) : (
        <div className="text-[10px] text-slate-600">unlimited</div>
      )}
    </div>
  )
}

/** Who spent this window. Only shown once more than one instance is involved. */
function InstanceBreakdown({ quota, instanceID }: { quota: QuotaState; instanceID: string }) {
  const rows = instanceBreakdown(quota, instanceID)
  if (rows.length < 2) return null
  return (
    <div>
      <div className="mb-1.5 text-[10px] uppercase tracking-wider text-slate-600">
        Window by instance
      </div>
      <div className="flex flex-wrap gap-2">
        {rows.map((r) => (
          <span
            key={r.id}
            className={`rounded-md border px-2 py-1 font-mono text-[11px] ${
              r.isLocal
                ? 'border-cyan-500/30 text-cyan-200'
                : 'border-amber-500/30 text-amber-200/90'
            }`}
          >
            {r.id}
            {r.isLocal ? <span className="text-slate-500"> (this)</span> : null}
            <span className="text-slate-500">
              {' '}
              · {r.rpm.toLocaleString()} rpm · {formatTokenCount(r.tpm)} tpm
            </span>
          </span>
        ))}
      </div>
    </div>
  )
}

export default function QuotaUsageTable({ quotas, selected, onSelect, instanceID }: Props) {
  const [expanded, setExpanded] = useState<Set<string>>(new Set())

  const toggle = (key: string) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  if (quotas.length === 0) {
    return (
      <div className="flex h-32 items-center justify-center rounded-xl border border-cyan-500/15 bg-slate-900/50 text-sm text-slate-500">
        No quotas match this filter
      </div>
    )
  }

  return (
    <div className="overflow-x-auto rounded-xl border border-cyan-500/15 bg-slate-900/50">
      <table className="w-full min-w-[62rem] text-left text-sm">
        <thead className="border-b border-cyan-500/10 text-[11px] uppercase tracking-wider text-slate-500">
          <tr>
            <th className="px-3 py-2 font-medium">Quota</th>
            <th className="px-3 py-2 font-medium">RPM</th>
            <th className="px-3 py-2 font-medium">TPM</th>
            <th className="px-3 py-2 font-medium">In flight</th>
            <th className="px-3 py-2 font-medium">Queue</th>
            <th className="px-3 py-2 font-medium">Throttled</th>
            <th className="px-3 py-2 font-medium">Rejected</th>
            <th className="px-3 py-2 font-medium">Breaker</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-800/70">
          {quotas.map((q) => {
            const isOpen = expanded.has(q.quota_key)
            const isSelected = selected === q.quota_key
            return (
              <Fragment key={q.quota_key}>
                <tr
                  className={`cursor-pointer align-top transition-colors ${
                    isSelected ? 'bg-cyan-950/30' : 'hover:bg-slate-900/80'
                  }`}
                  onClick={() => onSelect(q.quota_key)}
                >
                  <td className="px-3 py-2">
                    <div className="flex items-start gap-1.5">
                      <button
                        type="button"
                        aria-label={isOpen ? 'Collapse members' : 'Expand members'}
                        onClick={(e) => {
                          e.stopPropagation()
                          toggle(q.quota_key)
                        }}
                        className="mt-0.5 text-slate-500 hover:text-cyan-300"
                      >
                        {isOpen ? (
                          <ChevronDown className="h-3.5 w-3.5" />
                        ) : (
                          <ChevronRight className="h-3.5 w-3.5" />
                        )}
                      </button>
                      <div className="min-w-0">
                        <div className="truncate font-mono text-xs text-slate-200">
                          {q.quota_key}
                        </div>
                        <div className="mt-0.5 text-[11px] text-slate-500">
                          {q.members.length} row{q.members.length === 1 ? '' : 's'}
                          {q.max_concurrency > 0
                            ? ` · max ${q.max_concurrency} concurrent`
                            : ' · unlimited concurrency'}
                        </div>
                      </div>
                    </div>
                  </td>
                  <td className="px-3 py-2">
                    <WindowCell
                      used={q.rpm_in_window}
                      local={q.local_rpm_in_window}
                      peer={q.peer_rpm_in_window}
                      limit={q.max_rpm}
                      effectiveLimit={q.effective_max_rpm}
                      ratio={q.rpm_utilization}
                    />
                  </td>
                  <td className="px-3 py-2">
                    <WindowCell
                      used={q.tpm_in_window}
                      local={q.local_tpm_in_window}
                      peer={q.peer_tpm_in_window}
                      limit={q.max_tpm}
                      effectiveLimit={q.effective_max_tpm}
                      ratio={q.tpm_utilization}
                      compact
                    />
                  </td>
                  <td className="px-3 py-2 font-mono text-xs text-slate-300">
                    {q.active}
                    {q.max_concurrency > 0 ? (
                      <span className="text-slate-500"> / {q.max_concurrency}</span>
                    ) : null}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs">
                    <span className={q.waiting > 0 ? 'text-amber-300' : 'text-slate-300'}>
                      {q.waiting}
                    </span>
                    <span className="text-slate-500">
                      {' '}
                      / {q.queue_capacity > 0 ? q.queue_capacity : '∞'}
                    </span>
                    {q.eta_seconds > 0 ? (
                      <div className="text-[10px] text-amber-300/80">
                        ETA {q.eta_seconds.toFixed(1)}s
                      </div>
                    ) : null}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs text-slate-400">
                    <div>rpm {q.rpm_throttled_total.toLocaleString()}</div>
                    <div>tpm {q.tpm_throttled_total.toLocaleString()}</div>
                  </td>
                  <td className="px-3 py-2 font-mono text-xs">
                    <span className={q.rejected_total > 0 ? 'text-rose-300' : 'text-slate-500'}>
                      {q.rejected_total.toLocaleString()}
                    </span>
                    {q.queue_abandoned_total > 0 ? (
                      <div className="text-[10px] text-slate-500">
                        {q.queue_abandoned_total.toLocaleString()} abandoned
                      </div>
                    ) : null}
                  </td>
                  <td className="px-3 py-2 text-xs">
                    {q.breaker_open ? (
                      <span className="inline-flex items-center gap-1 text-rose-300">
                        <ZapOff className="h-3.5 w-3.5" /> open
                      </span>
                    ) : (
                      <span className="text-slate-500">closed</span>
                    )}
                    {q.breaker_trips_total > 0 ? (
                      <div className="font-mono text-[10px] text-slate-500">
                        {q.breaker_trips_total.toLocaleString()} trips
                      </div>
                    ) : null}
                  </td>
                </tr>
                {isOpen ? (
                  <tr className="bg-slate-950/50">
                    <td colSpan={8} className="space-y-3 px-3 py-2">
                      <div>
                        <div className="mb-1.5 text-[10px] uppercase tracking-wider text-slate-600">
                          Routing rows on this quota
                        </div>
                        <div className="flex flex-wrap gap-2">
                          {q.members.map((m) => (
                            <span
                              key={`${m.section}/${m.model}/${m.provider}/${m.kind ?? ''}`}
                              className="rounded-md border border-slate-700 px-2 py-1 font-mono text-[11px] text-slate-300"
                            >
                              {m.model}
                              <span className="text-slate-500"> · {m.provider}</span>
                              {m.kind ? <span className="text-slate-600"> · {m.kind}</span> : null}
                            </span>
                          ))}
                        </div>
                      </div>
                      <InstanceBreakdown quota={q} instanceID={instanceID} />
                    </td>
                  </tr>
                ) : null}
              </Fragment>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
