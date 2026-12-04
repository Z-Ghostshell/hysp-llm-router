import {
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  Legend,
  Pie,
  PieChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type {
  UsageBreakdownRow,
  UsageCostBreakdownRow,
  UsageGroupBy,
  UsageModality,
} from '../../api/client'
import {
  USAGE_CHART_COLORS,
  formatPercent,
  formatTokenCount,
  formatUsageBreakdownKey,
  primaryUnitLabel,
  type ApiKeyLabels,
} from './usageFormat'
import { formatUsd } from './usageCostEstimate'

export type BreakdownTokenMetric = 'output' | 'input'

type Props = {
  modality: UsageModality
  groupBy: UsageGroupBy
  keyLabels?: ApiKeyLabels
  breakdown?: UsageBreakdownRow[] | null
  costBreakdown?: UsageCostBreakdownRow[] | null
  /** LM only: which token/cost series to chart. Default output. */
  tokenMetric?: BreakdownTokenMetric
  /** When true (LM only), chart USD cost instead of tokens. */
  showCost?: boolean
}

const GROUP_DIM_LABEL: Record<UsageGroupBy, string> = {
  provider_id: 'provider',
  provider_kind: 'provider kind',
  logical_model: 'model',
  upstream_model: 'upstream model',
  endpoint: 'endpoint',
  account_id: 'account',
  api_key_id: 'key',
}

type ChartRow = {
  key: string
  displayKey: string
  metric: number
  input_tokens: number
  cache_read_tokens: number
  input_uncached: number
  share: number
}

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

function formatMetric(n: number, showCost: boolean): string {
  return showCost ? formatUsd(n) : formatTokenCount(n)
}

function tokenBreakdownMetric(
  row: UsageBreakdownRow,
  modality: UsageModality,
  tokenMetric: BreakdownTokenMetric,
): number {
  if (modality === 'lm') {
    if (tokenMetric === 'input') return row.input_tokens || row.requests
    return row.output_tokens || row.requests
  }
  return row.units || row.requests
}

function costBreakdownMetric(
  row: UsageCostBreakdownRow,
  tokenMetric: BreakdownTokenMetric,
): number {
  if (tokenMetric === 'input') return row.input || 0
  return row.output || 0
}

function BreakdownTooltip({
  active,
  payload,
  metricLabel,
  showInputStack,
  showCost,
}: {
  active?: boolean
  payload?: {
    name?: string
    value?: number
    dataKey?: string | number
    color?: string
    payload?: ChartRow
  }[]
  metricLabel: string
  showInputStack?: boolean
  showCost?: boolean
}) {
  if (!active || !payload?.length) return null
  const row = payload[0]?.payload
  const label = row?.displayKey ?? payload[0]?.name ?? '—'
  const fmt = (n: number) => formatMetric(n, !!showCost)

  if (showInputStack && row) {
    return (
      <div className="rounded-lg border border-cyan-500/20 bg-slate-950/95 px-3 py-2 text-xs shadow-lg backdrop-blur-sm">
        <div className="max-w-[14rem] truncate font-medium text-slate-100">{label}</div>
        <div className="mt-1 tabular-nums text-cyan-200/90">
          {fmt(row.input_tokens)} <span className="text-slate-400">input total</span>
        </div>
        <div className="mt-0.5 tabular-nums text-emerald-300/90">
          {fmt(row.cache_read_tokens)} <span className="text-slate-400">cache input</span>
        </div>
        <div className="mt-0.5 tabular-nums text-slate-400">{fmt(row.input_uncached)} uncached</div>
      </div>
    )
  }

  const entry = payload[0]
  const value = typeof entry.value === 'number' ? entry.value : 0
  return (
    <div className="rounded-lg border border-cyan-500/20 bg-slate-950/95 px-3 py-2 text-xs shadow-lg backdrop-blur-sm">
      <div className="max-w-[14rem] truncate font-medium text-slate-100">{label}</div>
      <div className="mt-1 tabular-nums text-cyan-200/90">
        {fmt(value)} <span className="text-slate-400">{metricLabel}</span>
      </div>
    </div>
  )
}

export default function UsageBreakdownChart({
  modality,
  groupBy,
  keyLabels,
  breakdown,
  costBreakdown,
  tokenMetric = 'output',
  showCost = false,
}: Props) {
  const useCost = showCost && (modality === 'lm' || modality === 'image')
  const isInput = tokenMetric === 'input' && (modality === 'lm' || useCost)
  const dimLabel = GROUP_DIM_LABEL[groupBy]

  const chartRows: ChartRow[] = useCost
    ? (costBreakdown ?? [])
        .slice()
        .sort((a, b) => costBreakdownMetric(b, tokenMetric) - costBreakdownMetric(a, tokenMetric))
        .slice(0, 10)
        .map((r) => ({
          key: r.key,
          displayKey: formatUsageBreakdownKey(r, groupBy, keyLabels),
          metric: costBreakdownMetric(r, tokenMetric),
          input_tokens: r.input || 0,
          cache_read_tokens: r.input_cached || 0,
          input_uncached: r.input_uncached || 0,
          share: r.share_total || 0,
        }))
    : (breakdown ?? [])
        .slice()
        .sort(
          (a, b) =>
            tokenBreakdownMetric(b, modality, tokenMetric) -
            tokenBreakdownMetric(a, modality, tokenMetric),
        )
        .slice(0, 10)
        .map((r) => {
          const cache = r.cache_read_tokens || 0
          const inputTotal = r.input_tokens || 0
          return {
            key: r.key,
            displayKey: formatUsageBreakdownKey(r, groupBy, keyLabels),
            metric: tokenBreakdownMetric(r, modality, tokenMetric),
            input_tokens: inputTotal,
            cache_read_tokens: cache,
            input_uncached: Math.max(0, inputTotal - cache),
            share: r.share_requests || 0,
          }
        })

  const metricLabel = useCost
    ? isInput
      ? 'input cost'
      : 'output cost'
    : modality === 'lm'
      ? isInput
        ? 'input tokens'
        : 'output tokens'
      : primaryUnitLabel(modality).toLowerCase()

  const pieData = chartRows.map((r) => ({
    ...r,
    name: r.displayKey,
    value: r.metric,
  }))

  if (chartRows.length === 0) {
    return (
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="flex h-56 items-center justify-center rounded-xl border border-cyan-500/15 bg-slate-900/50 text-sm text-slate-500">
          No breakdown data
        </div>
        <div className="flex h-56 items-center justify-center rounded-xl border border-cyan-500/15 bg-slate-900/50 text-sm text-slate-500">
          No breakdown data
        </div>
      </div>
    )
  }

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-300">
          Share by {dimLabel} ({metricLabel})
        </h2>
        <div className="mt-3 h-56">
          <ResponsiveContainer width="100%" height="100%">
            <PieChart>
              <Pie
                data={pieData}
                dataKey="value"
                nameKey="name"
                cx="50%"
                cy="50%"
                outerRadius={80}
                label={false}
              >
                {pieData.map((_, i) => (
                  <Cell key={i} fill={USAGE_CHART_COLORS.pie[i % USAGE_CHART_COLORS.pie.length]} />
                ))}
              </Pie>
              <Tooltip
                content={
                  <BreakdownTooltip
                    metricLabel={metricLabel}
                    showInputStack={isInput}
                    showCost={useCost}
                  />
                }
              />
            </PieChart>
          </ResponsiveContainer>
        </div>
      </div>
      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-300">
          Top by {isInput ? (useCost ? 'input cost' : 'input tokens') : metricLabel}
        </h2>
        <div className="mt-3 h-56">
          <ResponsiveContainer width="100%" height="100%">
            {isInput ? (
              <BarChart data={chartRows} layout="vertical" margin={{ left: 8, right: 8 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="#334155" horizontal={false} />
                <XAxis
                  type="number"
                  tick={{ fill: '#94a3b8', fontSize: 10 }}
                  tickFormatter={(v: number) => formatAxisValue(v, useCost)}
                />
                <YAxis
                  type="category"
                  dataKey="displayKey"
                  width={100}
                  tick={{ fill: '#94a3b8', fontSize: 10 }}
                />
                <Tooltip
                  content={
                    <BreakdownTooltip metricLabel={metricLabel} showInputStack showCost={useCost} />
                  }
                />
                <Legend wrapperStyle={{ fontSize: 11, color: '#94a3b8' }} />
                <Bar
                  dataKey="input_uncached"
                  stackId="input"
                  fill={USAGE_CHART_COLORS.input}
                  name="uncached"
                  radius={[0, 0, 0, 0]}
                />
                <Bar
                  dataKey="cache_read_tokens"
                  stackId="input"
                  fill={USAGE_CHART_COLORS.cache}
                  name="cache"
                  radius={[0, 4, 4, 0]}
                />
              </BarChart>
            ) : (
              <BarChart data={chartRows} layout="vertical" margin={{ left: 8, right: 8 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="#334155" horizontal={false} />
                <XAxis
                  type="number"
                  tick={{ fill: '#94a3b8', fontSize: 10 }}
                  tickFormatter={(v: number) => formatAxisValue(v, useCost)}
                />
                <YAxis
                  type="category"
                  dataKey="displayKey"
                  width={100}
                  tick={{ fill: '#94a3b8', fontSize: 10 }}
                />
                <Tooltip
                  content={<BreakdownTooltip metricLabel={metricLabel} showCost={useCost} />}
                />
                <Bar dataKey="metric" fill={USAGE_CHART_COLORS.output} radius={[0, 4, 4, 0]} />
              </BarChart>
            )}
          </ResponsiveContainer>
        </div>
        <div className="mt-2 space-y-1 text-xs text-slate-500">
          {chartRows.slice(0, 5).map((r) => (
            <div key={r.key} className="flex justify-between gap-2">
              <span className="truncate text-slate-400">{r.displayKey}</span>
              <span className="shrink-0 tabular-nums">
                {formatPercent(r.share)} {useCost ? 'cost' : 'req'} ·{' '}
                {isInput ? (
                  <>
                    {formatMetric(r.input_tokens, useCost)} in
                    {r.cache_read_tokens > 0 ? (
                      <span className="text-emerald-400/80">
                        {' '}
                        · {formatMetric(r.cache_read_tokens, useCost)} cache
                      </span>
                    ) : null}
                  </>
                ) : (
                  <>
                    {formatMetric(r.metric, useCost)}{' '}
                    {useCost ? '' : modality === 'lm' ? 'out' : 'units'}
                  </>
                )}
              </span>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
