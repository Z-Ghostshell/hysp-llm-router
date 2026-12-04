import { useEffect, type ReactNode } from 'react'
import { X } from 'lucide-react'

type ModalProps = {
  open: boolean
  title: string
  titleId?: string
  onClose: () => void
  children: ReactNode
  maxWidth?: 'sm' | 'md' | 'lg' | 'xl' | '4xl'
  /**
   * `hug` sizes to content. `fill` uses a viewport-based height so inner
   * layout changes (tabs, lists) do not resize the dialog.
   */
  layout?: 'hug' | 'fill'
  /** Rendered in the title bar (right of the title), e.g. a loading hint. */
  headerExtra?: ReactNode
}

const maxWidthClass = {
  sm: 'max-w-sm',
  md: 'max-w-md',
  lg: 'max-w-lg',
  xl: 'max-w-2xl',
  '4xl': 'max-w-5xl',
} as const

export default function Modal({
  open,
  title,
  titleId = 'app-modal-title',
  onClose,
  children,
  maxWidth = 'md',
  layout = 'hug',
  headerExtra,
}: ModalProps) {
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
        aria-labelledby={titleId}
        className={`relative w-full ${maxWidthClass[maxWidth]} rounded-xl border border-slate-600/50 bg-slate-900 shadow-2xl shadow-black/50 ${
          layout === 'fill'
            ? 'flex h-[80dvh] max-h-[calc(100dvh-2rem)] flex-col overflow-hidden'
            : ''
        }`}
      >
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-slate-700/50 px-4 py-3">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <h2 id={titleId} className="truncate text-sm font-semibold text-slate-100">
              {title}
            </h2>
            {headerExtra}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="rounded-md p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <div
          className={layout === 'fill' ? 'flex min-h-0 flex-1 flex-col overflow-hidden p-4' : 'p-4'}
        >
          {children}
        </div>
      </div>
    </div>
  )
}
