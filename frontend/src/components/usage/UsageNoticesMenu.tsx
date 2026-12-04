import { useEffect, useRef, useState } from 'react'
import { Bell } from 'lucide-react'

export type UsageNotice = {
  id: string
  tone: 'warning' | 'error'
  message: string
}

type Props = {
  notices: UsageNotice[]
}

export default function UsageNoticesMenu({ notices }: Props) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const hasError = notices.some((n) => n.tone === 'error')
  const hasNotices = notices.length > 0

  useEffect(() => {
    if (!open) return
    const onDoc = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false)
      }
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDoc)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDoc)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  return (
    <div ref={ref} className="relative shrink-0">
      <button
        type="button"
        aria-label={hasNotices ? `Notices (${notices.length})` : 'Notices'}
        aria-expanded={open}
        aria-haspopup="dialog"
        onClick={() => setOpen((v) => !v)}
        className={
          'relative rounded-md border p-1.5 transition-colors hover:bg-slate-800/60 disabled:opacity-50 ' +
          (hasError
            ? 'border-rose-500/40 text-rose-300 hover:border-rose-400/50 hover:text-rose-200'
            : hasNotices
              ? 'border-amber-500/40 text-amber-300 hover:border-amber-400/50 hover:text-amber-200'
              : 'border-slate-600/60 text-slate-400 hover:border-slate-500 hover:text-slate-200')
        }
      >
        <Bell className="h-5 w-5" />
        {hasNotices ? (
          <span
            className={
              'absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full ' +
              (hasError ? 'bg-rose-400' : 'bg-amber-400')
            }
            aria-hidden
          />
        ) : null}
      </button>
      {open ? (
        <div
          role="dialog"
          aria-label="Notices"
          className="absolute right-0 top-full z-20 mt-1 w-80 max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg border border-slate-600/60 bg-slate-900 py-1 shadow-xl shadow-black/40"
        >
          {hasNotices ? (
            <ul className="divide-y divide-slate-800/80">
              {notices.map((n) => (
                <li
                  key={n.id}
                  className={
                    'px-3 py-2 text-xs leading-relaxed ' +
                    (n.tone === 'error' ? 'text-rose-200' : 'text-amber-100/90')
                  }
                >
                  {n.message}
                </li>
              ))}
            </ul>
          ) : (
            <p className="px-3 py-2 text-xs text-slate-500">No notices</p>
          )}
        </div>
      ) : null}
    </div>
  )
}
