import { useState } from 'react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  Legend,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type {
  UsageCostTimeseriesPoint,
  UsageModality,
  UsageTimeseriesPoint,
} from '../../api/client'
import {
  USAGE_CHART_COLORS,
  formatDateTime,
  formatTokenCount,
  primaryUnitLabel,
  secondaryUnitLabel,
} from './usageFormat'
import { formatUsd } from './usageCostEstimate'

type Props = {
  modality: UsageModality
  points: UsageTimeseriesPoint[]
  costPoints?: UsageCostTimeseriesPoint[]
  bucket: string
  /** When true (LM only), chart USD cost instead of tokens. */
  showCost?: boolean
}

type LmTrendTab = 'input' | 'output'

type ChartRow = {
  label: string
  input: number
  inputUncached: number
  output: number
  cache: number
  units: number
  unitSecondary: number
}

function TrendTooltip({
  active,
  payload,
  modality,
  showCost,
}: {
  active?: boolean
  payload?: { payload: ChartRow }[]
  modality: UsageModality
  showCost?: boolean
}) {
  if (!active || !payload?.length) return null
  const row = payload[0].payload
  const fmt = showCost ? formatUsd : formatTokenCount
  return (
    <div className="rounded-lg border border-cyan-500/20 bg-slate-950/95 px-3 py-2 text-xs shadow-lg">
      <div className="font-medium text-slate-200">{row.label}</div>
      <div className="mt-1 space-y-0.5 text-slate-400">
        {modality === 'lm' ? (
          <>
            <div>Input total: {fmt(row.input)}</div>
            <div>Uncached: {fmt(row.inputUncached)}</div>
            <div>Cached: {fmt(row.cache)}</div>
            <div>Output: {fmt(row.output)}</div>
          </>
        ) : (
          <>
            <div>
              {primaryUnitLabel(modality)}: {fmt(row.units)}
            </div>
            {secondaryUnitLabel(modality) ? (
              <div>
                {secondaryUnitLabel(modality)}: {fmt(row.unitSecondary)}
              </div>
            ) : null}
          </>
        )}
      </div>
    </div>
  )
}

const LM_TABS: { value: LmTrendTab; label: string }[] = [
  { value: 'input', label: 'Input' },
  { value: 'output', label: 'Output' },
]

function formatAxisValue(n: number, showCost: boolean): string {
  if (showCost) {
    if (!Number.isFinite(n)) return '—'
    const abs = Math.abs(n)
    if (abs === 0) return '$0'
    if (abs < 0.01) return `$${n.toFixed(4)}`
    if (abs < 1) return `$${n.toFixed(3)}`
    if (abs >= 1000) return `$${(n / 1000).toFixed(1)}k`
    return `$${n.toFixed(2)}`
  }
  return formatTokenCount(n)
}

export default function UsageTrendChart({
  modality,
  points,
  costPoints,
  bucket,
  showCost = false,
}: Props) {
  const [lmTab, setLmTab] = useState<LmTrendTab>('input')
  const useCost = showCost && (modality === 'lm' || modality === 'image')

  const data: ChartRow[] = useCost
    ? (costPoints ?? []).map((p) => ({
        label: formatDateTime(p.t),
        input: p.input || 0,
        inputUncached: p.input_uncached || 0,
        output: p.output || 0,
        cache: p.input_cached || 0,
        units: 0,
        unitSecondary: 0,
      }))
    : points.map((p) => {
        const input = p.input_tokens || 0
        const cache = p.cache_read_tokens || 0
        return {
          label: formatDateTime(p.t),
          input,
          inputUncached: Math.max(0, input - cache),
          output: p.output_tokens || 0,
          cache,
          units: p.units,
          unitSecondary: p.unit_secondary,
        }
      })

  if (data.length === 0) {
    return (
      <div className="flex h-64 items-center justify-center rounded-xl border border-cyan-500/15 bg-slate-900/50 text-sm text-slate-500">
        No data in this range
      </div>
    )
  }

  const showSplitSeries = modality === 'lm' || useCost
  const title = useCost
    ? `Cost trend (${bucket})`
    : modality === 'lm'
      ? `Token trend (${bucket})`
      : `${primaryUnitLabel(modality)} trend (${bucket})`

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
          <h2 className="text-sm font-medium text-slate-300">{title}</h2>
          {showSplitSeries ? (
            <p className="mt-0.5 h-4 text-[11px] leading-4 text-slate-500">
              {lmTab === 'input'
                ? useCost
                  ? 'Input total = uncached + cached cost'
                  : 'Input total = uncached + cached'
                : '\u00a0'}
            </p>
          ) : null}
        </div>
        {showSplitSeries ? (
          <div className="flex shrink-0 gap-1">
            {LM_TABS.map((tab) => (
              <button
                key={tab.value}
                type="button"
                onClick={() => setLmTab(tab.value)}
                className={tabClass(lmTab === tab.value)}
              >
                {tab.label}
              </button>
            ))}
          </div>
        ) : null}
      </div>
      <div className="mt-3 h-64">
        <ResponsiveContainer width="100%" height={256} minWidth={0}>
          <AreaChart data={data} margin={{ top: 8, right: 8, left: 8, bottom: 0 }}>
            <CartesianGrid strokeDasharray="3 3" stroke="#334155" />
            <XAxis
              dataKey="label"
              tick={{ fill: '#94a3b8', fontSize: 10 }}
              interval="preserveStartEnd"
              minTickGap={32}
            />
            <YAxis
              tick={{ fill: '#94a3b8', fontSize: 10 }}
              tickFormatter={(v: number) => formatAxisValue(v, useCost)}
              width={56}
            />
            <Tooltip content={<TrendTooltip modality={modality} showCost={useCost} />} />
            <Legend wrapperStyle={{ fontSize: 12, color: '#94a3b8' }} />
            {showSplitSeries ? (
              lmTab === 'input' ? (
                <>
                  <Area
                    type="monotone"
                    dataKey="inputUncached"
                    stackId="input"
                    stroke={USAGE_CHART_COLORS.input}
                    fill={USAGE_CHART_COLORS.input}
                    fillOpacity={0.4}
                    name="Uncached"
                    isAnimationActive={false}
                  />
                  <Area
                    type="monotone"
                    dataKey="cache"
                    stackId="input"
                    stroke={USAGE_CHART_COLORS.cache}
                    fill={USAGE_CHART_COLORS.cache}
                    fillOpacity={0.4}
                    name="Cached"
                    isAnimationActive={false}
                  />
                </>
              ) : (
                <Area
                  type="monotone"
                  dataKey="output"
                  stroke={USAGE_CHART_COLORS.output}
                  fill={USAGE_CHART_COLORS.output}
                  fillOpacity={0.4}
                  name="Output"
                  isAnimationActive={false}
                />
              )
            ) : (
              <>
                <Area
                  type="monotone"
                  dataKey="units"
                  stroke={USAGE_CHART_COLORS.input}
                  fill={USAGE_CHART_COLORS.input}
                  fillOpacity={0.35}
                  name={primaryUnitLabel(modality)}
                  isAnimationActive={false}
                />
                {secondaryUnitLabel(modality) ? (
                  <Area
                    type="monotone"
                    dataKey="unitSecondary"
                    stroke={USAGE_CHART_COLORS.output}
                    fill={USAGE_CHART_COLORS.output}
                    fillOpacity={0.25}
                    name={secondaryUnitLabel(modality) ?? 'Secondary'}
                    isAnimationActive={false}
                  />
                ) : null}
              </>
            )}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </div>
  )
}
