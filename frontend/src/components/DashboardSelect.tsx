import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown, Search } from 'lucide-react'

/** Show filter field when there are more than this many choices. */
export const DASHBOARD_SELECT_SEARCH_THRESHOLD = 7

export type DashboardSelectOption = {
  value: string
  label: string
  badges?: string[]
}

type Props = {
  id: string
  value: string
  onChange: (value: string) => void
  options: DashboardSelectOption[]
  disabled?: boolean
  className?: string
  /** Shown on the trigger when `value` is empty. */
  placeholder?: string
  /**
   * Combobox: always show the filter field and let Enter / a “Use …” row
   * commit a value that is not already in `options`.
   */
  allowCustom?: boolean
  /**
   * Combobox trigger is a text input. Focus opens the list; typing filters
   * options with a case-insensitive contains match and updates `value`.
   */
  editable?: boolean
  /** Panel list max height (Tailwind arbitrary value ok). */
  listMaxHeightClass?: string
  /** Target panel height in CSS pixels before clamping to the viewport. */
  listPreferredPx?: number
  size?: 'sm' | 'md'
}

function normalize(s: string): string {
  return s.toLowerCase()
}

function optionMatchesQuery(opt: DashboardSelectOption, q: string): boolean {
  if (!q) {
    return true
  }
  const n = normalize(q)
  return normalize(opt.label).includes(n) || normalize(opt.value).includes(n)
}

function isImeKey(e: KeyboardEvent): boolean {
  return e.nativeEvent.isComposing || e.keyCode === 229
}

export default function DashboardSelect({
  id,
  value,
  onChange,
  options,
  disabled = false,
  className = '',
  placeholder,
  allowCustom = false,
  editable = false,
  listMaxHeightClass = 'max-h-60',
  listPreferredPx = 240,
  size = 'md',
}: Props) {
  const listboxId = useId()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [coords, setCoords] = useState<{
    left: number
    width: number
    maxHeight: number
    top?: number
    bottom?: number
  }>({ top: 0, left: 0, width: 0, maxHeight: 240 })
  const [highlight, setHighlight] = useState(0)
  const triggerRef = useRef<HTMLElement | null>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)

  const showSearch =
    !editable && (allowCustom || options.length > DASHBOARD_SELECT_SEARCH_THRESHOLD)
  const filterQuery = editable ? value : query

  const filtered = useMemo(() => {
    const base =
      editable || showSearch ? options.filter((o) => optionMatchesQuery(o, filterQuery)) : options
    if (editable) {
      return base
    }
    const custom = query.trim()
    if (
      allowCustom &&
      custom &&
      !options.some((o) => o.value === custom) &&
      !base.some((o) => o.value === custom)
    ) {
      return [{ value: custom, label: `Use “${custom}”` }, ...base]
    }
    return base
  }, [allowCustom, editable, filterQuery, options, query, showSearch])

  const safeHighlight = filtered.length === 0 ? 0 : Math.min(highlight, filtered.length - 1)

  const selected = useMemo(() => options.find((o) => o.value === value), [options, value])
  const displayLabel = selected?.label ?? (value ? value : (placeholder ?? '—'))
  const displayBadges = selected?.badges ?? []

  const updatePosition = useCallback(() => {
    const el = triggerRef.current
    if (!el) {
      return
    }
    const r = el.getBoundingClientRect()
    const vw = window.innerWidth
    const vh = window.innerHeight
    const margin = 8
    const gap = 4
    const searchH = showSearch ? 40 : 0
    const preferred = listPreferredPx + searchH
    const width = Math.max(r.width, 160)
    let left = r.left
    if (left + width > vw - margin) {
      left = Math.max(margin, vw - margin - width)
    }
    if (left < margin) {
      left = margin
    }

    const spaceBelow = vh - r.bottom - gap - margin
    const spaceAbove = r.top - gap - margin
    const placeBelow = spaceBelow >= Math.min(preferred, 160) || spaceBelow >= spaceAbove

    if (placeBelow) {
      setCoords({
        top: r.bottom + gap,
        left,
        width,
        maxHeight: Math.max(72, Math.min(preferred, spaceBelow)),
      })
    } else {
      setCoords({
        bottom: vh - r.top + gap,
        left,
        width,
        maxHeight: Math.max(72, Math.min(preferred, spaceAbove)),
      })
    }
  }, [showSearch, listPreferredPx])

  useLayoutEffect(() => {
    if (!open) {
      return
    }
    updatePosition()
  }, [open, updatePosition, filtered.length, showSearch])

  useEffect(() => {
    if (!open) {
      return
    }
    const onScroll = () => updatePosition()
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onScroll)
    return () => {
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onScroll)
    }
  }, [open, updatePosition])

  const close = useCallback(() => {
    setOpen(false)
    setQuery('')
    setHighlight(0)
  }, [])

  const openMenu = useCallback(() => {
    if (!editable) {
      setQuery('')
    }
    setHighlight(0)
    setOpen(true)
    if (editable) {
      return
    }
    window.setTimeout(() => {
      if (showSearch) {
        searchRef.current?.focus()
      } else {
        listRef.current?.focus()
      }
    }, 0)
  }, [editable, showSearch])

  useEffect(() => {
    if (!open) {
      return
    }
    const onDoc = (e: MouseEvent) => {
      const t = e.target as Node
      if (triggerRef.current?.contains(t)) {
        return
      }
      const panel = listRef.current
      if (panel?.contains(t)) {
        return
      }
      close()
    }
    document.addEventListener('mousedown', onDoc)
    return () => document.removeEventListener('mousedown', onDoc)
  }, [open, close])

  const pick = useCallback(
    (v: string) => {
      onChange(v)
      close()
      triggerRef.current?.focus()
    },
    [close, onChange],
  )

  const onTriggerKeyDown = (e: KeyboardEvent) => {
    if (disabled) {
      return
    }
    if (e.key === 'ArrowDown' || e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      openMenu()
    }
  }

  const moveHighlight = useCallback(
    (delta: number) => {
      if (filtered.length === 0) {
        return
      }
      setHighlight((h) => {
        const cur = Math.min(h, filtered.length - 1)
        return (cur + delta + filtered.length) % filtered.length
      })
    },
    [filtered.length],
  )

  const onEditableKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (disabled || isImeKey(e)) {
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      close()
      return
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (!open) {
        openMenu()
      } else {
        moveHighlight(1)
      }
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (!open) {
        openMenu()
      } else {
        moveHighlight(-1)
      }
      return
    }
    if (e.key === 'Enter' && open) {
      e.preventDefault()
      const opt = filtered[safeHighlight]
      if (opt) {
        pick(opt.value)
      }
    }
  }

  const onPanelKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      close()
      triggerRef.current?.focus()
      return
    }
    if (filtered.length === 0) {
      return
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      moveHighlight(1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      moveHighlight(-1)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      const opt = filtered[safeHighlight]
      if (opt) {
        pick(opt.value)
      }
    }
  }

  const panel =
    open && typeof document !== 'undefined'
      ? createPortal(
          <div
            ref={listRef}
            role="listbox"
            id={listboxId}
            tabIndex={-1}
            aria-activedescendant={
              filtered[safeHighlight] ? `${id}-opt-${safeHighlight}` : undefined
            }
            onKeyDown={onPanelKeyDown}
            style={{
              position: 'fixed',
              top: coords.top,
              bottom: coords.bottom,
              left: coords.left,
              width: Math.max(coords.width, 160),
              maxHeight: coords.maxHeight,
              zIndex: 300,
            }}
            className="flex max-h-full flex-col overflow-hidden rounded-lg border border-slate-600/60 bg-slate-950 shadow-xl shadow-black/40"
          >
            {showSearch ? (
              <div className="flex items-center gap-2 border-b border-slate-700/60 px-2 py-1.5">
                <Search className="h-3.5 w-3.5 shrink-0 text-slate-500" aria-hidden />
                <input
                  ref={searchRef}
                  type="search"
                  value={query}
                  onChange={(e) => {
                    setQuery(e.target.value)
                    setHighlight(0)
                  }}
                  onKeyDown={(e) => {
                    if (isImeKey(e)) {
                      return
                    }
                    if (e.key === 'ArrowDown') {
                      e.preventDefault()
                      listRef.current?.focus()
                    } else if (e.key === 'ArrowUp') {
                      e.preventDefault()
                      listRef.current?.focus()
                    } else if (e.key === 'Enter') {
                      e.preventDefault()
                      const opt = filtered[safeHighlight]
                      if (opt) {
                        pick(opt.value)
                      }
                    } else if (e.key === 'Escape') {
                      e.preventDefault()
                      close()
                      triggerRef.current?.focus()
                    }
                  }}
                  placeholder={allowCustom ? 'Filter or type…' : 'Filter…'}
                  className="min-w-0 flex-1 bg-transparent text-sm text-slate-200 placeholder:text-slate-600 focus:outline-none"
                  aria-label="Filter options"
                />
              </div>
            ) : null}
            <div className={'min-h-0 flex-1 overflow-y-auto ' + listMaxHeightClass}>
              {filtered.length === 0 ? (
                <div className="px-3 py-2 text-sm text-slate-500">No matches</div>
              ) : (
                filtered.map((opt, i) => {
                  const active = i === safeHighlight
                  const sel = opt.value === value
                  return (
                    <button
                      key={`${i}-${opt.value || '__empty__'}`}
                      type="button"
                      role="option"
                      id={`${id}-opt-${i}`}
                      aria-selected={sel}
                      data-active={active || undefined}
                      className={
                        'flex w-full px-3 py-2 text-left text-sm transition-colors ' +
                        (sel
                          ? 'bg-slate-800/95 font-medium text-slate-50'
                          : active
                            ? 'bg-slate-800/90 text-slate-100'
                            : 'text-slate-200 hover:bg-slate-800/70')
                      }
                      onMouseEnter={() => setHighlight(i)}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => pick(opt.value)}
                    >
                      <span className="min-w-0 flex-1 truncate">{opt.label}</span>
                      {(opt.badges ?? []).map((badge) => (
                        <span
                          key={badge}
                          className="ml-2 shrink-0 rounded border border-cyan-500/30 bg-cyan-950/45 px-1.5 py-0.5 text-[10px] font-medium leading-tight text-cyan-100/90"
                        >
                          {badge}
                        </span>
                      ))}
                    </button>
                  )
                })
              )}
            </div>
          </div>,
          document.body,
        )
      : null

  const triggerSizeClass =
    size === 'sm' ? 'h-8 rounded-md px-2.5 text-xs' : 'rounded-lg px-3 py-2 text-sm'

  const chevronSizeClass = size === 'sm' ? 'h-3.5 w-3.5' : 'h-4 w-4'

  const chevron = (
    <ChevronDown
      className={
        chevronSizeClass +
        ' shrink-0 text-slate-500 transition-transform ' +
        (open ? 'rotate-180' : '')
      }
      aria-hidden
    />
  )

  if (editable) {
    return (
      <div className="relative">
        <input
          ref={(el) => {
            triggerRef.current = el
          }}
          id={id}
          type="text"
          role="combobox"
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
          value={value}
          placeholder={placeholder ?? ''}
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={listboxId}
          aria-autocomplete="list"
          onFocus={() => {
            if (!disabled) {
              setHighlight(0)
              setOpen(true)
            }
          }}
          onChange={(e) => {
            onChange(e.target.value)
            setHighlight(0)
            if (!open && !disabled) {
              setOpen(true)
            }
          }}
          onKeyDown={onEditableKeyDown}
          className={
            'w-full border border-slate-600/50 bg-slate-950/80 font-mono text-slate-200 placeholder:text-slate-500 focus:outline-none disabled:cursor-not-allowed disabled:opacity-50 ' +
            (size === 'sm'
              ? 'h-8 rounded-md py-0 pl-2.5 pr-7 text-xs'
              : 'rounded-lg py-2 pl-3 pr-8 text-sm') +
            ' ' +
            className
          }
        />
        <span className="pointer-events-none absolute inset-y-0 right-2 flex items-center">
          {chevron}
        </span>
        {panel}
      </div>
    )
  }

  return (
    <div className="relative">
      <button
        ref={(el) => {
          triggerRef.current = el
        }}
        type="button"
        id={id}
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={listboxId}
        onClick={() => {
          if (disabled) {
            return
          }
          if (open) {
            close()
          } else {
            openMenu()
          }
        }}
        onKeyDown={onTriggerKeyDown}
        className={
          'inline-flex w-full items-center justify-between gap-2 border border-slate-600/50 bg-slate-950/80 text-left text-slate-200 focus:outline-none disabled:cursor-not-allowed disabled:opacity-50 ' +
          triggerSizeClass +
          ' ' +
          className
        }
      >
        <span className="flex min-w-0 flex-1 items-center gap-1.5">
          <span className={'min-w-0 truncate' + (!selected && !value ? ' text-slate-500' : '')}>
            {displayLabel}
          </span>
          {displayBadges.map((badge) => (
            <span
              key={badge}
              className="shrink-0 rounded border border-cyan-500/30 bg-cyan-950/45 px-1.5 py-0.5 text-[10px] font-medium leading-tight text-cyan-100/90"
            >
              {badge}
            </span>
          ))}
        </span>
        {chevron}
      </button>
      {panel}
    </div>
  )
}
