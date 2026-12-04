import { useEffect, useRef, useState } from 'react'
import { DollarSign, MoreHorizontal, Settings2 } from 'lucide-react'

type Props = {
  onManage: () => void
  onPricing: () => void
  disabled?: boolean
}

export default function UsageMoreMenu({ onManage, onPricing, disabled }: Props) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)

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
        disabled={disabled}
        aria-label="More options"
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen((v) => !v)}
        className="rounded-md border border-slate-600/60 p-1.5 text-slate-400 transition-colors hover:border-slate-500 hover:bg-slate-800/60 hover:text-slate-200 disabled:opacity-50"
      >
        <MoreHorizontal className="h-5 w-5" />
      </button>
      {open ? (
        <div
          role="menu"
          className="absolute right-0 top-full z-20 mt-1 min-w-[9rem] overflow-hidden rounded-lg border border-slate-600/60 bg-slate-900 py-1 shadow-xl shadow-black/40"
        >
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              setOpen(false)
              onManage()
            }}
            className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm text-slate-200 hover:bg-slate-800/80"
          >
            <Settings2 className="h-4 w-4 text-slate-400" />
            Manage
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              setOpen(false)
              onPricing()
            }}
            className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm text-slate-200 hover:bg-slate-800/80"
          >
            <DollarSign className="h-4 w-4 text-slate-400" />
            Pricing
          </button>
        </div>
      ) : null}
    </div>
  )
}
