import type { ReactNode } from 'react'
import DashboardSelect from '../DashboardSelect'
import type { UsageRangePreset } from '../usage/usageFormat'

type DebugRangePreset = Exclude<UsageRangePreset, 'custom'>

const TIME_PRESETS: { value: DebugRangePreset; label: string }[] = [
  { value: '1h', label: 'Last 1h' },
  { value: '24h', label: 'Last 24h' },
  { value: '7d', label: 'Last 7d' },
  { value: '30d', label: 'Last 30d' },
]

const ENDPOINT_OPTIONS = [
  { value: '', label: 'All endpoints' },
  { value: 'chat', label: 'chat' },
  { value: 'responses', label: 'responses' },
  { value: 'messages', label: 'messages' },
  { value: 'images', label: 'images' },
  { value: 'images_edits', label: 'images_edits' },
  { value: 'audio_speech', label: 'audio_speech' },
  { value: 'videos', label: 'videos' },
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
  preset: DebugRangePreset
  endpoint: string
  provider: string
  accountId: string
  requestId: string
  providers: string[]
  onPresetChange: (v: DebugRangePreset) => void
  onEndpointChange: (v: string) => void
  onProviderChange: (v: string) => void
  onAccountIdChange: (v: string) => void
  onRequestIdChange: (v: string) => void
  onRefresh: () => void
  loading?: boolean
}

export default function DebugFilterBar({
  preset,
  endpoint,
  provider,
  accountId,
  requestId,
  providers,
  onPresetChange,
  onEndpointChange,
  onProviderChange,
  onAccountIdChange,
  onRequestIdChange,
  onRefresh,
  loading,
}: Props) {
  const providerOptions = [
    { value: '', label: 'All providers' },
    ...providers.map((p) => ({ value: p, label: p })),
  ]

  const inputClass = `rounded-md border border-cyan-500/25 bg-slate-950 px-2 font-mono text-xs text-slate-200 ${CONTROL_H}`

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex flex-wrap items-end gap-x-3 gap-y-3">
        <FilterField label="Time range" htmlFor="debug-time-range">
          <DashboardSelect
            id="debug-time-range"
            size="sm"
            value={preset}
            onChange={(v) => onPresetChange(v as DebugRangePreset)}
            options={TIME_PRESETS}
            className="w-32 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Endpoint" htmlFor="debug-endpoint">
          <DashboardSelect
            id="debug-endpoint"
            size="sm"
            value={endpoint}
            onChange={onEndpointChange}
            options={ENDPOINT_OPTIONS}
            className="w-40 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Provider" htmlFor="debug-provider">
          <DashboardSelect
            id="debug-provider"
            size="sm"
            value={provider}
            onChange={onProviderChange}
            options={providerOptions}
            className="w-40 border-cyan-500/25"
          />
        </FilterField>

        <FilterField label="Account ID" htmlFor="debug-account">
          <input
            id="debug-account"
            value={accountId}
            onChange={(e) => onAccountIdChange(e.target.value)}
            placeholder="optional"
            className={`w-36 ${inputClass}`}
          />
        </FilterField>

        <FilterField label="Request ID" htmlFor="debug-request-id">
          <input
            id="debug-request-id"
            value={requestId}
            onChange={(e) => onRequestIdChange(e.target.value)}
            placeholder="optional"
            className={`w-44 ${inputClass}`}
          />
        </FilterField>

        <button
          type="button"
          onClick={onRefresh}
          disabled={loading}
          className={`ml-auto inline-flex ${CONTROL_H} items-center rounded-md border border-cyan-500/30 px-3 text-xs text-cyan-200 hover:bg-cyan-950/40 disabled:opacity-50`}
        >
          {loading ? 'Loading…' : 'Refresh'}
        </button>
      </div>
    </div>
  )
}
