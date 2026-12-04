import { useRef, useState } from 'react'
import {
  AlertCircle,
  ClipboardPaste,
  FileAudio,
  FileVideo,
  ImageIcon,
  Loader2,
  Upload,
  X,
} from 'lucide-react'
import {
  CHAT_AUDIO_ACCEPT,
  CHAT_AUDIO_HINT,
  CHAT_VIDEO_ACCEPT,
  CHAT_VIDEO_HINT,
  VISION_IMAGE_ACCEPT,
  VISION_IMAGE_HINT,
  type ChatMediaKind,
} from '../utils/chatSurfaces'

type Accent = 'cyan' | 'amber' | 'violet'

const accentStyles: Record<
  Accent,
  {
    border: string
    borderActive: string
    bg: string
    bgHover: string
    icon: string
    text: string
    btn: string
  }
> = {
  cyan: {
    border: 'border-cyan-500/30',
    borderActive: 'border-cyan-400/70',
    bg: 'bg-cyan-950/20',
    bgHover: 'hover:border-cyan-500/50 hover:bg-cyan-950/30',
    icon: 'text-cyan-400/70',
    text: 'text-cyan-100/90',
    btn: 'border-cyan-500/40 bg-cyan-950/30 text-cyan-100 hover:bg-cyan-900/40',
  },
  amber: {
    border: 'border-amber-500/30',
    borderActive: 'border-amber-400/70',
    bg: 'bg-amber-950/20',
    bgHover: 'hover:border-amber-500/50 hover:bg-amber-950/30',
    icon: 'text-amber-400/70',
    text: 'text-amber-100/90',
    btn: 'border-amber-500/40 bg-amber-950/30 text-amber-100 hover:bg-amber-900/40',
  },
  violet: {
    border: 'border-violet-500/30',
    borderActive: 'border-violet-400/70',
    bg: 'bg-violet-950/20',
    bgHover: 'hover:border-violet-500/50 hover:bg-violet-950/30',
    icon: 'text-violet-400/70',
    text: 'text-violet-100/90',
    btn: 'border-violet-500/40 bg-violet-950/30 text-violet-100 hover:bg-violet-900/40',
  },
}

const kindMeta: Record<
  ChatMediaKind,
  { label: string; accept: string; hint: string; reading: string; drop: string; idle: string }
> = {
  image: {
    label: 'Vision input',
    accept: VISION_IMAGE_ACCEPT,
    hint: VISION_IMAGE_HINT,
    reading: 'Reading image…',
    drop: 'Drop image here',
    idle: 'Drop or click to add image',
  },
  audio: {
    label: 'Audio input',
    accept: CHAT_AUDIO_ACCEPT,
    hint: CHAT_AUDIO_HINT,
    reading: 'Reading audio…',
    drop: 'Drop audio here',
    idle: 'Drop or click to add audio',
  },
  video: {
    label: 'Video input',
    accept: CHAT_VIDEO_ACCEPT,
    hint: CHAT_VIDEO_HINT,
    reading: 'Reading video…',
    drop: 'Drop video here',
    idle: 'Drop or click to add video',
  },
}

const CLIPBOARD_IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'] as const

function extForImageType(type: string): string {
  if (type === 'image/jpeg') return 'jpg'
  if (type === 'image/webp') return 'webp'
  if (type === 'image/gif') return 'gif'
  return 'png'
}

async function readImageFileFromClipboard(): Promise<File> {
  if (!navigator.clipboard?.read) {
    throw new Error('Clipboard image read is not supported in this browser')
  }
  const items = await navigator.clipboard.read()
  for (const item of items) {
    const type = CLIPBOARD_IMAGE_TYPES.find((t) => item.types.includes(t))
    if (!type) continue
    const blob = await item.getType(type)
    return new File([blob], `clipboard.${extForImageType(type)}`, { type })
  }
  throw new Error('No image found on the clipboard')
}

export type ChatMediaInputPanelProps = {
  id: string
  kind: ChatMediaKind
  accent: Accent
  /** Override the kind title (e.g. "First frame"). */
  label?: string
  /** When false, omit the kind title (e.g. parent tabs already label it). */
  showKindLabel?: boolean
  /** Stretch drop zone to fill parent height (for side-by-side JSON layout). */
  fillHeight?: boolean
  disabled?: boolean
  loading?: boolean
  error?: string | null
  previewUrl: string | null
  fileName: string | null
  onFile: (file: File) => void
  onClear: () => void
}

export default function ChatMediaInputPanel({
  id,
  kind,
  accent,
  label,
  showKindLabel = true,
  fillHeight = false,
  disabled = false,
  loading = false,
  error = null,
  previewUrl,
  fileName,
  onFile,
  onClear,
}: ChatMediaInputPanelProps) {
  const [dragOver, setDragOver] = useState(false)
  const [clipboardBusy, setClipboardBusy] = useState(false)
  const [clipboardError, setClipboardError] = useState<string | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const styles = accentStyles[accent]
  const meta = kindMeta[kind]
  const title = label ?? meta.label
  const showClipboard = kind === 'image'
  const displayError = error ?? clipboardError

  function pickFile(file: File | null) {
    if (!file || disabled || loading || clipboardBusy) {
      return
    }
    setClipboardError(null)
    onFile(file)
  }

  async function pasteFromClipboard() {
    if (disabled || loading || clipboardBusy) {
      return
    }
    setClipboardBusy(true)
    setClipboardError(null)
    try {
      const file = await readImageFileFromClipboard()
      onFile(file)
    } catch (e) {
      const name = e instanceof DOMException ? e.name : ''
      const msg = e instanceof Error ? e.message : 'Could not read clipboard'
      if (name === 'NotAllowedError' || /permission|denied/i.test(msg)) {
        setClipboardError(
          'Clipboard permission denied — allow paste, or focus the drop zone and press ⌘V / Ctrl+V',
        )
      } else {
        setClipboardError(msg)
      }
    } finally {
      setClipboardBusy(false)
    }
  }

  return (
    <div className={`flex min-h-0 flex-col ${fillHeight ? 'h-full' : ''}`.trim()}>
      {showKindLabel ? (
        <div className="flex shrink-0 items-center justify-between gap-2">
          <label className="text-xs font-medium text-slate-500" htmlFor={id}>
            {title}
          </label>
          {previewUrl ? (
            <button
              type="button"
              onClick={onClear}
              disabled={disabled || loading || clipboardBusy}
              className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-slate-400 hover:bg-slate-800/80 hover:text-slate-200 disabled:opacity-50"
            >
              <X className="h-3 w-3" />
              Clear
            </button>
          ) : null}
        </div>
      ) : (
        <label className="sr-only" htmlFor={id}>
          {title}
        </label>
      )}
      <input
        id={id}
        ref={inputRef}
        type="file"
        accept={meta.accept}
        className="sr-only"
        disabled={disabled || loading || clipboardBusy}
        onChange={(e) => {
          pickFile(e.target.files?.[0] ?? null)
          e.target.value = ''
        }}
      />
      <div
        role="button"
        tabIndex={disabled || loading || clipboardBusy ? -1 : 0}
        aria-disabled={disabled || loading || clipboardBusy}
        onClick={() => {
          if (!disabled && !loading && !clipboardBusy) {
            inputRef.current?.click()
          }
        }}
        onKeyDown={(e) => {
          if ((e.key === 'Enter' || e.key === ' ') && !disabled && !loading && !clipboardBusy) {
            e.preventDefault()
            inputRef.current?.click()
          }
        }}
        onPaste={(e) => {
          if (kind !== 'image' || disabled || loading || clipboardBusy) {
            return
          }
          const items = e.clipboardData?.items
          if (!items) return
          for (const item of items) {
            if (!item.type.startsWith('image/')) continue
            const file = item.getAsFile()
            if (file) {
              e.preventDefault()
              e.stopPropagation()
              pickFile(file)
              return
            }
          }
        }}
        onDragEnter={(e) => {
          e.preventDefault()
          e.stopPropagation()
          if (!disabled && !loading && !clipboardBusy) {
            setDragOver(true)
          }
        }}
        onDragOver={(e) => {
          e.preventDefault()
          e.stopPropagation()
          if (!disabled && !loading && !clipboardBusy) {
            setDragOver(true)
          }
        }}
        onDragLeave={(e) => {
          e.preventDefault()
          e.stopPropagation()
          if (!e.currentTarget.contains(e.relatedTarget as Node)) {
            setDragOver(false)
          }
        }}
        onDrop={(e) => {
          e.preventDefault()
          e.stopPropagation()
          setDragOver(false)
          pickFile(e.dataTransfer.files?.[0] ?? null)
        }}
        className={
          'relative flex cursor-pointer flex-col items-center justify-center rounded-lg border border-dashed px-3 py-3 text-center transition ' +
          (showKindLabel ? 'mt-1 ' : '') +
          (fillHeight ? 'min-h-0 flex-1 ' : 'min-h-48 ') +
          (disabled || loading || clipboardBusy ? 'cursor-not-allowed opacity-60 ' : '') +
          (dragOver
            ? `${styles.borderActive} ${styles.bg}`
            : `${styles.border} bg-slate-950/40 ${styles.bgHover}`)
        }
      >
        {!showKindLabel && previewUrl ? (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation()
              onClear()
            }}
            disabled={disabled || loading || clipboardBusy}
            className="absolute right-1.5 top-1.5 z-10 inline-flex items-center gap-1 rounded bg-slate-950/80 px-1.5 py-0.5 text-[11px] text-slate-300 hover:bg-slate-800 hover:text-slate-100 disabled:opacity-50"
          >
            <X className="h-3 w-3" />
            Clear
          </button>
        ) : null}
        {loading || clipboardBusy ? (
          <Loader2 className={`h-7 w-7 animate-spin ${styles.icon}`} />
        ) : previewUrl && kind === 'image' ? (
          <img
            src={previewUrl}
            alt={fileName ?? 'Uploaded vision input'}
            className="max-h-36 max-w-full rounded-md object-contain"
          />
        ) : previewUrl && kind === 'audio' ? (
          <audio
            className="w-full max-w-[14rem]"
            controls
            src={previewUrl}
            onClick={(e) => e.stopPropagation()}
          />
        ) : previewUrl && kind === 'video' ? (
          <video
            className="max-h-36 max-w-full rounded-md"
            controls
            src={previewUrl}
            onClick={(e) => e.stopPropagation()}
          />
        ) : kind === 'audio' ? (
          <FileAudio className={`h-7 w-7 ${styles.icon}`} />
        ) : kind === 'video' ? (
          <FileVideo className={`h-7 w-7 ${styles.icon}`} />
        ) : (
          <ImageIcon className={`h-7 w-7 ${styles.icon}`} />
        )}
        <p className={`mt-2 text-xs ${previewUrl ? 'text-slate-300' : styles.text}`}>
          {clipboardBusy
            ? 'Reading clipboard…'
            : loading
              ? meta.reading
              : dragOver
                ? meta.drop
                : previewUrl
                  ? 'Click or drag to replace'
                  : meta.idle}
        </p>
        <p className="mt-1 max-w-full px-1 text-[10px] leading-snug text-slate-500">{meta.hint}</p>
        {!loading && !clipboardBusy && previewUrl && fileName ? (
          <p className="mt-1.5 max-w-full truncate px-1 text-[10px] text-slate-400">{fileName}</p>
        ) : null}
        {!loading && !clipboardBusy && !previewUrl ? (
          <Upload className={`mt-1.5 h-3.5 w-3.5 ${styles.icon}`} />
        ) : null}
      </div>
      {showClipboard ? (
        <button
          type="button"
          onClick={() => void pasteFromClipboard()}
          disabled={disabled || loading || clipboardBusy}
          className={
            'mt-1.5 inline-flex h-8 w-full shrink-0 items-center justify-center gap-1.5 rounded-md border text-xs font-medium transition disabled:cursor-not-allowed disabled:opacity-50 ' +
            styles.btn
          }
        >
          {clipboardBusy ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <ClipboardPaste className="h-3.5 w-3.5" />
          )}
          Paste from clipboard
        </button>
      ) : null}
      {displayError ? (
        <p className="mt-1.5 flex shrink-0 items-start gap-1.5 text-[10px] text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3 w-3 shrink-0" />
          <span>{displayError}</span>
        </p>
      ) : fillHeight || showClipboard ? null : (
        <p className="mt-1.5 shrink-0 truncate text-[10px] text-slate-500">
          Merges into JSON user message
        </p>
      )}
    </div>
  )
}
