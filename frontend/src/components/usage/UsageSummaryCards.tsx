import type { UsageModality, UsageTotals } from '../../api/client'
import {
  formatPercent,
  formatTokenCount,
  primaryUnitLabel,
  secondaryUnitLabel,
} from './usageFormat'
import { formatUsd, type CostQueryTotals } from './usageCostEstimate'

type Props = {
  modality: UsageModality
  totals: UsageTotals | null
  /** When set with showCost, display USD cost cards instead of token totals. */
  costTotals?: CostQueryTotals | null
  showCost?: boolean
}

function Card({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="text-xs font-medium uppercase tracking-wider text-slate-500">{label}</div>
      <div className="mt-1 text-xl font-semibold tabular-nums text-slate-100">{value}</div>
      {sub ? <div className="mt-0.5 text-xs text-slate-500">{sub}</div> : null}
    </div>
  )
}

export default function UsageSummaryCards({ modality, totals, costTotals, showCost }: Props) {
  if (showCost && (modality === 'lm' || modality === 'image')) {
    if (!costTotals) {
      return (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
          {['All total', 'Input total', 'Input uncached', 'Input cached', 'Output'].map((l) => (
            <Card key={l} label={l} value="—" />
          ))}
        </div>
      )
    }
    return (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
        <Card
          label="All total"
          value={formatUsd(costTotals.total)}
          sub={`${costTotals.pricedRows.toLocaleString()} priced / ${costTotals.rows.toLocaleString()} rows`}
        />
        <Card label="Input total" value={formatUsd(costTotals.input)} />
        <Card label="Input uncached" value={formatUsd(costTotals.inputUncached)} />
        <Card label="Input cached" value={formatUsd(costTotals.inputCached)} />
        <Card label="Output" value={formatUsd(costTotals.output)} />
      </div>
    )
  }

  if (!totals) {
    return (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {['Requests', 'Primary units', 'Secondary', 'Success'].map((l) => (
          <Card key={l} label={l} value="—" />
        ))}
      </div>
    )
  }

  if (modality === 'lm') {
    return (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4 xl:grid-cols-6">
        <Card
          label="Requests"
          value={formatTokenCount(totals.requests)}
          sub={`Success ${formatPercent(totals.success_rate)}`}
        />
        <Card label="Input tokens" value={formatTokenCount(totals.input_tokens)} />
        <Card label="Output tokens" value={formatTokenCount(totals.output_tokens)} />
        <Card label="Cache read" value={formatTokenCount(totals.cache_read_tokens)} />
        <Card label="Cache write" value={formatTokenCount(totals.cache_write_tokens)} />
        <Card label="Reasoning" value={formatTokenCount(totals.reasoning_tokens)} />
      </div>
    )
  }

  const secondaryLabel = secondaryUnitLabel(modality)
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <Card
        label="Requests"
        value={formatTokenCount(totals.requests)}
        sub={`Success ${formatPercent(totals.success_rate)}`}
      />
      <Card label={primaryUnitLabel(modality)} value={formatTokenCount(totals.units)} />
      {secondaryLabel ? (
        <Card label={secondaryLabel} value={formatTokenCount(totals.unit_secondary)} />
      ) : null}
    </div>
  )
}
