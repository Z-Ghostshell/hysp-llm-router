import { useEffect } from 'react'
import { X } from 'lucide-react'
import type { DashboardApiEnv, UsageModality } from '../../api/client'
import UsageManageBar from './UsageManageBar'

type Props = {
  open: boolean
  routerBaseURL: string
  apiEnv: DashboardApiEnv
  modality: UsageModality
  onClose: () => void
  onDone: () => void
}

export default function UsageManageModal({
  open,
  routerBaseURL,
  apiEnv,
  modality,
  onClose,
  onDone,
}: Props) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!open) return null

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <button
        type="button"
        aria-label="Close dialog"
        className="absolute inset-0 bg-black/60 backdrop-blur-[1px]"
        onClick={onClose}
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="usage-manage-title"
        className="relative w-full max-w-lg rounded-xl border border-slate-600/50 bg-slate-900 shadow-2xl shadow-black/50"
      >
        <div className="flex items-center justify-between border-b border-slate-700/50 px-4 py-3">
          <h2 id="usage-manage-title" className="text-sm font-semibold text-slate-100">
            Manage usage records
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="rounded-md p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="p-4">
          <UsageManageBar
            routerBaseURL={routerBaseURL}
            apiEnv={apiEnv}
            modality={modality}
            onDone={() => {
              onDone()
              onClose()
            }}
          />
        </div>
      </div>
    </div>
  )
}
