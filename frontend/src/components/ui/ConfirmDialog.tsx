import { Loader2 } from 'lucide-react'
import type { ReactNode } from 'react'
import Modal from './Modal'

type Props = {
  open: boolean
  title: string
  message: ReactNode
  confirmLabel?: string
  cancelLabel?: string
  variant?: 'default' | 'danger'
  busy?: boolean
  onConfirm: () => void
  onCancel: () => void
}

export default function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  variant = 'default',
  busy = false,
  onConfirm,
  onCancel,
}: Props) {
  const confirmClass =
    variant === 'danger'
      ? 'border border-rose-500/40 bg-rose-950/50 text-rose-100'
      : 'border border-cyan-500/40 bg-cyan-950/50 text-cyan-100'

  return (
    <Modal open={open} title={title} onClose={onCancel} maxWidth="sm">
      <div className="text-sm text-slate-200">{message}</div>
      <div className="mt-4 flex justify-end gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={onCancel}
          className="rounded-md border border-slate-600 px-3 py-1.5 text-xs text-slate-400 hover:text-slate-200 disabled:opacity-50"
        >
          {cancelLabel}
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={onConfirm}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium disabled:opacity-50 ${confirmClass}`}
        >
          {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
          {busy ? 'Working…' : confirmLabel}
        </button>
      </div>
    </Modal>
  )
}
