import type { UsageModality } from '../../api/client'
import { USAGE_MODALITY_TABS } from './usageManageConstants'

type Props = {
  modality: UsageModality
  onChange: (m: UsageModality) => void
}

export default function UsageModalityTabs({ modality, onChange }: Props) {
  const tabClass = (active: boolean) =>
    `rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
      active
        ? 'border-cyan-400/40 bg-cyan-950/60 text-cyan-200'
        : 'border-slate-600 text-slate-400 hover:border-slate-500 hover:text-slate-200'
    }`

  return (
    <div className="flex flex-wrap gap-2">
      {USAGE_MODALITY_TABS.map((tab) => (
        <button
          key={tab.value}
          type="button"
          onClick={() => onChange(tab.value)}
          className={tabClass(modality === tab.value)}
        >
          {tab.label}
        </button>
      ))}
    </div>
  )
}
