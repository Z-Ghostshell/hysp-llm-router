import { useMemo, useState } from 'react'
import { FileAudio, FileVideo, ImageIcon } from 'lucide-react'
import type { ChatMediaKind } from '../utils/chatSurfaces'
import ChatMediaInputPanel from './ChatMediaInputPanel'

type Accent = 'cyan' | 'amber' | 'violet'

type SlotView = {
  loading?: boolean
  error?: string | null
  previewUrl: string | null
  fileName: string | null
  onFile: (file: File) => void
  onClear: () => void
}

const TAB_ORDER: ChatMediaKind[] = ['image', 'audio', 'video']

const tabMeta: Record<ChatMediaKind, { label: string; Icon: typeof ImageIcon }> = {
  image: { label: 'Vision', Icon: ImageIcon },
  audio: { label: 'Audio', Icon: FileAudio },
  video: { label: 'Video', Icon: FileVideo },
}

const accentActive: Record<Accent, string> = {
  cyan: 'border-cyan-500/50 bg-cyan-950/35 text-cyan-100',
  amber: 'border-amber-500/50 bg-amber-950/35 text-amber-100',
  violet: 'border-violet-500/50 bg-violet-950/35 text-violet-100',
}

export type ChatMediaInputTabsProps = {
  idPrefix: string
  accent: Accent
  imageEnabled?: boolean
  audioEnabled?: boolean
  videoEnabled?: boolean
  image?: SlotView
  audio?: SlotView
  video?: SlotView
  className?: string
}

export default function ChatMediaInputTabs({
  idPrefix,
  accent,
  imageEnabled = false,
  audioEnabled = false,
  videoEnabled = false,
  image,
  audio,
  video,
  className = '',
}: ChatMediaInputTabsProps) {
  const enabled = useMemo(() => {
    const kinds: ChatMediaKind[] = []
    if (imageEnabled) kinds.push('image')
    if (audioEnabled) kinds.push('audio')
    if (videoEnabled) kinds.push('video')
    return kinds
  }, [imageEnabled, audioEnabled, videoEnabled])

  const [preferred, setPreferred] = useState<ChatMediaKind>(enabled[0] ?? 'image')
  const active = enabled.includes(preferred) ? preferred : (enabled[0] ?? 'image')

  const slotFor = (kind: ChatMediaKind): SlotView | undefined => {
    if (kind === 'image') return image
    if (kind === 'audio') return audio
    return video
  }

  const activeSlot = slotFor(active)
  if (enabled.length === 0 || !activeSlot) {
    return null
  }

  const showTabs = enabled.length > 1

  return (
    <div className={`flex h-full min-h-0 flex-col ${className}`.trim()}>
      {showTabs ? (
        <div
          className="flex h-7 shrink-0 items-stretch gap-0.5 rounded-md border border-slate-600/50 bg-slate-950/60 p-0.5"
          role="tablist"
          aria-label="Chat media input"
        >
          {TAB_ORDER.filter((k) => enabled.includes(k)).map((kind) => {
            const { label, Icon } = tabMeta[kind]
            const slot = slotFor(kind)
            const selected = active === kind
            const hasFile = Boolean(slot?.previewUrl)
            return (
              <button
                key={kind}
                type="button"
                role="tab"
                aria-selected={selected}
                title={label}
                onClick={() => setPreferred(kind)}
                className={
                  'inline-flex min-w-0 flex-1 items-center justify-center gap-1 rounded px-1 text-[11px] font-medium leading-none transition ' +
                  (selected
                    ? accentActive[accent]
                    : 'border border-transparent text-slate-400 hover:text-slate-200')
                }
              >
                <Icon className="h-3 w-3 shrink-0" />
                <span className="truncate">{label}</span>
                {hasFile ? (
                  <span
                    className={
                      'h-1.5 w-1.5 shrink-0 rounded-full ' +
                      (selected ? 'bg-current opacity-90' : 'bg-emerald-400/80')
                    }
                    aria-label={`${label} file attached`}
                  />
                ) : null}
              </button>
            )
          })}
        </div>
      ) : (
        <label
          className="flex h-7 shrink-0 items-center text-xs font-medium text-slate-500"
          htmlFor={`${idPrefix}-${active}-file`}
        >
          {tabMeta[active].label} input
        </label>
      )}
      <div className="mt-1 flex min-h-0 flex-1 flex-col" role="tabpanel">
        <ChatMediaInputPanel
          id={`${idPrefix}-${active}-file`}
          kind={active}
          accent={accent}
          showKindLabel={false}
          fillHeight
          loading={activeSlot.loading}
          error={activeSlot.error}
          previewUrl={activeSlot.previewUrl}
          fileName={activeSlot.fileName}
          onFile={activeSlot.onFile}
          onClear={activeSlot.onClear}
        />
      </div>
    </div>
  )
}
