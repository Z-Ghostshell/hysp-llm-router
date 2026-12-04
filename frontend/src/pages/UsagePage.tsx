import { useCallback, useEffect, useMemo, useState } from 'react'
import { AlertCircle, Loader2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import {
  fetchAdminAccounts,
  fetchAdminKeys,
  fetchDashboardMeta,
  fetchOverlappingPriceRates,
  fetchPriceBindings,
  fetchUsageCostBreakdown,
  fetchUsageCostEstimate,
  fetchUsageCostTimeseries,
  fetchUsageMeta,
  fetchUsageRecords,
  fetchUsageSummary,
  fetchUsageTimeseries,
  fetchVideoTaskSummary,
  fetchVideoTasks,
  getStoredAdminKey,
  type PriceBinding,
  type PriceRate,
  type UsageCostBreakdownRow,
  type UsageCostTimeseries,
  type UsageGroupBy,
  type UsageMeta,
  type UsageModality,
  type UsageRecordsPage,
  type UsageSummary,
  type UsageTimeseries,
  type VideoTaskPage,
  type VideoTaskSummary,
} from '../api/client'
import UsageBreakdownChart from '../components/usage/UsageBreakdownChart'
import UsageCostEstimateTable from '../components/usage/UsageCostEstimateTable'
import { modalitySupportsCost, type CostQueryTotals } from '../components/usage/usageCostEstimate'
import UsageFilterBar from '../components/usage/UsageFilterBar'
import UsageModalityTabs from '../components/usage/UsageModalityTabs'
import { useUsageModality } from '../components/usage/useUsageModality'
import {
  usageQueryFromFilters,
  buildApiKeyLabelMap,
  defaultCustomDateRange,
  type UsageRangePreset,
} from '../components/usage/usageFormat'
import UsageLatencyCards from '../components/usage/UsageLatencyCards'
import UsageManageModal from '../components/usage/UsageManageModal'
import UsageMoreMenu from '../components/usage/UsageMoreMenu'
import UsageNoticesMenu, { type UsageNotice } from '../components/usage/UsageNoticesMenu'
import UsagePricingModal from '../components/usage/UsagePricingModal'
import UsageRecordsTable from '../components/usage/UsageRecordsTable'
import UsageSummaryCards from '../components/usage/UsageSummaryCards'
import VideoTaskSummaryCards from '../components/usage/VideoTaskSummaryCards'
import VideoTasksTable from '../components/usage/VideoTasksTable'
import UsageTrendChart from '../components/usage/UsageTrendChart'

const RECORDS_LIMIT = 50

type RecordsTab = 'records' | 'cost' | 'tasks'

export default function UsagePage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [modality, setModality] = useUsageModality()
  const [preset, setPreset] = useState<UsageRangePreset>('24h')
  const [customRange, setCustomRange] = useState(defaultCustomDateRange)
  const [groupBy, setGroupBy] = useState<UsageGroupBy>('provider_id')
  const [endpoint, setEndpoint] = useState('')
  const [provider, setProvider] = useState('')
  const [accountId, setAccountId] = useState('')
  const [accountIds, setAccountIds] = useState<string[]>([])
  const [adminKeyRequired, setAdminKeyRequired] = useState<boolean | null>(null)
  const [meta, setMeta] = useState<UsageMeta | null>(null)
  const [summary, setSummary] = useState<UsageSummary | null>(null)
  const [accountSummary, setAccountSummary] = useState<UsageSummary | null>(null)
  const [timeseries, setTimeseries] = useState<UsageTimeseries | null>(null)
  const [recordsPage, setRecordsPage] = useState<UsageRecordsPage | null>(null)
  const [keyLabels, setKeyLabels] = useState(() => buildApiKeyLabelMap([]))
  const [priceBindings, setPriceBindings] = useState<PriceBinding[]>([])
  const [priceRates, setPriceRates] = useState<PriceRate[]>([])
  const [costQueryTotals, setCostQueryTotals] = useState<CostQueryTotals | null>(null)
  const [costQueryTotalsLoading, setCostQueryTotalsLoading] = useState(false)
  const [costTimeseries, setCostTimeseries] = useState<UsageCostTimeseries | null>(null)
  const [costBreakdown, setCostBreakdown] = useState<UsageCostBreakdownRow[] | null>(null)
  const [costAccountBreakdown, setCostAccountBreakdown] = useState<UsageCostBreakdownRow[] | null>(
    null,
  )
  const [costRefreshKey, setCostRefreshKey] = useState(0)
  const [recordsOffset, setRecordsOffset] = useState(0)
  const [recordsTab, setRecordsTab] = useState<RecordsTab>('records')
  const [videoSummary, setVideoSummary] = useState<VideoTaskSummary | null>(null)
  const [videoPage, setVideoPage] = useState<VideoTaskPage | null>(null)
  const [videoOffset, setVideoOffset] = useState(0)
  const [videoErr, setVideoErr] = useState<string | null>(null)
  const [videoLoading, setVideoLoading] = useState(false)
  const [videoRefresh, setVideoRefresh] = useState(0)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)
  const [manageOpen, setManageOpen] = useState(false)
  const [pricingOpen, setPricingOpen] = useState(false)

  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''
  const needsAdminKey = adminKeyRequired === true && !hasAdminKey
  const showCost = modalitySupportsCost(modality) && recordsTab === 'cost'

  const clearCostChartState = () => {
    setCostQueryTotals(null)
    setCostTimeseries(null)
    setCostBreakdown(null)
    setCostAccountBreakdown(null)
  }

  const load = useCallback(async () => {
    setLoading(true)
    setErr(null)
    try {
      const dashMeta = await fetchDashboardMeta(routerBaseURL)
      setAdminKeyRequired(dashMeta.admin_api_key_required)
      if (dashMeta.admin_api_key_required && !hasAdminKey) {
        setMeta(null)
        setSummary(null)
        setAccountSummary(null)
        setTimeseries(null)
        setRecordsPage(null)
        setPriceBindings([])
        setPriceRates([])
        clearCostChartState()
        setKeyLabels(buildApiKeyLabelMap([]))
        return
      }

      const baseQuery = {
        ...usageQueryFromFilters(
          preset,
          groupBy,
          modality,
          endpoint,
          provider,
          accountId,
          customRange.from,
          customRange.to,
        ),
        apiEnv,
      }
      const m = await fetchUsageMeta(routerBaseURL, { apiEnv })
      setMeta(m)
      if (!m.enabled) {
        setSummary(null)
        setAccountSummary(null)
        setTimeseries(null)
        setRecordsPage(null)
        setPriceBindings([])
        setPriceRates([])
        clearCostChartState()
        setKeyLabels(buildApiKeyLabelMap([]))
        return
      }
      const [s, acct, ts, rec, keysRes, bindings, rates] = await Promise.all([
        fetchUsageSummary(routerBaseURL, baseQuery),
        fetchUsageSummary(routerBaseURL, { ...baseQuery, group_by: 'account_id' }),
        fetchUsageTimeseries(routerBaseURL, {
          from: baseQuery.from,
          to: baseQuery.to,
          modality: baseQuery.modality,
          endpoint: baseQuery.endpoint,
          provider_id: baseQuery.provider_id,
          account_id: baseQuery.account_id,
          apiEnv,
        }),
        fetchUsageRecords(routerBaseURL, {
          from: baseQuery.from,
          to: baseQuery.to,
          modality: baseQuery.modality,
          endpoint: baseQuery.endpoint,
          provider_id: baseQuery.provider_id,
          account_id: baseQuery.account_id,
          limit: RECORDS_LIMIT,
          offset: recordsOffset,
          apiEnv,
        }),
        fetchAdminKeys(routerBaseURL, { apiEnv }).catch(() => ({ keys: [] })),
        fetchPriceBindings(routerBaseURL, { apiEnv }).catch(() => [] as PriceBinding[]),
        baseQuery.from && baseQuery.to
          ? fetchOverlappingPriceRates(routerBaseURL, baseQuery.from, baseQuery.to, {
              apiEnv,
            }).catch(() => [] as PriceRate[])
          : Promise.resolve([] as PriceRate[]),
      ])
      setSummary(s)
      setAccountSummary(acct)
      setTimeseries(ts)
      setRecordsPage(rec)
      setKeyLabels(buildApiKeyLabelMap(keysRes.keys))
      setPriceBindings(bindings)
      setPriceRates(rates)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setSummary(null)
      setAccountSummary(null)
      setTimeseries(null)
      setRecordsPage(null)
      setPriceBindings([])
      setPriceRates([])
      clearCostChartState()
      setKeyLabels(buildApiKeyLabelMap([]))
    } finally {
      setLoading(false)
    }
  }, [
    hasAdminKey,
    routerBaseURL,
    apiEnv,
    preset,
    customRange.from,
    customRange.to,
    groupBy,
    modality,
    endpoint,
    provider,
    accountId,
    recordsOffset,
  ])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / deps
    void load()
  }, [load])

  useEffect(() => {
    if (modality !== 'video' || recordsTab !== 'tasks' || !meta?.enabled || needsAdminKey) {
      return
    }
    let cancelled = false
    const run = async () => {
      setVideoLoading(true)
      setVideoErr(null)
      try {
        const baseQuery = usageQueryFromFilters(
          preset,
          'logical_model',
          modality,
          '',
          provider,
          accountId,
          customRange.from,
          customRange.to,
        )
        const query = {
          from: baseQuery.from,
          to: baseQuery.to,
          provider_id: baseQuery.provider_id,
          account_id: baseQuery.account_id,
          apiEnv,
        }
        const [summary, page] = await Promise.all([
          fetchVideoTaskSummary(routerBaseURL, { ...query, group_by: 'mode' }),
          fetchVideoTasks(routerBaseURL, { ...query, limit: RECORDS_LIMIT, offset: videoOffset }),
        ])
        if (cancelled) return
        setVideoSummary(summary)
        setVideoPage(page)
      } catch (e) {
        if (!cancelled) {
          setVideoErr(e instanceof Error ? e.message : String(e))
          setVideoSummary(null)
          setVideoPage(null)
        }
      } finally {
        if (!cancelled) setVideoLoading(false)
      }
    }
    void run()
    return () => {
      cancelled = true
    }
  }, [
    accountId,
    apiEnv,
    customRange.from,
    customRange.to,
    meta?.enabled,
    modality,
    needsAdminKey,
    preset,
    provider,
    recordsTab,
    routerBaseURL,
    videoOffset,
    videoRefresh,
  ])

  useEffect(() => {
    if (adminKeyRequired === null) {
      return
    }
    if (adminKeyRequired === true && !hasAdminKey) {
      return
    }
    let cancelled = false
    void fetchAdminAccounts(routerBaseURL, { apiEnv })
      .then((res) => {
        if (cancelled) {
          return
        }
        const ids = [...new Set((res.accounts ?? []).map((a) => a.id.trim()).filter(Boolean))].sort(
          (a, b) => a.localeCompare(b),
        )
        setAccountIds(ids)
      })
      .catch(() => {
        if (!cancelled) {
          setAccountIds([])
        }
      })
    return () => {
      cancelled = true
    }
  }, [adminKeyRequired, apiEnv, hasAdminKey, routerBaseURL])

  // Full-query cost totals + chart series (independent of table page).
  useEffect(() => {
    if (
      recordsTab !== 'cost' ||
      !modalitySupportsCost(modality) ||
      !meta?.enabled ||
      needsAdminKey
    ) {
      return
    }
    let cancelled = false
    const run = async () => {
      setCostQueryTotalsLoading(true)
      try {
        const baseQuery = usageQueryFromFilters(
          preset,
          groupBy,
          modality,
          endpoint,
          provider,
          accountId,
          customRange.from,
          customRange.to,
        )
        const costFilter = {
          from: baseQuery.from,
          to: baseQuery.to,
          modality: baseQuery.modality,
          endpoint: baseQuery.endpoint,
          provider_id: baseQuery.provider_id,
          account_id: baseQuery.account_id,
          apiEnv,
        }
        const [res, ts, bd, acctBd] = await Promise.all([
          fetchUsageCostEstimate(routerBaseURL, costFilter),
          fetchUsageCostTimeseries(routerBaseURL, costFilter),
          fetchUsageCostBreakdown(routerBaseURL, { ...costFilter, group_by: groupBy }),
          groupBy === 'account_id'
            ? Promise.resolve(null)
            : fetchUsageCostBreakdown(routerBaseURL, {
                ...costFilter,
                group_by: 'account_id',
              }),
        ])
        if (cancelled) return
        setCostQueryTotals({
          total: res.total,
          input: res.input,
          inputUncached: res.input_uncached,
          inputCached: res.input_cached,
          output: res.output,
          imageInput: res.image_input ?? 0,
          imageOutput: res.image_output ?? 0,
          rows: res.rows,
          pricedRows: res.priced_rows,
        })
        setCostTimeseries(ts)
        setCostBreakdown(bd.breakdown ?? [])
        setCostAccountBreakdown(acctBd?.breakdown ?? null)
      } catch {
        if (!cancelled) {
          clearCostChartState()
        }
      } finally {
        if (!cancelled) setCostQueryTotalsLoading(false)
      }
    }
    void run()
    return () => {
      cancelled = true
    }
  }, [
    recordsTab,
    modality,
    meta?.enabled,
    needsAdminKey,
    routerBaseURL,
    apiEnv,
    preset,
    groupBy,
    endpoint,
    provider,
    accountId,
    customRange.from,
    customRange.to,
    // Refresh when pricing catalog changes (e.g. after Pricing modal save + load()).
    priceBindings,
    priceRates,
    costRefreshKey,
  ])

  const onModalityChange = (m: UsageModality) => {
    setRecordsOffset(0)
    setVideoOffset(0)
    setEndpoint('')
    setModality(m)
    setRecordsTab((cur) => {
      if (m !== 'video' && cur === 'tasks') return 'records'
      if (!modalitySupportsCost(m) && cur === 'cost') return 'records'
      return cur
    })
  }

  const onRefresh = () => {
    setCostRefreshKey((k) => k + 1)
    setVideoRefresh((k) => k + 1)
    void load()
  }

  const setShowCost = (show: boolean) => {
    setRecordsTab(show ? 'cost' : 'records')
  }

  const showPageChrome = !needsAdminKey && !!meta?.enabled
  const notices = useMemo(() => {
    const items: UsageNotice[] = []
    if (err) {
      items.push({ id: 'load-error', tone: 'error', message: err })
    }
    const parseMiss = summary?.totals.tokens_parse_miss ?? 0
    if (modality === 'lm' && parseMiss > 0) {
      items.push({
        id: 'token-parse-miss',
        tone: 'warning',
        message: `${parseMiss} successful requests missing token parse (NULL input_tokens).`,
      })
    }
    return items
  }, [err, modality, summary?.totals.tokens_parse_miss])

  const recordsTabBtn = (id: RecordsTab, label: string) => (
    <button
      type="button"
      onClick={() => setRecordsTab(id)}
      className={
        'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ' +
        (recordsTab === id
          ? 'border-cyan-500/40 bg-cyan-950/40 text-cyan-100'
          : 'border-slate-600/60 text-slate-400 hover:border-slate-500 hover:text-slate-200')
      }
    >
      {label}
    </button>
  )

  return (
    <div className="animate-fade-in mx-auto max-w-6xl space-y-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Usage</h1>
          <p className="mt-1 text-sm text-slate-500">
            Request volume, modality units, and latency across tracked router endpoints.
          </p>
        </div>
        {showPageChrome ? (
          <div className="flex shrink-0 items-center gap-2">
            <UsageNoticesMenu notices={notices} />
            <UsageMoreMenu
              onManage={() => setManageOpen(true)}
              onPricing={() => setPricingOpen(true)}
              disabled={loading}
            />
          </div>
        ) : null}
      </div>

      {needsAdminKey ? (
        <div className="rounded-xl border border-amber-500/20 bg-amber-950/20 p-4 text-sm text-amber-100/90">
          <div className="flex items-start gap-2">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <p>
              Admin API key required. Add it in{' '}
              <Link to="../settings" className="text-cyan-300 underline">
                Settings
              </Link>{' '}
              when <code className="text-cyan-500/90">admin_api_key_env</code> is configured on the
              router.
            </p>
          </div>
        </div>
      ) : (
        <>
          <UsageModalityTabs modality={modality} onChange={onModalityChange} />

          <UsageFilterBar
            modality={modality}
            preset={preset}
            customFrom={customRange.from}
            customTo={customRange.to}
            groupBy={groupBy}
            endpoint={endpoint}
            provider={provider}
            accountId={accountId}
            providers={meta?.providers ?? []}
            accountIds={accountIds}
            loading={loading}
            showCostEstimate={showCost}
            onShowCostEstimateChange={setShowCost}
            onPresetChange={(p) => {
              setRecordsOffset(0)
              setPreset(p)
            }}
            onCustomFromChange={(from) => {
              setRecordsOffset(0)
              setCustomRange((r) => ({ ...r, from }))
            }}
            onCustomToChange={(to) => {
              setRecordsOffset(0)
              setCustomRange((r) => ({ ...r, to }))
            }}
            onGroupByChange={(g) => {
              setRecordsOffset(0)
              setGroupBy(g)
            }}
            onEndpointChange={(ep) => {
              setRecordsOffset(0)
              setEndpoint(ep)
            }}
            onProviderChange={(p) => {
              setRecordsOffset(0)
              setProvider(p)
            }}
            onAccountIdChange={(a) => {
              setRecordsOffset(0)
              setAccountId(a)
            }}
            onRefresh={onRefresh}
          />

          <UsageManageModal
            open={manageOpen}
            routerBaseURL={routerBaseURL}
            apiEnv={apiEnv}
            modality={modality}
            onClose={() => setManageOpen(false)}
            onDone={() => {
              setRecordsOffset(0)
              void load()
            }}
          />

          <UsagePricingModal
            open={pricingOpen}
            routerBaseURL={routerBaseURL}
            apiEnv={apiEnv}
            providerIds={meta?.providers ?? []}
            onClose={() => {
              setPricingOpen(false)
              void load()
            }}
          />

          {loading && !summary ? (
            <div className="flex items-center gap-2 py-8 text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
              Loading usage…
            </div>
          ) : null}

          {!showPageChrome && err ? (
            <div className="rounded-xl border border-rose-500/20 bg-rose-950/20 p-4 text-sm text-rose-200">
              {err}
            </div>
          ) : null}

          {meta && !meta.enabled ? (
            <div className="rounded-xl border border-slate-600/40 bg-slate-900/50 p-4 text-sm text-slate-400">
              Usage tracking is disabled on this router.
            </div>
          ) : null}

          {summary ? (
            <>
              <UsageSummaryCards
                modality={modality}
                totals={summary.totals}
                costTotals={costQueryTotals}
                showCost={showCost}
              />
              {!showCost ? <UsageLatencyCards latency={summary.latency_ms} /> : null}
              {showCost && costQueryTotalsLoading && !costTimeseries ? (
                <div className="flex h-64 items-center justify-center gap-2 rounded-xl border border-cyan-500/15 bg-slate-900/50 text-sm text-slate-400">
                  <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
                  Loading cost charts…
                </div>
              ) : (
                <>
                  <UsageTrendChart
                    modality={modality}
                    points={timeseries?.points ?? []}
                    costPoints={costTimeseries?.points ?? []}
                    bucket={
                      showCost
                        ? (costTimeseries?.bucket ?? timeseries?.bucket ?? 'hour')
                        : (timeseries?.bucket ?? 'hour')
                    }
                    showCost={showCost}
                  />
                  <UsageBreakdownChart
                    modality={modality}
                    groupBy={groupBy}
                    keyLabels={keyLabels}
                    breakdown={summary.breakdown}
                    costBreakdown={costBreakdown}
                    tokenMetric="output"
                    showCost={showCost}
                  />
                  {modality === 'lm' || showCost ? (
                    <UsageBreakdownChart
                      modality={modality}
                      groupBy={groupBy}
                      keyLabels={keyLabels}
                      breakdown={summary.breakdown}
                      costBreakdown={costBreakdown}
                      tokenMetric="input"
                      showCost={showCost}
                    />
                  ) : null}
                  {groupBy !== 'account_id' ? (
                    <div className="space-y-3">
                      <h2 className="text-sm font-medium text-slate-300">By account</h2>
                      <UsageBreakdownChart
                        modality={modality}
                        groupBy="account_id"
                        keyLabels={keyLabels}
                        breakdown={accountSummary?.breakdown}
                        costBreakdown={costAccountBreakdown}
                        tokenMetric="output"
                        showCost={showCost}
                      />
                      {modality === 'lm' || showCost ? (
                        <UsageBreakdownChart
                          modality={modality}
                          groupBy="account_id"
                          keyLabels={keyLabels}
                          breakdown={accountSummary?.breakdown}
                          costBreakdown={costAccountBreakdown}
                          tokenMetric="input"
                          showCost={showCost}
                        />
                      ) : null}
                    </div>
                  ) : null}
                </>
              )}

              {modalitySupportsCost(modality) || modality === 'video' ? (
                <div className="flex flex-wrap items-center gap-2">
                  <div className="flex flex-wrap gap-2">
                    {recordsTabBtn('records', 'Records')}
                    {modalitySupportsCost(modality) ? recordsTabBtn('cost', 'Cost estimate') : null}
                    {modality === 'video' ? recordsTabBtn('tasks', 'Tasks') : null}
                  </div>
                  <button
                    type="button"
                    onClick={onRefresh}
                    disabled={loading}
                    className="ml-auto inline-flex h-8 items-center rounded-md border border-cyan-500/30 px-3 text-xs text-cyan-200 hover:bg-cyan-950/40 disabled:opacity-50"
                  >
                    {loading ? 'Loading…' : 'Refresh'}
                  </button>
                </div>
              ) : null}

              {modality === 'video' && recordsTab === 'tasks' ? (
                <div className="space-y-4">
                  {videoErr ? <div className="text-sm text-rose-300">{videoErr}</div> : null}
                  {videoLoading && !videoSummary ? (
                    <div className="text-xs text-slate-500">Loading tasks…</div>
                  ) : (
                    <VideoTaskSummaryCards summary={videoSummary} />
                  )}
                  <VideoTasksTable
                    tasks={videoPage?.tasks ?? []}
                    total={videoPage?.total ?? 0}
                    limit={RECORDS_LIMIT}
                    offset={videoOffset}
                    onPageChange={setVideoOffset}
                  />
                </div>
              ) : modalitySupportsCost(modality) && recordsTab === 'cost' ? (
                <UsageCostEstimateTable
                  records={recordsPage?.records ?? []}
                  total={recordsPage?.total ?? 0}
                  limit={RECORDS_LIMIT}
                  offset={recordsOffset}
                  keyLabels={keyLabels}
                  bindings={priceBindings}
                  rates={priceRates}
                  queryTotals={costQueryTotals}
                  queryTotalsLoading={costQueryTotalsLoading}
                  onPageChange={setRecordsOffset}
                />
              ) : (
                <UsageRecordsTable
                  modality={modality}
                  records={recordsPage?.records ?? []}
                  total={recordsPage?.total ?? 0}
                  limit={RECORDS_LIMIT}
                  offset={recordsOffset}
                  keyLabels={keyLabels}
                  onPageChange={setRecordsOffset}
                />
              )}
            </>
          ) : null}
        </>
      )}
    </div>
  )
}
