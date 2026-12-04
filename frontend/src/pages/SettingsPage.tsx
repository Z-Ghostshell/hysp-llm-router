import { useEffect, useState } from 'react'
import {
  fetchDashboardMeta,
  getStoredAdminKey,
  getStoredRouterApiKey,
  setStoredAdminKey,
  setStoredRouterApiKey,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'

export default function SettingsPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [adminKey, setAdminKey] = useState(() => getStoredAdminKey(apiEnv))
  const [routerKey, setRouterKey] = useState(() => getStoredRouterApiKey(apiEnv))
  const [savedAdmin, setSavedAdmin] = useState(false)
  const [savedRouter, setSavedRouter] = useState(false)
  const [inboundKeyRequired, setInboundKeyRequired] = useState<boolean | null>(null)

  useEffect(() => {
    // Sync inputs when switching local / dev / bc-prod (each env has its own stored keys).
    // eslint-disable-next-line react-hooks/set-state-in-effect -- external persistence (localStorage) → form state
    setAdminKey(getStoredAdminKey(apiEnv))
    setRouterKey(getStoredRouterApiKey(apiEnv))
  }, [apiEnv])

  useEffect(() => {
    let cancel = false
    void fetchDashboardMeta(routerBaseURL)
      .then((m) => {
        if (!cancel) {
          setInboundKeyRequired(m.router_inbound_key_required)
        }
      })
      .catch(() => {
        if (!cancel) {
          setInboundKeyRequired(null)
        }
      })
    return () => {
      cancel = true
    }
  }, [routerBaseURL])

  function saveAdmin() {
    setStoredAdminKey(adminKey.trim(), apiEnv)
    setSavedAdmin(true)
    setTimeout(() => setSavedAdmin(false), 2000)
  }

  function clearAdmin() {
    setAdminKey('')
    setStoredAdminKey('', apiEnv)
    setSavedAdmin(true)
    setTimeout(() => setSavedAdmin(false), 2000)
  }

  function saveRouter() {
    setStoredRouterApiKey(routerKey.trim(), apiEnv)
    setSavedRouter(true)
    setTimeout(() => setSavedRouter(false), 2000)
  }

  function clearRouter() {
    setRouterKey('')
    setStoredRouterApiKey('', apiEnv)
    setSavedRouter(true)
    setTimeout(() => setSavedRouter(false), 2000)
  }

  return (
    <div className="animate-fade-in mx-auto max-w-3xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">Settings</h1>
        <p className="mt-1 text-sm text-slate-500">
          Paste keys used by this dashboard against the router. Values match the corresponding env
          vars when those are set in YAML (
          <code className="text-cyan-500/80">admin_api_key_env</code>,{' '}
          <code className="text-cyan-500/80">router.api_key_env</code>). Each key is saved in{' '}
          <strong>local</strong> storage per dashboard environment (local / dev / bc-prod), so you
          can switch environments without re-entering them after saving.
        </p>
      </div>

      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <label className="text-sm font-medium text-slate-300" htmlFor="admin-key">
          Admin API key
        </label>
        <p className="mt-0.5 text-xs text-slate-500">
          For <code className="text-cyan-500/75">GET /v1/admin/overview</code> when{' '}
          <code className="text-cyan-500/75">admin_api_key_env</code> is configured.
        </p>
        <input
          id="admin-key"
          type="password"
          autoComplete="off"
          value={adminKey}
          onChange={(e) => setAdminKey(e.target.value)}
          className="mt-2 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-sm text-slate-200 placeholder:text-slate-600 focus:border-cyan-500/50 focus:outline-none"
          placeholder="Paste admin key when using admin-protected routes"
        />
        <div className="mt-3 flex flex-wrap gap-2">
          <button
            type="button"
            onClick={saveAdmin}
            className="rounded-md border border-cyan-500/40 bg-cyan-950/30 px-3 py-1.5 text-sm text-cyan-100 hover:bg-cyan-900/40"
          >
            Save
          </button>
          <button
            type="button"
            onClick={clearAdmin}
            className="rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800/80"
          >
            Clear
          </button>
          {savedAdmin && <span className="self-center text-xs text-emerald-400/90">Done.</span>}
        </div>
      </div>

      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-300">
          Router API key
          {inboundKeyRequired === true ? (
            <span className="ml-1.5 font-normal text-amber-200/90">(required for this router)</span>
          ) : inboundKeyRequired === false ? (
            <span className="ml-1.5 font-normal text-slate-500">(optional)</span>
          ) : null}
        </h2>
        <p className="mt-0.5 text-xs text-slate-500">
          {inboundKeyRequired === false ? (
            <>
              This router does not set <code className="text-cyan-500/70">router.api_key_env</code>{' '}
              — inbound client auth is off. You can still save a key here if you use a proxy or a
              future deployment that enforces it.
            </>
          ) : (
            <>
              Same value as <code className="text-cyan-500/70">api_key_env</code> in the process
              env. Used for HTTP (<code className="text-cyan-500/70">Authorization</code>,{' '}
              <code className="text-cyan-500/70">x-api-key</code>) and appended as{' '}
              <code className="text-cyan-500/70">?api_key=</code> on the Realtime WebSocket
              (browsers cannot send <code>Authorization</code> on WebSocket).
            </>
          )}
        </p>
        <input
          id="router-key"
          type="password"
          autoComplete="off"
          value={routerKey}
          onChange={(e) => setRouterKey(e.target.value)}
          className="mt-3 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-sm text-slate-200 placeholder:text-slate-600 focus:border-cyan-500/50 focus:outline-none"
          placeholder={
            inboundKeyRequired === false
              ? 'Optional — only if the router (or a proxy) expects a key'
              : 'Bearer value when router enforces api_key_env'
          }
        />
        <div className="mt-3 flex flex-wrap gap-2">
          <button
            type="button"
            onClick={saveRouter}
            className="rounded-md border border-cyan-500/40 bg-cyan-950/30 px-3 py-1.5 text-sm text-cyan-100 hover:bg-cyan-900/40"
          >
            Save
          </button>
          <button
            type="button"
            onClick={clearRouter}
            className="rounded-md border border-slate-600 px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800/80"
          >
            Clear
          </button>
          {savedRouter && <span className="self-center text-xs text-emerald-400/90">Done.</span>}
        </div>
      </div>
    </div>
  )
}
