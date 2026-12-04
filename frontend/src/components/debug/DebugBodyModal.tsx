import { Loader2 } from 'lucide-react'
import Modal from '../ui/Modal'
import { decodeDebugBody } from './debugFormat'

type Props = {
  open: boolean
  title: string
  base64?: string
  truncated?: boolean
  loading?: boolean
  error?: string | null
  onClose: () => void
}

export default function DebugBodyModal({
  open,
  title,
  base64,
  truncated,
  loading,
  error,
  onClose,
}: Props) {
  const decoded = decodeDebugBody(base64)

  return (
    <Modal open={open} title={title} onClose={onClose} maxWidth="4xl">
      {loading ? (
        <div className="flex items-center gap-2 py-8 text-sm text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
          Loading body…
        </div>
      ) : error ? (
        <div className="rounded border border-rose-500/30 bg-rose-950/30 px-3 py-2 text-sm text-rose-300">
          {error}
        </div>
      ) : (
        <div className="space-y-2">
          {truncated ? (
            <div className="rounded border border-amber-500/30 bg-amber-950/20 px-3 py-2 text-xs text-amber-200">
              Body was truncated at capture time (see server max_body_bytes).
            </div>
          ) : null}
          <pre
            className={`max-h-[70vh] overflow-auto rounded border border-slate-700 bg-slate-950 p-3 text-xs leading-relaxed ${
              decoded.binary ? 'text-amber-200/90' : 'text-slate-300'
            }`}
          >
            {decoded.text}
          </pre>
        </div>
      )}
    </Modal>
  )
}
