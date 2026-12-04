import { useState } from 'react'
import {
  Area,
  CartesianGrid,
  ComposedChart,
  Legend,
  Line,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type { QuotaTimeseriesPoint } from '../../api/client'
import { formatDateTime, formatTokenCount } from '../usage/usageFormat'
import { QUOTA_CHART_COLORS } from './quotaFormat'

type Metric = 'rpm' | 'tpm'

type Props = {
  quotaKey: string
  bucket: string
  points: QuotaTimeseriesPoint[]
}

const METRICS: { value: Metric; label: string }[] = [
  { value: 'rpm', label: 'Requests / window' },
  { value: 'tpm', label: 'Tokens / window' },
]

type ChartRow = {
  label: string
  local: number
  peer: number
  peak: number
  limit: number
  effectiveLimit: number
}

export default function QuotaTrendChart({ quotaKey, bucket, points }: Props) {
  const [metric, setMetric] = useState<Metric>('rpm')

  const data: ChartRow[] = points.map((p) => {
    const rpm = metric === 'rpm'
    const total = rpm ? p.rpm_in_window_avg : p.tpm_in_window_avg
    const peer = rpm ? p.peer_rpm_in_window_avg : p.peer_tpm_in_window_avg
    const local = rpm ? p.local_rpm_in_window_avg : p.local_tpm_in_window_avg
    return {
      label: formatDateTime(p.t),
      // Rows written before the split existed report neither part, so fall back
      // to attributing the whole window locally — which is what it was.
      local: local || peer ? local : total,
      peer,
      peak: rpm ? p.rpm_in_window_max : p.tpm_in_window_max,
      limit: rpm ? p.rpm_limit : p.tpm_limit,
      effectiveLimit: rpm ? p.rpm_effective_limit : p.tpm_effective_limit,
    }
  })
  const hasLimit = data.some((d) => d.limit > 0)
  // Only worth a second line when the exchange is actually pulling it down.
  const hasEffectiveLimit = data.some((d) => d.effectiveLimit > 0 && d.effectiveLimit < d.limit)
  const hasPeer = data.some((d) => d.peer > 0)

  const tabClass = (active: boolean) =>
    `rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ${
      active
        ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
        : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
    }`

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-sm font-medium text-slate-300">History ({bucket})</h2>
          <p className="mt-0.5 truncate font-mono text-[11px] text-slate-500">{quotaKey}</p>
        </div>
        <div className="flex shrink-0 gap-1">
          {METRICS.map((m) => (
            <button
              key={m.value}
              type="button"
              onClick={() => setMetric(m.value)}
              className={tabClass(metric === m.value)}
            >
              {m.label}
            </button>
          ))}
        </div>
      </div>
      {data.length === 0 ? (
        <div className="mt-3 flex h-56 items-center justify-center text-sm text-slate-500">
          No samples in this range
        </div>
      ) : (
        <div className="mt-3 h-64">
          <ResponsiveContainer width="100%" height={256} minWidth={0}>
            <ComposedChart data={data} margin={{ top: 8, right: 8, left: 8, bottom: 0 }}>
              <CartesianGrid strokeDasharray="3 3" stroke="#334155" />
              <XAxis
                dataKey="label"
                tick={{ fill: '#94a3b8', fontSize: 10 }}
                interval="preserveStartEnd"
                minTickGap={32}
              />
              <YAxis
                tick={{ fill: '#94a3b8', fontSize: 10 }}
                tickFormatter={(v: number) => formatTokenCount(v)}
                width={56}
              />
              <Tooltip
                contentStyle={{
                  background: 'rgba(2,6,23,0.95)',
                  border: '1px solid rgba(34,211,238,0.2)',
                  borderRadius: 8,
                  fontSize: 12,
                }}
                formatter={(v: number) => formatTokenCount(v)}
              />
              <Legend wrapperStyle={{ fontSize: 12, color: '#94a3b8' }} />
              <Area
                type="monotone"
                dataKey="local"
                stackId="window"
                stroke={QUOTA_CHART_COLORS.local}
                fill={QUOTA_CHART_COLORS.local}
                fillOpacity={0.3}
                name="This instance (avg)"
                isAnimationActive={false}
              />
              {hasPeer ? (
                <Area
                  type="monotone"
                  dataKey="peer"
                  stackId="window"
                  stroke={QUOTA_CHART_COLORS.peer}
                  fill={QUOTA_CHART_COLORS.peer}
                  fillOpacity={0.25}
                  name="Other instances (avg)"
                  isAnimationActive={false}
                />
              ) : null}
              <Line
                type="monotone"
                dataKey="peak"
                stroke={QUOTA_CHART_COLORS.peak}
                dot={false}
                name="In window (peak)"
                isAnimationActive={false}
              />
              {hasLimit ? (
                <Line
                  type="stepAfter"
                  dataKey="limit"
                  stroke={QUOTA_CHART_COLORS.limit}
                  strokeDasharray="4 4"
                  dot={false}
                  name="Limit"
                  isAnimationActive={false}
                />
              ) : null}
              {hasEffectiveLimit ? (
                <Line
                  type="stepAfter"
                  dataKey="effectiveLimit"
                  stroke={QUOTA_CHART_COLORS.effectiveLimit}
                  strokeDasharray="2 3"
                  dot={false}
                  name="Enforced ceiling"
                  isAnimationActive={false}
                />
              ) : null}
            </ComposedChart>
          </ResponsiveContainer>
        </div>
      )}
    </div>
  )
}
