import type { ReactNode } from 'react'
import type { UsageGroupBy, UsageModality } from '../../api/client'
import type { UsageRangePreset } from './usageFormat'
import DashboardSelect from '../DashboardSelect'
import { USAGE_ENDPOINT_OPTIONS_BY_MODALITY, USAGE_RANGE_PRESETS } from './usageManageConstants'

const GROUP_OPTIONS: { value: UsageGroupBy; label: string }[] = [
  { value: 'provider_id', label: 'Provider' },
  { value: 'provider_kind', label: 'Provider kind' },
  { value: 'logical_model', label: 'Logical model' },
  { value: 'upstream_model', label: 'Upstream model' },
  { value: 'endpoint', label: 'Endpoint' },
  { value: 'account_id', label: 'Account' },
  { value: 'api_key_id', label: 'API key' },
]

const CONTROL_H = 'h-8'
const LABEL_CLASS =
  'block font-mono text-[10px] font-medium uppercase leading-none tracking-wider text-slate-500'

function FilterField({
  label,
  htmlFor,
  children,
}: {
  label: string
  htmlFor?: string
  children: ReactNode
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <label className={LABEL_CLASS} htmlFor={htmlFor}>
        {label}
      </label>
      {children}
    </div>
  )
}

type Props = {
  modality: UsageModality
  preset: UsageRangePreset
  customFrom: string
  customTo: string
  groupBy: UsageGroupBy
  endpoint: string
  provider: string
  accountId: string
  providers: string[]
  accountIds: string[]
  loading: boolean
  /** LM only: mirror of Records / Cost estimate tab. */
  showCostEstimate?: boolean
  onShowCostEstimateChange?: (show: boolean) => void
  onPresetChange: (p: UsageRangePreset) => void
  onCustomFromChange: (v: string) => void
  onCustomToChange: (v: string) => void
  onGroupByChange: (g: UsageGroupBy) => void
  onEndpointChange: (ep: string) => void
  onProviderChange: (provider: string) => void
  onAccountIdChange: (accountId: string) => void
  onRefresh: () => void
}

export default function UsageFilterBar({
  modality,
  preset,
  customFrom,
  customTo,
  groupBy,
  endpoint,
  provider,
  accountId,
  providers,
  accountIds,
  loading,
  showCostEstimate = false,
  onShowCostEstimateChange,
  onPresetChange,
  onCustomFromChange,
  onCustomToChange,
  onGroupByChange,
  onEndpointChange,
  onProviderChange,
  onAccountIdChange,
  onRefresh,
}: Props) {
  const providerOptions = [
    { value: '', label: 'All providers' },
    ...providers.map((p) => ({ value: p, label: p })),
  ]

  const accountOptions = [
    { value: '', label: 'All accounts' },
    ...accountIds.map((id) => ({ value: id, label: id })),
  ]

  const rangeBtnClass = (active: boolean) =>
    `inline-flex ${CONTROL_H} min-w-[2.25rem] items-center justify-center rounded-md border px-2.5 text-xs font-medium transition-colors ${
      active
        ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
        : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
    }`

  const dateInputClass = `rounded-md border border-cyan-500/25 bg-slate-950 px-2 font-mono text-xs text-slate-200 ${CONTROL_H}`

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex flex-wrap items-end gap-x-3 gap-y-3">
        <FilterField label="Range">
          <div className={`flex ${CONTROL_H} gap-1`}>
            {USAGE_RANGE_PRESETS.map((p) => (
              <button
                key={p.value}
                type="button"
                onClick={() => onPresetChange(p.value)}
                className={rangeBtnClass(preset === p.value)}
              >
                {p.label}
              </button>
            ))}
          </div>
        </FilterField>

        {preset === 'custom' ? (
          <>
            <FilterField label="From" htmlFor="usage-custom-from">
              <input
                id="usage-custom-from"
                type="date"
                value={customFrom}
                max={customTo || undefined}
                onChange={(e) => onCustomFromChange(e.target.value)}
                className={dateInputClass}
              />
            </FilterField>
            <FilterField label="To" htmlFor="usage-custom-to">
              <input
                id="usage-custom-to"
                type="date"
                value={customTo}
                min={customFrom || undefined}
                onChange={(e) => onCustomToChange(e.target.value)}
                className={dateInputClass}
              />
            </FilterField>
          </>
        ) : null}

        <FilterField label="Group by" htmlFor="usage-group-by">
          <DashboardSelect
            id="usage-group-by"
            size="sm"
            value={groupBy}
            onChange={(v) => onGroupByChange(v as UsageGroupBy)}
            options={GROUP_OPTIONS}
            className="w-36 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Provider" htmlFor="usage-provider">
          <DashboardSelect
            id="usage-provider"
            size="sm"
            value={provider}
            onChange={onProviderChange}
            options={providerOptions}
            className="w-36 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Account" htmlFor="usage-account">
          <DashboardSelect
            id="usage-account"
            size="sm"
            editable
            value={accountId}
            onChange={onAccountIdChange}
            options={accountOptions}
            placeholder="account id"
            className="w-44 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Endpoint" htmlFor="usage-endpoint">
          <DashboardSelect
            id="usage-endpoint"
            size="sm"
            value={endpoint}
            onChange={onEndpointChange}
            options={USAGE_ENDPOINT_OPTIONS_BY_MODALITY[modality]}
            className="w-36 border-cyan-500/25"
          />
        </FilterField>

        <div className={`ml-auto flex ${CONTROL_H} items-center gap-2`}>
          {(modality === 'lm' || modality === 'image') && onShowCostEstimateChange ? (
            <button
              type="button"
              role="switch"
              aria-checked={showCostEstimate}
              onClick={() => onShowCostEstimateChange(!showCostEstimate)}
              className={`inline-flex ${CONTROL_H} items-center gap-2 rounded-md border px-2.5 text-xs font-medium transition-colors ${
                showCostEstimate
                  ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
                  : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
              }`}
            >
              <span
                className={`relative inline-flex h-4 w-7 shrink-0 items-center rounded-full transition-colors ${
                  showCostEstimate ? 'bg-cyan-500/80' : 'bg-slate-600'
                }`}
                aria-hidden
              >
                <span
                  className={`absolute h-3 w-3 rounded-full bg-white transition-transform ${
                    showCostEstimate ? 'translate-x-3.5' : 'translate-x-0.5'
                  }`}
                />
              </span>
              Cost estimate
            </button>
          ) : null}
          <button
            type="button"
            onClick={onRefresh}
            disabled={loading}
            className={`inline-flex ${CONTROL_H} items-center rounded-md border border-cyan-500/30 px-3 text-xs text-cyan-200 hover:bg-cyan-950/40 disabled:opacity-50`}
          >
            {loading ? 'Loading…' : 'Refresh'}
          </button>
        </div>
      </div>
    </div>
  )
}
