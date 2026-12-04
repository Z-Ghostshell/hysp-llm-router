import { useState, type FormEvent, type KeyboardEvent } from 'react'
import type { PriceBinding, PriceRate, UsageRecord } from '../../api/client'
import {
  estimateRecordCost,
  findRateAt,
  formatUsd,
  type CostQueryTotals,
} from './usageCostEstimate'
import {
  formatDateTime,
  formatTokenCount,
  formatUsageAccount,
  type ApiKeyLabels,
} from './usageFormat'

type Props = {
  records: UsageRecord[]
  total: number
  limit: number
  offset: number
  keyLabels?: ApiKeyLabels
  bindings: PriceBinding[]
  rates: PriceRate[]
  queryTotals: CostQueryTotals | null
  queryTotalsLoading?: boolean
  onPageChange: (offset: number) => void
}

function clampPage(n: number, pages: number): number {
  if (!Number.isFinite(n)) return 1
  return Math.min(pages, Math.max(1, Math.trunc(n)))
}

function MoneyCell({ v }: { v: number | null }) {
  return <span className="tabular-nums text-slate-300">{formatUsd(v)}</span>
}

function TotalsStat({ label, value }: { label: string; value: number }) {
  return (
    <div className="min-w-[7rem]">
      <div className="text-[10px] uppercase tracking-wide text-slate-500">{label}</div>
      <div className="mt-0.5 font-mono text-sm tabular-nums text-cyan-100/90">
        {formatUsd(value)}
      </div>
    </div>
  )
}

export default function UsageCostEstimateTable({
  records,
  total,
  limit,
  offset,
  keyLabels,
  bindings,
  rates,
  queryTotals,
  queryTotalsLoading,
  onPageChange,
}: Props) {
  const page = Math.floor(offset / limit) + 1
  const pages = Math.max(1, Math.ceil(total / limit))
  const [pageInput, setPageInput] = useState(String(page))
  const [pageInputFocused, setPageInputFocused] = useState(false)

  const bindingMap = new Map(bindings.map((b) => [b.provider_id, b.collection_id]))

  const jumpToPage = (raw: string) => {
    const parsed = Number.parseInt(raw.trim(), 10)
    const next = clampPage(Number.isFinite(parsed) ? parsed : page, pages)
    setPageInput(String(next))
    const nextOffset = (next - 1) * limit
    if (nextOffset !== offset) onPageChange(nextOffset)
  }

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-sm font-medium leading-none text-slate-300">Cost estimate</h2>
        <p className="text-right text-sm leading-none tabular-nums text-slate-400">
          {total.toLocaleString()} total · page {page}/{pages}
        </p>
      </div>
      <div className="mt-3 rounded-lg border border-slate-700/50 bg-slate-950/40 px-3 py-2.5">
        {queryTotalsLoading && !queryTotals ? (
          <p className="text-xs text-slate-500">Computing query totals…</p>
        ) : queryTotals ? (
          <>
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              <TotalsStat label="All total" value={queryTotals.total} />
              <TotalsStat label="Input total" value={queryTotals.input} />
              <TotalsStat label="Input uncached" value={queryTotals.inputUncached} />
              <TotalsStat label="Input cached" value={queryTotals.inputCached} />
              <TotalsStat label="Output total" value={queryTotals.output} />
            </div>
            <p className="mt-2 text-[10px] text-slate-600">
              Query totals over {queryTotals.rows.toLocaleString()} record
              {queryTotals.rows === 1 ? '' : 's'}
              {queryTotals.pricedRows < queryTotals.rows
                ? ` · ${queryTotals.pricedRows.toLocaleString()} with at least one priced field`
                : ''}
              {queryTotalsLoading ? ' · refreshing…' : ''}
            </p>
          </>
        ) : (
          <p className="text-xs text-slate-500">No query totals yet.</p>
        )}
      </div>
      <div className="mt-3 overflow-x-auto">
        <table className="w-full min-w-[56rem] text-left text-xs">
          <thead>
            <tr className="border-b border-slate-700/80 text-slate-500">
              <th className="pb-2 pr-2 font-medium">Time</th>
              <th className="pb-2 pr-2 font-medium">Account</th>
              <th className="pb-2 pr-2 font-medium">Endpoint</th>
              <th className="pb-2 pr-2 font-medium">Provider</th>
              <th className="pb-2 pr-2 font-medium">Model</th>
              <th className="pb-2 pr-2 font-medium">In unc</th>
              <th className="pb-2 pr-2 font-medium">$</th>
              <th className="pb-2 pr-2 font-medium">In cache</th>
              <th className="pb-2 pr-2 font-medium">$</th>
              <th className="pb-2 pr-2 font-medium">Out</th>
              <th className="pb-2 font-medium">$</th>
            </tr>
          </thead>
          <tbody>
            {records.length === 0 ? (
              <tr>
                <td colSpan={11} className="py-8 text-center text-slate-500">
                  No records in range
                </td>
              </tr>
            ) : (
              records.map((rec) => {
                const account = formatUsageAccount(rec, keyLabels)
                const collectionId = rec.provider_id ? bindingMap.get(rec.provider_id) : undefined
                const rate =
                  collectionId && rec.upstream_model
                    ? findRateAt(rates, collectionId, rec.upstream_model, rec.created_at)
                    : null
                const est = estimateRecordCost(rec, rate)
                return (
                  <tr key={rec.id} className="border-b border-slate-800/60 text-slate-300">
                    <td className="py-2 pr-2 whitespace-nowrap">
                      {formatDateTime(rec.created_at)}
                    </td>
                    <td className="py-2 pr-2 max-w-[9rem] text-[11px]">
                      <span
                        className={
                          account.kind === 'legacy'
                            ? 'text-amber-300/90'
                            : account.kind === 'account'
                              ? 'font-mono text-cyan-200/90'
                              : 'text-slate-500'
                        }
                        title={account.secondary}
                      >
                        {account.primary}
                      </span>
                    </td>
                    <td className="py-2 pr-2 font-mono text-[11px]">{rec.endpoint}</td>
                    <td className="py-2 pr-2 font-mono text-[11px]">{rec.provider_id ?? '—'}</td>
                    <td className="py-2 pr-2 font-mono text-[11px]">
                      {rec.upstream_model ?? rec.logical_model ?? '—'}
                    </td>
                    <td className="py-2 pr-2 tabular-nums">
                      {formatTokenCount(est.inputUncachedTokens)}
                    </td>
                    <td className="py-2 pr-2">
                      <MoneyCell v={est.inputUncachedCost} />
                    </td>
                    <td className="py-2 pr-2 tabular-nums">
                      {formatTokenCount(est.inputCachedTokens)}
                    </td>
                    <td className="py-2 pr-2">
                      <MoneyCell v={est.inputCachedCost} />
                    </td>
                    <td className="py-2 pr-2 tabular-nums">{formatTokenCount(est.outputTokens)}</td>
                    <td className="py-2">
                      <MoneyCell v={est.outputCost} />
                    </td>
                  </tr>
                )
              })
            )}
          </tbody>
        </table>
      </div>
      {pages > 1 ? (
        <div className="mt-3 flex flex-wrap items-center justify-end gap-2 text-xs text-slate-400">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => onPageChange(Math.max(0, offset - limit))}
            className="rounded border border-slate-600 px-2 py-1 disabled:opacity-40"
          >
            Prev
          </button>
          <form
            className="flex items-center gap-1"
            onSubmit={(e: FormEvent) => {
              e.preventDefault()
              jumpToPage(pageInput)
            }}
          >
            <span>Page</span>
            <input
              className="w-12 rounded border border-slate-600 bg-slate-950 px-1 py-0.5 text-center tabular-nums text-slate-200"
              value={pageInputFocused ? pageInput : String(page)}
              onFocus={() => {
                setPageInputFocused(true)
                setPageInput(String(page))
              }}
              onBlur={() => {
                setPageInputFocused(false)
                jumpToPage(pageInput)
              }}
              onChange={(e) => setPageInput(e.target.value)}
              onKeyDown={(e: KeyboardEvent<HTMLInputElement>) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  jumpToPage(pageInput)
                }
              }}
            />
            <span>/ {pages}</span>
          </form>
          <button
            type="button"
            disabled={page >= pages}
            onClick={() => onPageChange(offset + limit)}
            className="rounded border border-slate-600 px-2 py-1 disabled:opacity-40"
          >
            Next
          </button>
        </div>
      ) : null}
    </div>
  )
}
