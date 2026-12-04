import { useState, type FormEvent, type KeyboardEvent } from 'react'
import type { DebugRecord } from '../../api/client'
import { formatDateTime, formatUsageAccount, type ApiKeyLabels } from '../usage/usageFormat'
import { formatBodyBytes } from './debugFormat'

type Props = {
  records: DebugRecord[]
  total: number
  limit: number
  offset: number
  keyLabels?: ApiKeyLabels
  onPageChange: (offset: number) => void
  onViewRequest: (record: DebugRecord) => void
  onViewResponse: (record: DebugRecord) => void
}

function clampPage(n: number, pages: number): number {
  if (!Number.isFinite(n)) return 1
  return Math.min(pages, Math.max(1, Math.trunc(n)))
}

export default function DebugRecordsTable({
  records,
  total,
  limit,
  offset,
  keyLabels,
  onPageChange,
  onViewRequest,
  onViewResponse,
}: Props) {
  const rows = records ?? []
  const page = Math.floor(offset / limit) + 1
  const pages = Math.max(1, Math.ceil(total / limit))
  const [pageInput, setPageInput] = useState(String(page))
  const [pageInputFocused, setPageInputFocused] = useState(false)

  const jumpToPage = (raw: string) => {
    const parsed = Number.parseInt(raw.trim(), 10)
    const next = clampPage(Number.isFinite(parsed) ? parsed : page, pages)
    setPageInput(String(next))
    const nextOffset = (next - 1) * limit
    if (nextOffset !== offset) onPageChange(nextOffset)
  }

  const onPageInputFocus = () => {
    setPageInputFocused(true)
    setPageInput(String(page))
  }

  const onPageInputBlur = () => {
    setPageInputFocused(false)
    jumpToPage(pageInput)
  }

  const onPageInputKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      jumpToPage(pageInput)
    }
  }

  const onPageInputSubmit = (e: FormEvent) => {
    e.preventDefault()
    jumpToPage(pageInput)
  }

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-sm font-medium leading-none text-slate-300">Failure records</h2>
        <p className="text-right text-sm leading-none tabular-nums text-slate-400">
          {total.toLocaleString()} total · page {page}/{pages}
        </p>
      </div>
      <div className="mt-3 overflow-x-auto">
        <table className="w-full min-w-[56rem] text-left text-xs">
          <thead>
            <tr className="border-b border-slate-700/80 text-slate-500">
              <th className="pb-2 pr-2 font-medium">Time</th>
              <th className="pb-2 pr-2 font-medium">Request ID</th>
              <th className="pb-2 pr-2 font-medium">Account</th>
              <th className="pb-2 pr-2 font-medium">Endpoint</th>
              <th className="pb-2 pr-2 font-medium">Provider</th>
              <th className="pb-2 pr-2 font-medium">Model</th>
              <th className="pb-2 pr-2 font-medium">Status</th>
              <th className="pb-2 pr-2 font-medium">Error</th>
              <th className="pb-2 pr-2 font-medium">Request</th>
              <th className="pb-2 font-medium">Response</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={10} className="py-8 text-center text-slate-500">
                  No debug records in range
                </td>
              </tr>
            ) : (
              rows.map((r) => {
                const account = formatUsageAccount(r, keyLabels)
                return (
                  <tr
                    key={r.id}
                    className="border-b border-slate-800/80 text-slate-300 hover:bg-slate-800/30"
                  >
                    <td className="py-2 pr-2 whitespace-nowrap">{formatDateTime(r.created_at)}</td>
                    <td className="py-2 pr-2 max-w-[10rem] truncate font-mono" title={r.request_id}>
                      {r.request_id}
                    </td>
                    <td className="py-2 pr-2 max-w-[8rem]">
                      <span
                        className={
                          account.kind === 'legacy'
                            ? 'text-amber-300/90'
                            : account.kind === 'account'
                              ? 'font-mono text-cyan-200/90'
                              : 'text-slate-500'
                        }
                      >
                        {account.primary}
                      </span>
                    </td>
                    <td className="py-2 pr-2 font-mono">{r.endpoint}</td>
                    <td className="py-2 pr-2">{r.provider_id ?? '—'}</td>
                    <td className="py-2 pr-2 max-w-[8rem] truncate" title={r.logical_model ?? ''}>
                      {r.logical_model ?? '—'}
                    </td>
                    <td className="py-2 pr-2">
                      <span
                        className={
                          r.status_code >= 200 && r.status_code < 300
                            ? 'text-emerald-400'
                            : 'text-amber-400'
                        }
                      >
                        {r.status_code}
                      </span>
                    </td>
                    <td
                      className="py-2 pr-2 max-w-[12rem] truncate text-rose-300/90"
                      title={r.error ?? ''}
                    >
                      {r.error ?? '—'}
                    </td>
                    <td className="py-2 pr-2">
                      <button
                        type="button"
                        onClick={() => onViewRequest(r)}
                        disabled={r.request_body_bytes <= 0}
                        className="font-mono text-cyan-300 hover:text-cyan-200 disabled:text-slate-600"
                      >
                        {formatBodyBytes(r.request_body_bytes)}
                        {r.request_truncated ? ' *' : ''}
                      </button>
                    </td>
                    <td className="py-2">
                      <button
                        type="button"
                        onClick={() => onViewResponse(r)}
                        disabled={r.response_body_bytes <= 0}
                        className="font-mono text-cyan-300 hover:text-cyan-200 disabled:text-slate-600"
                      >
                        {formatBodyBytes(r.response_body_bytes)}
                        {r.response_truncated ? ' *' : ''}
                      </button>
                    </td>
                  </tr>
                )
              })
            )}
          </tbody>
        </table>
      </div>
      <div className="mt-3 flex flex-wrap items-center justify-end gap-1.5">
        <button
          type="button"
          disabled={offset <= 0}
          onClick={() => onPageChange(Math.max(0, offset - limit))}
          className="inline-flex h-7 items-center rounded border border-slate-600 px-2.5 text-xs text-slate-400 hover:border-slate-500 hover:text-slate-200 disabled:opacity-40"
        >
          Prev
        </button>
        <form
          className="flex items-center gap-1.5 text-xs text-slate-400"
          onSubmit={onPageInputSubmit}
        >
          <label htmlFor="debug-records-page" className="sr-only">
            Go to page
          </label>
          <input
            id="debug-records-page"
            type="number"
            min={1}
            max={pages}
            inputMode="numeric"
            value={pageInputFocused ? pageInput : String(page)}
            onChange={(e) => setPageInput(e.target.value)}
            onFocus={onPageInputFocus}
            onBlur={onPageInputBlur}
            onKeyDown={onPageInputKeyDown}
            className="h-7 w-14 rounded border border-slate-600 bg-slate-950 px-1.5 text-center font-mono text-xs text-slate-200 tabular-nums"
          />
          <span className="tabular-nums text-slate-500">/ {pages}</span>
        </form>
        <button
          type="button"
          disabled={offset + limit >= total}
          onClick={() => onPageChange(offset + limit)}
          className="inline-flex h-7 items-center rounded border border-slate-600 px-2.5 text-xs text-slate-400 hover:border-slate-500 hover:text-slate-200 disabled:opacity-40"
        >
          Next
        </button>
      </div>
    </div>
  )
}
