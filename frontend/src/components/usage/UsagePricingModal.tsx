import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Download, Loader2, Upload } from 'lucide-react'
import {
  deletePriceBinding,
  deletePriceCollection,
  deletePriceRateSeries,
  downloadPriceConfig,
  fetchLatestPriceRates,
  fetchPriceBindings,
  fetchPriceCollections,
  fetchPriceRateHistory,
  importPriceConfig,
  seedPriceDefaults,
  updatePriceRate,
  upsertLatestPriceRate,
  upsertPriceBinding,
  upsertPriceCollection,
  type DashboardApiEnv,
  type PriceBinding,
  type PriceCollection,
  type PriceRate,
} from '../../api/client'
import Modal from '../ui/Modal'
import ConfirmDialog from '../ui/ConfirmDialog'
import DashboardSelect from '../DashboardSelect'
import { formatDateTime } from './usageFormat'
import { dateTimeLocalToRFC3339, toDateTimeLocalValue } from './usageManageConstants'

type Props = {
  open: boolean
  routerBaseURL: string
  apiEnv: DashboardApiEnv
  providerIds: string[]
  onClose: () => void
}

type Tab = 'collections' | 'rates' | 'bindings' | 'seed'

function parseNullableNumber(raw: string): number | null {
  const t = raw.trim()
  if (t === '' || t.toLowerCase() === 'null' || t === '—') return null
  const n = Number(t)
  if (!Number.isFinite(n)) throw new Error(`invalid number: ${raw}`)
  return n
}

function priceField(v: number | null | undefined): string {
  if (v == null) return ''
  return String(v)
}

export default function UsagePricingModal({
  open,
  routerBaseURL,
  apiEnv,
  providerIds,
  onClose,
}: Props) {
  const [tab, setTab] = useState<Tab>('collections')
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [banner, setBanner] = useState<string | null>(null)

  const [collections, setCollections] = useState<PriceCollection[]>([])
  const [selectedCollection, setSelectedCollection] = useState('')
  const [newColId, setNewColId] = useState('')
  const [newColName, setNewColName] = useState('')

  const [rates, setRates] = useState<PriceRate[]>([])
  const [editModel, setEditModel] = useState('')
  const [editInU, setEditInU] = useState('')
  const [editInC, setEditInC] = useState('')
  const [editOutU, setEditOutU] = useState('')
  const [editOutC, setEditOutC] = useState('')
  const [editImgInU, setEditImgInU] = useState('')
  const [editImgInC, setEditImgInC] = useState('')
  const [editImgOut, setEditImgOut] = useState('')
  const [history, setHistory] = useState<PriceRate[]>([])
  const [historyModel, setHistoryModel] = useState('')
  const [editingHistoryRate, setEditingHistoryRate] = useState<PriceRate | null>(null)
  const [editFromDraft, setEditFromDraft] = useState('')
  const [editHistInU, setEditHistInU] = useState('')
  const [editHistInC, setEditHistInC] = useState('')
  const [editHistOutU, setEditHistOutU] = useState('')
  const [editHistOutC, setEditHistOutC] = useState('')
  const [editHistImgInU, setEditHistImgInU] = useState('')
  const [editHistImgInC, setEditHistImgInC] = useState('')
  const [editHistImgOut, setEditHistImgOut] = useState('')
  const [historySaveBusy, setHistorySaveBusy] = useState(false)
  const [historyEditErr, setHistoryEditErr] = useState<string | null>(null)

  const [bindings, setBindings] = useState<PriceBinding[]>([])
  const [bindProvider, setBindProvider] = useState('')
  const [bindCollection, setBindCollection] = useState('')
  const [deleteCollectionId, setDeleteCollectionId] = useState<string | null>(null)
  const [deleteBusy, setDeleteBusy] = useState(false)
  const [deleteRateModel, setDeleteRateModel] = useState<string | null>(null)
  const [syncBusy, setSyncBusy] = useState(false)
  const [importPending, setImportPending] = useState<{ name: string; body: unknown } | null>(null)
  const [pruneMissingRates, setPruneMissingRates] = useState(false)
  const importFileRef = useRef<HTMLInputElement>(null)

  const reload = useCallback(async () => {
    setLoading(true)
    setErr(null)
    try {
      const [cols, binds] = await Promise.all([
        fetchPriceCollections(routerBaseURL, { apiEnv }),
        fetchPriceBindings(routerBaseURL, { apiEnv }),
      ])
      setCollections(cols)
      setBindings(binds)
      setSelectedCollection((prev) => {
        if (prev && cols.some((c) => c.id === prev)) return prev
        return cols[0]?.id ?? ''
      })
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [routerBaseURL, apiEnv])

  const reloadRates = useCallback(
    async (collectionId: string) => {
      if (!collectionId) {
        setRates([])
        return
      }
      const list = await fetchLatestPriceRates(routerBaseURL, {
        collectionId,
        apiEnv,
      })
      setRates(list)
    },
    [routerBaseURL, apiEnv],
  )

  useEffect(() => {
    if (!open) return
    // eslint-disable-next-line react-hooks/set-state-in-effect -- load pricing on open
    void reload()
  }, [open, reload])

  useEffect(() => {
    if (!open || !selectedCollection) return
    // eslint-disable-next-line react-hooks/set-state-in-effect -- load rates when collection changes
    void reloadRates(selectedCollection).catch((e) =>
      setErr(e instanceof Error ? e.message : String(e)),
    )
  }, [open, selectedCollection, reloadRates])

  const onSaveCollection = async () => {
    setErr(null)
    setBanner(null)
    try {
      await upsertPriceCollection(
        routerBaseURL,
        { id: newColId.trim(), display_name: newColName.trim() },
        { apiEnv },
      )
      setNewColId('')
      setNewColName('')
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const onDeleteCollection = async () => {
    const id = deleteCollectionId
    if (!id) return
    setErr(null)
    setBanner(null)
    setDeleteBusy(true)
    try {
      const res = await deletePriceCollection(routerBaseURL, id, { apiEnv })
      if (selectedCollection === id) setSelectedCollection('')
      setBanner(`Deleted ${id} (−${res.rates_deleted} rates, −${res.bindings_deleted} bindings).`)
      setDeleteCollectionId(null)
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setDeleteBusy(false)
    }
  }

  const selectRateForEdit = (r: PriceRate) => {
    setEditModel(r.upstream_model)
    setEditInU(priceField(r.input_uncached_per_mtok))
    setEditInC(priceField(r.input_cached_per_mtok))
    setEditOutU(priceField(r.output_uncached_per_mtok))
    setEditOutC(priceField(r.output_cached_per_mtok))
    setEditImgInU(priceField(r.image_input_uncached_per_mtok))
    setEditImgInC(priceField(r.image_input_cached_per_mtok))
    setEditImgOut(priceField(r.image_output_per_mtok))
  }

  const onSaveRate = async () => {
    if (!selectedCollection || !editModel.trim()) return
    setErr(null)
    setBanner(null)
    try {
      await upsertLatestPriceRate(
        routerBaseURL,
        {
          collection_id: selectedCollection,
          upstream_model: editModel.trim(),
          input_uncached_per_mtok: parseNullableNumber(editInU),
          input_cached_per_mtok: parseNullableNumber(editInC),
          output_uncached_per_mtok: parseNullableNumber(editOutU),
          output_cached_per_mtok: parseNullableNumber(editOutC),
          image_input_uncached_per_mtok: parseNullableNumber(editImgInU),
          image_input_cached_per_mtok: parseNullableNumber(editImgInC),
          image_output_per_mtok: parseNullableNumber(editImgOut),
        },
        { apiEnv },
      )
      await reloadRates(selectedCollection)
      if (historyModel === editModel.trim()) {
        setHistory(
          await fetchPriceRateHistory(routerBaseURL, selectedCollection, editModel.trim(), {
            apiEnv,
          }),
        )
      }
      setBanner('Saved as a new rate version (previous window closed).')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const onShowHistory = async (model: string) => {
    if (!selectedCollection) return
    setErr(null)
    setHistoryModel(model)
    setEditingHistoryRate(null)
    try {
      setHistory(await fetchPriceRateHistory(routerBaseURL, selectedCollection, model, { apiEnv }))
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const openEditHistoryFrom = (rate: PriceRate) => {
    setHistoryEditErr(null)
    setEditingHistoryRate(rate)
    setEditFromDraft(toDateTimeLocalValue(new Date(rate.effective_from)))
    setEditHistInU(priceField(rate.input_uncached_per_mtok))
    setEditHistInC(priceField(rate.input_cached_per_mtok))
    setEditHistOutU(priceField(rate.output_uncached_per_mtok))
    setEditHistOutC(priceField(rate.output_cached_per_mtok))
    setEditHistImgInU(priceField(rate.image_input_uncached_per_mtok))
    setEditHistImgInC(priceField(rate.image_input_cached_per_mtok))
    setEditHistImgOut(priceField(rate.image_output_per_mtok))
  }

  const onSaveHistoryFrom = async () => {
    if (!editingHistoryRate || !editFromDraft) return
    setHistoryEditErr(null)
    setBanner(null)
    setHistorySaveBusy(true)
    try {
      const updated = await updatePriceRate(
        routerBaseURL,
        {
          id: editingHistoryRate.id,
          effective_from: dateTimeLocalToRFC3339(editFromDraft),
          input_uncached_per_mtok: parseNullableNumber(editHistInU),
          input_cached_per_mtok: parseNullableNumber(editHistInC),
          output_uncached_per_mtok: parseNullableNumber(editHistOutU),
          output_cached_per_mtok: parseNullableNumber(editHistOutC),
          image_input_uncached_per_mtok: parseNullableNumber(editHistImgInU),
          image_input_cached_per_mtok: parseNullableNumber(editHistImgInC),
          image_output_per_mtok: parseNullableNumber(editHistImgOut),
        },
        { apiEnv },
      )
      if (selectedCollection && historyModel) {
        setHistory(
          await fetchPriceRateHistory(routerBaseURL, selectedCollection, historyModel, {
            apiEnv,
          }),
        )
        await reloadRates(selectedCollection)
      } else {
        setHistory((prev) => prev.map((h) => (h.id === updated.id ? updated : h)))
      }
      setBanner(`Updated rate #${updated.id} (previous end adjusted if from changed).`)
      setEditingHistoryRate(null)
    } catch (e) {
      setHistoryEditErr(e instanceof Error ? e.message : String(e))
    } finally {
      setHistorySaveBusy(false)
    }
  }

  const onSaveBinding = async () => {
    setErr(null)
    setBanner(null)
    try {
      await upsertPriceBinding(
        routerBaseURL,
        {
          provider_id: bindProvider.trim(),
          collection_id: bindCollection.trim() || selectedCollection,
        },
        { apiEnv },
      )
      setBindProvider('')
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const onDeleteBinding = async (providerId: string) => {
    setErr(null)
    try {
      await deletePriceBinding(routerBaseURL, providerId, { apiEnv })
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const onSeed = async () => {
    setErr(null)
    setBanner(null)
    try {
      const res = await seedPriceDefaults(routerBaseURL, { apiEnv })
      setBanner(
        `Seeded defaults (bootstrap only — not billing SoT): +${res.collections_created} collections, +${res.rates_created} rates, +${res.bindings_created} bindings.`,
      )
      await reload()
      if (selectedCollection) await reloadRates(selectedCollection)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const onExport = async () => {
    setErr(null)
    setBanner(null)
    setSyncBusy(true)
    try {
      await downloadPriceConfig(routerBaseURL, { apiEnv })
      setBanner('Downloaded pricing JSON (collections, latest rates, bindings).')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setSyncBusy(false)
    }
  }

  const onPickImportFile = async (file: File | undefined) => {
    if (!file) return
    setErr(null)
    setBanner(null)
    try {
      const text = await file.text()
      const body: unknown = JSON.parse(text)
      if (typeof body !== 'object' || body == null || Array.isArray(body)) {
        throw new Error('JSON must be an object with a collections array')
      }
      setPruneMissingRates(false)
      setImportPending({ name: file.name, body })
    } catch (e) {
      setErr(e instanceof Error ? e.message : `Invalid JSON: ${String(e)}`)
    } finally {
      if (importFileRef.current) importFileRef.current.value = ''
    }
  }

  const onConfirmImport = async () => {
    if (!importPending) return
    setErr(null)
    setBanner(null)
    setSyncBusy(true)
    try {
      const fileName = importPending.name
      const res = await importPriceConfig(routerBaseURL, importPending.body, {
        apiEnv,
        pruneMissingRates,
      })
      setImportPending(null)
      setBanner(
        `Imported ${fileName}: ${res.collections_upserted} collections, +${res.rates_created} models, ${res.rates_updated} price bumps, ${res.rates_unchanged} unchanged, −${res.rates_pruned} pruned, ${res.bindings_upserted} bindings.`,
      )
      await reload()
      if (selectedCollection) await reloadRates(selectedCollection)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setSyncBusy(false)
    }
  }

  const onDeleteRateSeries = async () => {
    const model = deleteRateModel
    if (!model || !selectedCollection) return
    setErr(null)
    setBanner(null)
    setDeleteBusy(true)
    try {
      const res = await deletePriceRateSeries(routerBaseURL, selectedCollection, model, { apiEnv })
      if (historyModel === model) {
        setHistoryModel('')
        setHistory([])
        setEditingHistoryRate(null)
      }
      if (editModel === model) {
        setEditModel('')
        setEditInU('')
        setEditInC('')
        setEditOutU('')
        setEditOutC('')
      }
      setBanner(`Removed ${model} (−${res.rates_deleted} rate versions).`)
      setDeleteRateModel(null)
      await reloadRates(selectedCollection)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setDeleteBusy(false)
    }
  }

  const providerSelectOptions = useMemo(
    () =>
      Array.from(new Set([...providerIds, ...bindings.map((b) => b.provider_id)].filter(Boolean)))
        .sort()
        .map((p) => ({ value: p, label: p })),
    [providerIds, bindings],
  )

  const collectionSelectOptions = useMemo(
    () =>
      collections.map((c) => ({
        value: c.id,
        label: c.id,
        badges: c.display_name && c.display_name !== c.id ? [c.display_name] : undefined,
      })),
    [collections],
  )

  const tabBtn = (id: Tab, label: string) => (
    <button
      key={id}
      type="button"
      onClick={() => setTab(id)}
      className={
        'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ' +
        (tab === id
          ? 'border-cyan-500/40 bg-cyan-950/40 text-cyan-100'
          : 'border-slate-600/60 text-slate-400 hover:border-slate-500 hover:text-slate-200')
      }
    >
      {label}
    </button>
  )

  const inputClass =
    'w-full rounded-md border border-slate-600 bg-slate-950 px-2 py-1.5 font-mono text-xs text-slate-100'

  return (
    <>
      <Modal
        open={open}
        title="Usage pricing"
        onClose={onClose}
        maxWidth="4xl"
        layout="fill"
        headerExtra={
          loading ? (
            <span className="inline-flex items-center gap-1.5 text-xs font-normal text-slate-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin text-cyan-400" />
              Loading…
            </span>
          ) : null
        }
      >
        <div className="flex min-h-0 flex-1 flex-col gap-4">
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap gap-2">
              {tabBtn('collections', 'Collections')}
              {tabBtn('rates', 'Rates')}
              {tabBtn('bindings', 'Bindings')}
              {tabBtn('seed', 'Seed defaults')}
            </div>
            <div className="flex flex-wrap gap-2">
              <input
                ref={importFileRef}
                type="file"
                accept="application/json,.json"
                className="hidden"
                onChange={(e) => void onPickImportFile(e.target.files?.[0])}
              />
              <button
                type="button"
                disabled={syncBusy}
                onClick={() => void onExport()}
                className="inline-flex items-center gap-1.5 rounded-md border border-slate-600/60 px-2.5 py-1 text-xs text-slate-300 hover:border-slate-500 hover:text-slate-100 disabled:opacity-50"
              >
                <Download className="h-3.5 w-3.5" />
                Export JSON
              </button>
              <button
                type="button"
                disabled={syncBusy}
                onClick={() => importFileRef.current?.click()}
                className="inline-flex items-center gap-1.5 rounded-md border border-slate-600/60 px-2.5 py-1 text-xs text-slate-300 hover:border-slate-500 hover:text-slate-100 disabled:opacity-50"
              >
                <Upload className="h-3.5 w-3.5" />
                Import JSON
              </button>
            </div>
          </div>

          {err ? (
            <div className="shrink-0 rounded-md border border-rose-500/30 bg-rose-950/20 px-3 py-2 text-xs text-rose-200">
              {err}
            </div>
          ) : null}
          {banner ? (
            <div className="shrink-0 rounded-md border border-cyan-500/25 bg-cyan-950/20 px-3 py-2 text-xs text-cyan-100/90">
              {banner}
            </div>
          ) : null}

          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            {tab === 'collections' ? (
              <div className="flex min-h-0 flex-1 flex-col gap-3">
                <p className="shrink-0 text-xs text-slate-500">
                  Named price catalogs (platform tariffs). Multiple provider accounts can share one
                  collection via bindings.
                </p>
                <ul className="min-h-0 flex-1 overflow-y-auto rounded-md border border-slate-700/60 bg-slate-950/50 text-xs">
                  {collections.length === 0 ? (
                    <li className="px-3 py-4 text-slate-500">
                      No collections yet — seed defaults or create one.
                    </li>
                  ) : (
                    collections.map((c) => (
                      <li
                        key={c.id}
                        className={
                          'flex cursor-pointer items-center justify-between gap-2 border-b border-slate-800/80 px-3 py-2 last:border-0 ' +
                          (selectedCollection === c.id ? 'bg-cyan-950/30' : 'hover:bg-slate-900')
                        }
                        onClick={() => setSelectedCollection(c.id)}
                      >
                        <span className="min-w-0 flex-1 truncate">
                          <span className="font-mono text-slate-200">{c.id}</span>
                          <span className="ml-2 text-slate-400">{c.display_name}</span>
                        </span>
                        <button
                          type="button"
                          className="shrink-0 text-rose-400/90 hover:underline"
                          onClick={(e) => {
                            e.stopPropagation()
                            setDeleteCollectionId(c.id)
                          }}
                        >
                          Delete
                        </button>
                      </li>
                    ))
                  )}
                </ul>
                <div className="grid shrink-0 gap-2 sm:grid-cols-3">
                  <input
                    className={inputClass}
                    placeholder="collection id"
                    value={newColId}
                    onChange={(e) => setNewColId(e.target.value)}
                  />
                  <input
                    className={inputClass}
                    placeholder="display name"
                    value={newColName}
                    onChange={(e) => setNewColName(e.target.value)}
                  />
                  <button
                    type="button"
                    onClick={() => void onSaveCollection()}
                    disabled={!newColId.trim() || !newColName.trim()}
                    className="rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-1.5 text-xs text-cyan-100 disabled:opacity-50"
                  >
                    Create / update
                  </button>
                </div>
              </div>
            ) : null}

            {tab === 'rates' ? (
              <div className="flex min-h-0 flex-1 flex-col gap-3">
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  <label className="text-xs text-slate-400" htmlFor="pricing-rates-collection">
                    Collection
                  </label>
                  <div className="min-w-56">
                    <DashboardSelect
                      id="pricing-rates-collection"
                      size="sm"
                      value={selectedCollection}
                      onChange={setSelectedCollection}
                      options={[{ value: '', label: '—' }, ...collectionSelectOptions]}
                      className="font-mono"
                    />
                  </div>
                </div>
                <div className="min-h-0 flex-1 overflow-auto rounded-md border border-slate-700/60">
                  <table className="w-full min-w-[40rem] text-left text-xs">
                    <thead>
                      <tr className="border-b border-slate-700 text-slate-500">
                        <th className="px-2 py-1.5 font-medium">upstream_model</th>
                        <th className="px-2 py-1.5 font-medium">in unc</th>
                        <th className="px-2 py-1.5 font-medium">in cache</th>
                        <th className="px-2 py-1.5 font-medium">out unc</th>
                        <th className="px-2 py-1.5 font-medium">out cache</th>
                        <th className="px-2 py-1.5 font-medium">img in</th>
                        <th className="px-2 py-1.5 font-medium">img cache</th>
                        <th className="px-2 py-1.5 font-medium">img out</th>
                        <th className="px-2 py-1.5 font-medium" />
                      </tr>
                    </thead>
                    <tbody>
                      {rates.map((r) => (
                        <tr key={r.id} className="border-b border-slate-800/80 text-slate-300">
                          <td className="px-2 py-1.5 font-mono">{r.upstream_model}</td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.input_uncached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.input_cached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.output_uncached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.output_cached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.image_input_uncached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.image_input_cached_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 tabular-nums">
                            {r.image_output_per_mtok ?? '—'}
                          </td>
                          <td className="px-2 py-1.5 text-right whitespace-nowrap">
                            <button
                              type="button"
                              className="text-cyan-400 hover:underline"
                              onClick={() => selectRateForEdit(r)}
                            >
                              Edit
                            </button>
                            {' · '}
                            <button
                              type="button"
                              className="text-slate-400 hover:underline"
                              onClick={() => void onShowHistory(r.upstream_model)}
                            >
                              History
                            </button>
                            {' · '}
                            <button
                              type="button"
                              className="text-rose-400/90 hover:underline"
                              onClick={() => setDeleteRateModel(r.upstream_model)}
                            >
                              Remove
                            </button>
                          </td>
                        </tr>
                      ))}
                      {rates.length === 0 ? (
                        <tr>
                          <td colSpan={9} className="px-2 py-4 text-center text-slate-500">
                            No latest rates for this collection
                          </td>
                        </tr>
                      ) : null}
                    </tbody>
                  </table>
                </div>
                <div className="shrink-0 space-y-2 rounded-md border border-slate-700/50 bg-slate-950/40 p-3">
                  <p className="text-xs font-medium text-slate-300">
                    Edit / add rate (USD per 1M tokens; blank = null). Save creates a new version.
                  </p>
                  <div className="grid gap-2 sm:grid-cols-4">
                    <input
                      className={inputClass}
                      placeholder="upstream_model"
                      value={editModel}
                      onChange={(e) => setEditModel(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="input uncached"
                      value={editInU}
                      onChange={(e) => setEditInU(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="input cached"
                      value={editInC}
                      onChange={(e) => setEditInC(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="output uncached"
                      value={editOutU}
                      onChange={(e) => setEditOutU(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="output cached"
                      value={editOutC}
                      onChange={(e) => setEditOutC(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="image input"
                      value={editImgInU}
                      onChange={(e) => setEditImgInU(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="image cached"
                      value={editImgInC}
                      onChange={(e) => setEditImgInC(e.target.value)}
                    />
                    <input
                      className={inputClass}
                      placeholder="image output"
                      value={editImgOut}
                      onChange={(e) => setEditImgOut(e.target.value)}
                    />
                  </div>
                  <button
                    type="button"
                    onClick={() => void onSaveRate()}
                    disabled={!selectedCollection || !editModel.trim()}
                    className="rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-1.5 text-xs text-cyan-100 disabled:opacity-50"
                  >
                    Save version
                  </button>
                </div>
                {historyModel ? (
                  <div className="shrink-0 space-y-1">
                    <p className="text-xs text-slate-400">History · {historyModel}</p>
                    <ul className="max-h-28 overflow-y-auto rounded-md border border-slate-700/60 bg-slate-950/50 text-xs text-slate-400">
                      {history.map((h) => (
                        <li
                          key={h.id}
                          className="flex items-center gap-2 border-b border-slate-800/80 px-3 py-1.5 last:border-0"
                        >
                          <span className="min-w-0 flex-1 truncate">
                            {formatDateTime(h.effective_from)} →{' '}
                            {h.effective_to ? formatDateTime(h.effective_to) : 'latest'} · in{' '}
                            {h.input_uncached_per_mtok ?? '—'} / out{' '}
                            {h.output_uncached_per_mtok ?? '—'} / img{' '}
                            {h.image_output_per_mtok ?? '—'}
                          </span>
                          <button
                            type="button"
                            className="shrink-0 text-cyan-400/90 hover:underline"
                            onClick={() => openEditHistoryFrom(h)}
                          >
                            Edit
                          </button>
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}
              </div>
            ) : null}

            {tab === 'bindings' ? (
              <div className="flex min-h-0 flex-1 flex-col gap-3">
                <p className="shrink-0 text-xs text-slate-500">
                  Map each provider account to a collection. Multiple providers may share the same
                  catalog.
                </p>
                <ul className="min-h-0 flex-1 overflow-y-auto rounded-md border border-slate-700/60 bg-slate-950/50 text-xs">
                  {bindings.length === 0 ? (
                    <li className="px-3 py-4 text-slate-500">No bindings</li>
                  ) : (
                    bindings.map((b) => (
                      <li
                        key={b.provider_id}
                        className="flex items-center justify-between gap-2 border-b border-slate-800/80 px-3 py-2 last:border-0"
                      >
                        <span>
                          <span className="font-mono text-slate-200">{b.provider_id}</span>
                          <span className="text-slate-500"> → </span>
                          <span className="font-mono text-cyan-300/90">{b.collection_id}</span>
                        </span>
                        <button
                          type="button"
                          className="text-rose-400/90 hover:underline"
                          onClick={() => void onDeleteBinding(b.provider_id)}
                        >
                          Remove
                        </button>
                      </li>
                    ))
                  )}
                </ul>
                <div className="grid shrink-0 gap-2 sm:grid-cols-3 sm:items-center">
                  <DashboardSelect
                    id="pricing-bind-provider"
                    size="sm"
                    value={bindProvider}
                    onChange={setBindProvider}
                    options={providerSelectOptions}
                    placeholder="provider_id"
                    allowCustom
                    className="font-mono"
                  />
                  <DashboardSelect
                    id="pricing-bind-collection"
                    size="sm"
                    value={bindCollection || selectedCollection}
                    onChange={setBindCollection}
                    options={collectionSelectOptions}
                    placeholder="collection"
                    disabled={collectionSelectOptions.length === 0}
                    className="font-mono"
                  />
                  <button
                    type="button"
                    onClick={() => void onSaveBinding()}
                    disabled={!bindProvider.trim() || (!bindCollection && !selectedCollection)}
                    className="rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-1.5 text-xs text-cyan-100 disabled:opacity-50"
                  >
                    Upsert binding
                  </button>
                </div>
              </div>
            ) : null}

            {tab === 'seed' ? (
              <div className="min-h-0 flex-1 space-y-3 overflow-y-auto">
                <div className="rounded-md border border-amber-500/25 bg-amber-950/20 px-3 py-2 text-xs text-amber-100/90">
                  Embedded YAML values are bootstrap defaults only — not a billing source of truth.
                  Seed inserts missing collections, rate series, and bindings; new rates start at
                  1970-01-01 so they cover all history. It never overwrites edited history or
                  existing bindings.
                </div>
                <button
                  type="button"
                  onClick={() => void onSeed()}
                  className="rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-1.5 text-xs text-cyan-100"
                >
                  Seed missing defaults
                </button>
              </div>
            ) : null}
          </div>
        </div>
      </Modal>
      <ConfirmDialog
        open={deleteCollectionId != null}
        title="Delete collection"
        variant="danger"
        confirmLabel="Delete"
        busy={deleteBusy}
        message={
          <>
            <p>
              Delete collection{' '}
              <code className="font-mono text-cyan-300">{deleteCollectionId ?? ''}</code>?
            </p>
            <p className="mt-2 text-slate-400">
              This also removes its rates and any provider bindings to it.
            </p>
          </>
        }
        onConfirm={() => void onDeleteCollection()}
        onCancel={() => {
          if (!deleteBusy) setDeleteCollectionId(null)
        }}
      />
      <ConfirmDialog
        open={deleteRateModel != null}
        title="Remove model rates"
        variant="danger"
        confirmLabel="Remove"
        busy={deleteBusy}
        message={
          <>
            <p>
              Remove <code className="font-mono text-cyan-300">{deleteRateModel ?? ''}</code> from{' '}
              <code className="font-mono text-cyan-300">{selectedCollection}</code>?
            </p>
            <p className="mt-2 text-slate-400">
              This deletes every rate version for this model in the collection. Historical cost
              estimates for it will no longer resolve.
            </p>
          </>
        }
        onConfirm={() => void onDeleteRateSeries()}
        onCancel={() => {
          if (!deleteBusy) setDeleteRateModel(null)
        }}
      />
      <ConfirmDialog
        open={importPending != null}
        title="Import pricing JSON"
        confirmLabel="Import"
        busy={syncBusy}
        message={
          <>
            <p>
              Apply <code className="font-mono text-cyan-300">{importPending?.name ?? ''}</code> to
              this environment?
            </p>
            <p className="mt-2 text-slate-400">
              Collections and bindings in the file are upserted. New models cover all history;
              existing models with different prices get a new version. Extra collections on the
              server are left alone.
            </p>
            <label className="mt-3 flex items-start gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                className="mt-0.5"
                checked={pruneMissingRates}
                disabled={syncBusy}
                onChange={(e) => setPruneMissingRates(e.target.checked)}
              />
              <span>
                Also remove models in these collections that are not listed in the file (deletes
                their rate history).
              </span>
            </label>
          </>
        }
        onConfirm={() => void onConfirmImport()}
        onCancel={() => {
          if (!syncBusy) setImportPending(null)
        }}
      />
      <Modal
        open={editingHistoryRate != null}
        title="Edit rate version"
        titleId="pricing-edit-rate-title"
        onClose={() => {
          if (!historySaveBusy) setEditingHistoryRate(null)
        }}
        maxWidth="md"
      >
        {editingHistoryRate ? (
          <div className="space-y-3">
            <p className="text-xs text-slate-400">
              <span className="font-mono text-slate-300">{editingHistoryRate.upstream_model}</span>
              {' · '}
              ends{' '}
              {editingHistoryRate.effective_to
                ? formatDateTime(editingHistoryRate.effective_to)
                : 'latest (open)'}
            </p>
            <p className="text-xs text-slate-500">
              Changing effective_from also updates the previous version&apos;s effective_to so the
              timeline stays continuous. Prices are USD per 1M tokens (blank = null).
            </p>
            <label className="block space-y-1">
              <span className="text-xs text-slate-500">effective_from</span>
              <input
                type="datetime-local"
                className={inputClass + ' w-full'}
                value={editFromDraft}
                onChange={(e) => setEditFromDraft(e.target.value)}
                disabled={historySaveBusy}
              />
            </label>
            <div className="grid gap-2 sm:grid-cols-2">
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">input uncached</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistInU}
                  onChange={(e) => setEditHistInU(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">input cached</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistInC}
                  onChange={(e) => setEditHistInC(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">output uncached</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistOutU}
                  onChange={(e) => setEditHistOutU(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">output cached</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistOutC}
                  onChange={(e) => setEditHistOutC(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">image input</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistImgInU}
                  onChange={(e) => setEditHistImgInU(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">image cached</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistImgInC}
                  onChange={(e) => setEditHistImgInC(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
              <label className="block space-y-1">
                <span className="text-xs text-slate-500">image output</span>
                <input
                  className={inputClass + ' w-full'}
                  value={editHistImgOut}
                  onChange={(e) => setEditHistImgOut(e.target.value)}
                  disabled={historySaveBusy}
                />
              </label>
            </div>
            {historyEditErr ? <p className="text-xs text-rose-400">{historyEditErr}</p> : null}
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={historySaveBusy}
                onClick={() => setEditingHistoryRate(null)}
                className="rounded-md border border-slate-600 px-3 py-1.5 text-xs text-slate-300 disabled:opacity-50"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={historySaveBusy || !editFromDraft}
                onClick={() => void onSaveHistoryFrom()}
                className="rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-1.5 text-xs text-cyan-100 disabled:opacity-50"
              >
                {historySaveBusy ? 'Saving…' : 'Save'}
              </button>
            </div>
          </div>
        ) : null}
      </Modal>
    </>
  )
}
