import { Fragment, useState, type FormEvent, type KeyboardEvent } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import type { UsageModality, UsageRecord } from '../../api/client'
import {
  formatDateTime,
  formatMs,
  formatTokenCount,
  formatUsageAccount,
  primaryUnitLabel,
  type ApiKeyLabels,
} from './usageFormat'

type Props = {
  modality: UsageModality
  records: UsageRecord[]
  total: number
  limit: number
  offset: number
  keyLabels?: ApiKeyLabels
  onPageChange: (offset: number) => void
}

function ValueCell({ v }: { v?: number | null }) {
  if (v == null) return <span className="text-slate-600">NULL</span>
  return <span className="tabular-nums">{formatTokenCount(v)}</span>
}

function clampPage(n: number, pages: number): number {
  if (!Number.isFinite(n)) return 1
  return Math.min(pages, Math.max(1, Math.trunc(n)))
}

export default function UsageRecordsTable({
  modality,
  records,
  total,
  limit,
  offset,
  keyLabels,
  onPageChange,
}: Props) {
  const [expanded, setExpanded] = useState<number | null>(null)
  const page = Math.floor(offset / limit) + 1
  const pages = Math.max(1, Math.ceil(total / limit))
  const [pageInput, setPageInput] = useState(String(page))
  const [pageInputFocused, setPageInputFocused] = useState(false)
  const showTokenCols = modality === 'lm' || modality === 'image'
  const showUnitCols = modality !== 'lm'
  const colSpan = 9 + (showTokenCols ? 2 : 0) + (showUnitCols ? 2 : 0)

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
        <h2 className="text-sm font-medium leading-none text-slate-300">Recent records</h2>
        <p className="text-right text-sm leading-none tabular-nums text-slate-400">
          {total.toLocaleString()} total · page {page}/{pages}
        </p>
      </div>
      <div className="mt-3 overflow-x-auto">
        <table className="w-full min-w-[48rem] text-left text-xs">
          <thead>
            <tr className="border-b border-slate-700/80 text-slate-500">
              <th className="pb-2 pr-2 font-medium" />
              <th className="pb-2 pr-2 font-medium">Time</th>
              <th className="pb-2 pr-2 font-medium">Account</th>
              <th className="pb-2 pr-2 font-medium">Endpoint</th>
              <th className="pb-2 pr-2 font-medium">Provider</th>
              <th className="pb-2 pr-2 font-medium">Model</th>
              <th className="pb-2 pr-2 font-medium">Status</th>
              {showTokenCols ? (
                <>
                  <th className="pb-2 pr-2 font-medium">In</th>
                  <th className="pb-2 pr-2 font-medium">Out</th>
                </>
              ) : null}
              {showUnitCols ? (
                <>
                  <th className="pb-2 pr-2 font-medium">{primaryUnitLabel(modality)}</th>
                  <th className="pb-2 pr-2 font-medium">Secondary</th>
                </>
              ) : null}
              <th className="pb-2 pr-2 font-medium">TTFB</th>
              <th className="pb-2 font-medium">Total</th>
            </tr>
          </thead>
          <tbody>
            {records.length === 0 ? (
              <tr>
                <td colSpan={colSpan} className="py-8 text-center text-slate-500">
                  No records in range
                </td>
              </tr>
            ) : (
              records.map((r) => {
                const account = formatUsageAccount(r, keyLabels)
                return (
                  <Fragment key={r.id}>
                    <tr className="border-b border-slate-800/80 text-slate-300 hover:bg-slate-800/30">
                      <td className="py-2 pr-2">
                        <button
                          type="button"
                          onClick={() => setExpanded(expanded === r.id ? null : r.id)}
                          className="text-slate-500 hover:text-cyan-300"
                          aria-label="Expand usage JSON"
                        >
                          {expanded === r.id ? (
                            <ChevronDown className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronRight className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </td>
                      <td className="py-2 pr-2 whitespace-nowrap">
                        {formatDateTime(r.created_at)}
                      </td>
                      <td className="py-2 pr-2 max-w-[9rem]">
                        <div
                          className={
                            account.kind === 'legacy'
                              ? 'text-amber-300/90'
                              : account.kind === 'account'
                                ? 'text-cyan-200/90'
                                : 'text-slate-500'
                          }
                          title={
                            account.kind === 'unknown'
                              ? 'Recorded before account tracking'
                              : account.secondary
                          }
                        >
                          <span className={account.kind === 'account' ? 'font-mono' : undefined}>
                            {account.primary}
                          </span>
                        </div>
                        {account.secondary ? (
                          <div className="mt-0.5 font-mono text-[10px] text-slate-500">
                            {account.secondary}
                          </div>
                        ) : null}
                      </td>
                      <td className="py-2 pr-2 font-mono">{r.endpoint}</td>
                      <td className="py-2 pr-2">{r.provider_id ?? '—'}</td>
                      <td className="py-2 pr-2 max-w-[8rem] truncate" title={r.logical_model ?? ''}>
                        {r.logical_model ?? '—'}
                      </td>
                      <td className="py-2 pr-2">
                        <span className={r.success ? 'text-emerald-400' : 'text-amber-400'}>
                          {r.status_code}
                        </span>
                      </td>
                      {showTokenCols ? (
                        <>
                          <td className="py-2 pr-2">
                            <ValueCell v={r.input_tokens} />
                          </td>
                          <td className="py-2 pr-2">
                            <ValueCell v={r.output_tokens} />
                          </td>
                        </>
                      ) : null}
                      {showUnitCols ? (
                        <>
                          <td className="py-2 pr-2">
                            <ValueCell v={r.units} />
                          </td>
                          <td className="py-2 pr-2">
                            <ValueCell v={r.unit_secondary} />
                          </td>
                        </>
                      ) : null}
                      <td className="py-2 pr-2 font-mono">{formatMs(r.ttfb_ms)}</td>
                      <td className="py-2 font-mono">{formatMs(r.total_ms)}</td>
                    </tr>
                    {expanded === r.id ? (
                      <tr className="border-b border-slate-800/80 bg-slate-950/50">
                        <td colSpan={colSpan} className="px-2 py-3">
                          <div className="font-mono text-[10px] text-slate-500">
                            request_id: {r.request_id} · modality: {r.modality}
                            {r.account_id ? ` · account_id: ${r.account_id}` : ''}
                            {r.api_key_id != null && r.api_key_id > 0
                              ? ` · api_key_id: ${r.api_key_id}`
                              : ''}
                          </div>
                          {r.usage_json != null ? (
                            <pre className="mt-2 max-h-40 overflow-auto rounded border border-slate-700 bg-slate-950 p-2 text-[10px] text-slate-400">
                              {JSON.stringify(r.usage_json, null, 2)}
                            </pre>
                          ) : (
                            <div className="mt-2 text-[10px] text-slate-600">No usage_json</div>
                          )}
                        </td>
                      </tr>
                    ) : null}
                  </Fragment>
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
          <label htmlFor="usage-records-page" className="sr-only">
            Go to page
          </label>
          <input
            id="usage-records-page"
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
