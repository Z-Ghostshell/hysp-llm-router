import { Loader2 } from 'lucide-react'
import type { ReactNode } from 'react'
import Modal from './Modal'

type Props = {
  open: boolean
  title: string
  description?: ReactNode
  label: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
  inputId?: string
  confirmLabel?: string
  cancelLabel?: string
  variant?: 'default' | 'danger'
  busy?: boolean
  confirmDisabled?: boolean
  onConfirm: () => void
  onCancel: () => void
}

export default function TextInputDialog({
  open,
  title,
  description,
  label,
  value,
  onChange,
  placeholder,
  inputId = 'text-input-dialog-field',
  confirmLabel = 'Save',
  cancelLabel = 'Cancel',
  variant = 'default',
  busy = false,
  confirmDisabled = false,
  onConfirm,
  onCancel,
}: Props) {
  const confirmClass =
    variant === 'danger'
      ? 'border border-rose-500/40 bg-rose-950/50 text-rose-100'
      : 'border border-cyan-500/40 bg-cyan-950/50 text-cyan-100'

  return (
    <Modal open={open} title={title} onClose={onCancel}>
      {description ? <p className="mb-3 text-sm text-slate-400">{description}</p> : null}
      <label htmlFor={inputId} className="text-xs font-medium text-slate-500">
        {label}
      </label>
      <input
        id={inputId}
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        disabled={busy}
        className="mt-1 w-full rounded-md border border-slate-600 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 disabled:opacity-50"
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !busy && !confirmDisabled) onConfirm()
        }}
      />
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
          disabled={busy || confirmDisabled}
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
