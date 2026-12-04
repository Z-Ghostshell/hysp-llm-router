import { Check } from 'lucide-react'

type Props = {
  message: string | null
}

export default function Toast({ message }: Props) {
  if (!message) return null

  return (
    <div
      role="status"
      aria-live="polite"
      className="animate-fade-in fixed right-4 bottom-4 z-[100] flex items-center gap-2 rounded-lg border border-emerald-500/30 bg-slate-900/95 px-4 py-2.5 text-sm text-emerald-100 shadow-lg shadow-black/40 backdrop-blur-sm"
    >
      <Check className="h-4 w-4 shrink-0 text-emerald-400" />
      {message}
    </div>
  )
}
