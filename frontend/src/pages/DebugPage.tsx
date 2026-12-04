import { useCallback, useEffect, useState } from 'react'
import { AlertCircle, Loader2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import {
  fetchAdminKeys,
  fetchDashboardMeta,
  fetchDebugMeta,
  fetchDebugRecordDetail,
  fetchDebugRecords,
  getStoredAdminKey,
  type DebugMeta,
  type DebugRecord,
  type DebugRecordsPage,
} from '../api/client'
import DebugBodyModal from '../components/debug/DebugBodyModal'
import DebugFilterBar from '../components/debug/DebugFilterBar'
import { debugQueryFromFilters } from '../components/debug/debugFormat'
import DebugRecordsTable from '../components/debug/DebugRecordsTable'
import type { UsageRangePreset } from '../components/usage/usageFormat'
import { buildApiKeyLabelMap } from '../components/usage/usageFormat'

const RECORDS_LIMIT = 50

type DebugRangePreset = Exclude<UsageRangePreset, 'custom'>

type BodyView = {
  kind: 'request' | 'response'
  record: DebugRecord
}

export default function DebugPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [preset, setPreset] = useState<DebugRangePreset>('24h')
  const [endpoint, setEndpoint] = useState('')
  const [provider, setProvider] = useState('')
  const [accountId, setAccountId] = useState('')
  const [requestId, setRequestId] = useState('')
  const [adminKeyRequired, setAdminKeyRequired] = useState<boolean | null>(null)
  const [meta, setMeta] = useState<DebugMeta | null>(null)
  const [recordsPage, setRecordsPage] = useState<DebugRecordsPage | null>(null)
  const [keyLabels, setKeyLabels] = useState(() => buildApiKeyLabelMap([]))
  const [recordsOffset, setRecordsOffset] = useState(0)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)
  const [bodyView, setBodyView] = useState<BodyView | null>(null)
  const [bodyLoading, setBodyLoading] = useState(false)
  const [bodyError, setBodyError] = useState<string | null>(null)
  const [bodyBase64, setBodyBase64] = useState<string | undefined>()
  const [bodyTruncated, setBodyTruncated] = useState(false)

  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''
  const needsAdminKey = adminKeyRequired === true && !hasAdminKey

  const load = useCallback(async () => {
    setLoading(true)
    setErr(null)
    try {
      const dashMeta = await fetchDashboardMeta(routerBaseURL)
      setAdminKeyRequired(dashMeta.admin_api_key_required)
      if (dashMeta.admin_api_key_required && !hasAdminKey) {
        setMeta(null)
        setRecordsPage(null)
        setKeyLabels(buildApiKeyLabelMap([]))
        return
      }

      const m = await fetchDebugMeta(routerBaseURL, { apiEnv })
      setMeta(m)
      if (!m.enabled) {
        setRecordsPage(null)
        setKeyLabels(buildApiKeyLabelMap([]))
        return
      }

      const query = {
        ...debugQueryFromFilters(preset, endpoint, provider, accountId, requestId),
        limit: RECORDS_LIMIT,
        offset: recordsOffset,
        apiEnv,
      }
      const [page, keysRes] = await Promise.all([
        fetchDebugRecords(routerBaseURL, query),
        fetchAdminKeys(routerBaseURL, { apiEnv }).catch(() => ({ keys: [] })),
      ])
      setRecordsPage(page)
      setKeyLabels(buildApiKeyLabelMap(keysRes.keys))
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setRecordsPage(null)
      setKeyLabels(buildApiKeyLabelMap([]))
    } finally {
      setLoading(false)
    }
  }, [
    hasAdminKey,
    routerBaseURL,
    apiEnv,
    preset,
    endpoint,
    provider,
    accountId,
    requestId,
    recordsOffset,
  ])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / deps
    void load()
  }, [load])

  const onRefresh = () => {
    void load()
  }

  const openBody = async (view: BodyView) => {
    setBodyView(view)
    setBodyLoading(true)
    setBodyError(null)
    setBodyBase64(undefined)
    setBodyTruncated(
      view.kind === 'request' ? view.record.request_truncated : view.record.response_truncated,
    )
    try {
      const detail = await fetchDebugRecordDetail(routerBaseURL, view.record.id, { apiEnv })
      setBodyBase64(view.kind === 'request' ? detail.request_body : detail.response_body)
      setBodyTruncated(
        view.kind === 'request' ? detail.request_truncated : detail.response_truncated,
      )
    } catch (e) {
      setBodyError(e instanceof Error ? e.message : String(e))
    } finally {
      setBodyLoading(false)
    }
  }

  const closeBody = () => {
    setBodyView(null)
    setBodyError(null)
    setBodyBase64(undefined)
  }

  return (
    <div className="mx-auto max-w-7xl space-y-4">
      <div>
        <h1 className="text-xl font-semibold text-slate-100">Debug records</h1>
        <p className="mt-1 text-sm text-slate-400">
          Failed LLM requests with captured inbound request and upstream response bodies.
        </p>
      </div>

      {needsAdminKey ? (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-950/20 px-4 py-3 text-sm text-amber-100">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
          <span>
            Admin API key required. Set it in{' '}
            <Link to="/settings" className="text-cyan-300 underline">
              Settings
            </Link>
            .
          </span>
        </div>
      ) : null}

      {err ? (
        <div className="rounded-lg border border-rose-500/30 bg-rose-950/20 px-4 py-3 text-sm text-rose-200">
          {err}
        </div>
      ) : null}

      {!needsAdminKey ? (
        <>
          <DebugFilterBar
            preset={preset}
            endpoint={endpoint}
            provider={provider}
            accountId={accountId}
            requestId={requestId}
            providers={meta?.providers ?? []}
            onPresetChange={(p) => {
              setRecordsOffset(0)
              setPreset(p)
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
            onRequestIdChange={(id) => {
              setRecordsOffset(0)
              setRequestId(id)
            }}
            onRefresh={onRefresh}
            loading={loading}
          />

          {loading && !recordsPage ? (
            <div className="flex items-center gap-2 py-12 text-sm text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
              Loading debug records…
            </div>
          ) : meta && !meta.enabled ? (
            <div className="rounded-xl border border-slate-700/50 bg-slate-900/40 px-4 py-8 text-center text-sm text-slate-400">
              Debug capture is disabled on this router. Enable{' '}
              <code className="text-cyan-300">usage_tracking.debug_capture.enabled</code> in config.
            </div>
          ) : recordsPage ? (
            <DebugRecordsTable
              records={recordsPage.records ?? []}
              total={recordsPage.total}
              limit={recordsPage.limit}
              offset={recordsPage.offset}
              keyLabels={keyLabels}
              onPageChange={setRecordsOffset}
              onViewRequest={(record) => void openBody({ kind: 'request', record })}
              onViewResponse={(record) => void openBody({ kind: 'response', record })}
            />
          ) : null}
        </>
      ) : null}

      <DebugBodyModal
        open={bodyView != null}
        title={
          bodyView
            ? `${bodyView.kind === 'request' ? 'Request' : 'Response'} body · #${bodyView.record.id}`
            : 'Body'
        }
        base64={bodyBase64}
        truncated={bodyTruncated}
        loading={bodyLoading}
        error={bodyError}
        onClose={closeBody}
      />
    </div>
  )
}
