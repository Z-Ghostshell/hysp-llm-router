import { useCallback, useEffect, useState } from 'react'
import {
  AlertCircle,
  Copy,
  ExternalLink,
  KeyRound,
  Loader2,
  Plus,
  RefreshCw,
  Trash2,
  Users,
} from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  createAdminAccount,
  deleteAdminAccount,
  fetchAdminAccounts,
  fetchDashboardMeta,
  getStoredAdminKey,
  mintPortalBootstrap,
  patchAdminAccount,
  rotateAdminAccountKey,
  type AccountRow,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import ConfirmDialog from '../components/ui/ConfirmDialog'
import TextInputDialog from '../components/ui/TextInputDialog'
import Toast from '../components/ui/Toast'
import AllowlistEditDialog from '../components/accounts/AllowlistEditDialog'
import { useToast } from '../hooks/useToast'
import { parseAllowlistInput } from '../lib/allowlist'
import { portalUrlForEnv } from '../lib/portalUrl'

type KeyReveal = {
  accountId: string
  adminKey: string
  kind: 'created' | 'rotated'
}

type ConfirmState =
  { kind: 'rotate'; account: AccountRow } | { kind: 'toggle'; account: AccountRow } | null

function accountStoresPlaintext(account: AccountRow): boolean {
  return !!account.admin_key_plaintext
}

function formatKeyDigest(prefix: string, suffix?: string | null): string {
  return `${prefix}${suffix ?? ''}`
}

function formatAllowlist(list?: string[] | null): string {
  if (!list || list.length === 0) return 'all models'
  return list.join(', ')
}

export default function AccountsPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [accounts, setAccounts] = useState<AccountRow[]>([])
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState<string | null>(null)
  const [accountKeysEnabled, setAccountKeysEnabled] = useState<boolean | null>(null)
  const [newId, setNewId] = useState('')
  const [newAllowlist, setNewAllowlist] = useState('')
  const [newSecure, setNewSecure] = useState(false)
  const [creating, setCreating] = useState(false)
  const [keyReveal, setKeyReveal] = useState<KeyReveal | null>(null)
  const [busyId, setBusyId] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<ConfirmState>(null)
  const [allowlistAccount, setAllowlistAccount] = useState<AccountRow | null>(null)
  const [allowlistDraft, setAllowlistDraft] = useState('')
  const [deleteAccountId, setDeleteAccountId] = useState<string | null>(null)
  const [deleteConfirmText, setDeleteConfirmText] = useState('')
  const [rotateSecure, setRotateSecure] = useState(false)
  const { message: toastMessage, showToast } = useToast()

  const hasAdminKey = getStoredAdminKey(apiEnv).trim() !== ''
  const portalUrl = portalUrlForEnv(apiEnv, routerBaseURL)

  const copyAdminKey = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      showToast('Admin key copied to clipboard')
    } catch {
      showToast('Could not copy to clipboard')
    }
  }

  const openPortal = async (account: AccountRow) => {
    if (!portalUrl || !account.admin_key_plaintext || account.disabled) return
    setBusyId(account.id)
    try {
      const res = await mintPortalBootstrap(routerBaseURL, account.id, { apiEnv })
      window.open(
        `${portalUrl}#bootstrap=${encodeURIComponent(res.token)}`,
        '_blank',
        'noopener,noreferrer',
      )
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e))
    } finally {
      setBusyId(null)
    }
  }

  const load = useCallback(async () => {
    setLoading(true)
    setErr(null)
    try {
      const meta = await fetchDashboardMeta(routerBaseURL)
      setAccountKeysEnabled(meta.account_keys_enabled ?? false)
      if (!meta.account_keys_enabled) {
        setAccounts([])
        return
      }
      if (!hasAdminKey) {
        setAccounts([])
        return
      }
      const res = await fetchAdminAccounts(routerBaseURL, { apiEnv })
      setAccounts(res.accounts ?? [])
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setAccounts([])
    } finally {
      setLoading(false)
    }
  }, [apiEnv, hasAdminKey, routerBaseURL])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / deps
    void load()
  }, [load])

  const onCreate = async () => {
    const id = newId.trim()
    if (!id) return
    setCreating(true)
    setErr(null)
    try {
      const res = await createAdminAccount(
        routerBaseURL,
        { id, model_allowlist: parseAllowlistInput(newAllowlist), secure: newSecure },
        { apiEnv },
      )
      setKeyReveal({ accountId: res.account.id, adminKey: res.admin_key, kind: 'created' })
      setAccounts((prev) => {
        const idx = prev.findIndex((a) => a.id === res.account.id)
        if (idx < 0) return [...prev, res.account]
        return prev.map((a) => (a.id === res.account.id ? { ...a, ...res.account } : a))
      })
      setNewId('')
      setNewAllowlist('')
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setCreating(false)
    }
  }

  const openAllowlistEdit = (account: AccountRow) => {
    setAllowlistAccount(account)
    setAllowlistDraft((account.model_allowlist ?? []).join(', '))
  }

  const closeAllowlistEdit = () => {
    setAllowlistAccount(null)
    setAllowlistDraft('')
  }

  const onSaveAllowlist = async () => {
    if (!allowlistAccount) return
    setBusyId(allowlistAccount.id)
    setErr(null)
    try {
      await patchAdminAccount(
        routerBaseURL,
        allowlistAccount.id,
        { model_allowlist: parseAllowlistInput(allowlistDraft) },
        { apiEnv },
      )
      closeAllowlistEdit()
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusyId(null)
    }
  }

  const onConfirmAction = async () => {
    if (!confirm) return
    if (confirm.kind === 'rotate') {
      const { account, secure } = { account: confirm.account, secure: rotateSecure }
      const id = account.id
      setConfirm(null)
      setBusyId(id)
      setErr(null)
      try {
        const res = await rotateAdminAccountKey(routerBaseURL, id, { apiEnv, secure })
        setKeyReveal({ accountId: id, adminKey: res.admin_key, kind: 'rotated' })
        setAccounts((prev) => prev.map((a) => (a.id === id ? { ...a, ...res.account } : a)))
        await load()
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e))
      } finally {
        setBusyId(null)
      }
      return
    }
    const account = confirm.account
    const nextDisabled = !account.disabled
    setConfirm(null)
    setBusyId(account.id)
    setErr(null)
    try {
      await patchAdminAccount(routerBaseURL, account.id, { disabled: nextDisabled }, { apiEnv })
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusyId(null)
    }
  }

  const openRotate = (account: AccountRow) => {
    setRotateSecure(!accountStoresPlaintext(account))
    setConfirm({ kind: 'rotate', account })
  }

  const openDelete = (id: string) => {
    setDeleteAccountId(id)
    setDeleteConfirmText('')
  }

  const closeDelete = () => {
    setDeleteAccountId(null)
    setDeleteConfirmText('')
  }

  const onConfirmDelete = async () => {
    if (!deleteAccountId || deleteConfirmText !== deleteAccountId) return
    const id = deleteAccountId
    setBusyId(id)
    setErr(null)
    try {
      await deleteAdminAccount(routerBaseURL, id, { apiEnv })
      closeDelete()
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusyId(null)
    }
  }

  const toggleAccount = confirm?.kind === 'toggle' ? confirm.account : null

  return (
    <div className="animate-fade-in mx-auto max-w-5xl space-y-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-slate-100">
            <Users className="h-6 w-6 text-cyan-400" />
            Accounts
          </h1>
          <p className="mt-1 text-sm text-slate-500">
            Multi-tenant API keys: root admin creates accounts (ak- keys); each account issues sk-
            keys for usage.
          </p>
        </div>
        {portalUrl ? (
          <a
            href={portalUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-cyan-500/30 px-3 py-1.5 text-xs font-medium text-cyan-200 hover:bg-cyan-950/40"
          >
            <ExternalLink className="h-3.5 w-3.5" />
            Account portal
          </a>
        ) : null}
      </div>

      {!hasAdminKey ? (
        <div className="rounded-lg border border-amber-500/30 bg-amber-950/20 p-4 text-sm text-amber-100">
          Set the admin API key in{' '}
          <Link to="../settings" className="text-cyan-300 underline">
            Settings
          </Link>{' '}
          to manage accounts.
        </div>
      ) : null}

      {accountKeysEnabled === false ? (
        <div className="rounded-lg border border-slate-600 bg-slate-900/50 p-4 text-sm text-slate-400">
          Account keys are disabled on this router (
          <code className="text-cyan-300">account_keys.enabled</code>).
        </div>
      ) : null}

      {err ? (
        <div className="flex items-start gap-2 rounded-lg border border-rose-500/30 bg-rose-950/20 p-3 text-sm text-rose-200">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
          {err}
        </div>
      ) : null}

      {keyReveal ? (
        <div className="rounded-lg border border-emerald-500/40 bg-emerald-950/30 p-4">
          <div className="flex items-center gap-2 text-sm font-medium text-emerald-200">
            <KeyRound className="h-4 w-4" />
            Account <code className="text-emerald-100">{keyReveal.accountId}</code>{' '}
            {keyReveal.kind === 'created' ? 'created' : 'admin key rotated'}
          </div>
          <p className="mt-2 text-xs text-slate-400">Admin key (shown once):</p>
          <pre className="mt-1 overflow-x-auto rounded bg-slate-950/80 p-2 font-mono text-xs text-cyan-200">
            {keyReveal.adminKey}
          </pre>
          <div className="mt-2 flex gap-2">
            <button
              type="button"
              onClick={() => void copyAdminKey(keyReveal.adminKey)}
              className="inline-flex items-center gap-1 text-xs text-cyan-300 hover:text-cyan-100"
            >
              <Copy className="h-3 w-3" />
              Copy
            </button>
            <button
              type="button"
              className="text-xs text-slate-500 hover:text-slate-300"
              onClick={() => setKeyReveal(null)}
            >
              Dismiss
            </button>
          </div>
        </div>
      ) : null}

      <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-200">Create account</h2>
        <div className="mt-3 space-y-3">
          <div className="flex flex-wrap gap-2">
            <input
              type="text"
              placeholder="account id (e.g. acct_ghost)"
              value={newId}
              onChange={(e) => setNewId(e.target.value)}
              className="min-w-[12rem] flex-1 rounded-md border border-slate-600 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100"
            />
            <button
              type="button"
              disabled={creating || !hasAdminKey || !newId.trim()}
              onClick={() => void onCreate()}
              className="inline-flex items-center gap-1 rounded-md border border-cyan-500/40 bg-cyan-950/40 px-3 py-2 text-sm text-cyan-200 disabled:opacity-50"
            >
              {creating ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Plus className="h-4 w-4" />
              )}
              Create
            </button>
          </div>
          <div>
            <label className="text-xs font-medium text-slate-500">Model allowlist (optional)</label>
            <input
              type="text"
              placeholder="gpt-4*, claude-* (empty = all models)"
              value={newAllowlist}
              onChange={(e) => setNewAllowlist(e.target.value)}
              className="mt-1 w-full rounded-md border border-slate-600 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100"
            />
          </div>
          <label className="flex items-center gap-2 text-sm text-slate-400">
            <input
              type="checkbox"
              checked={newSecure}
              onChange={(e) => setNewSecure(e.target.checked)}
              className="rounded border-slate-600"
            />
            Secure (do not store plaintext; key shown once)
          </label>
        </div>
      </div>

      <div className="overflow-hidden rounded-xl border border-cyan-500/15 bg-slate-900/50">
        <div className="border-b border-cyan-500/10 px-4 py-3 text-sm font-medium text-slate-200">
          Accounts ({accounts.length})
        </div>
        {loading ? (
          <div className="flex items-center gap-2 p-6 text-sm text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading…
          </div>
        ) : accounts.length === 0 ? (
          <p className="p-6 text-sm text-slate-500">No accounts yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="bg-slate-950/50 font-mono text-[10px] uppercase tracking-wider text-slate-500">
                <tr>
                  <th className="px-4 py-2">ID</th>
                  <th className="px-4 py-2">Admin key</th>
                  <th className="px-4 py-2">Allowlist</th>
                  <th className="px-4 py-2">Status</th>
                  <th className="px-4 py-2">Created</th>
                  <th className="px-4 py-2">Actions</th>
                </tr>
              </thead>
              <tbody>
                {accounts.map((a) => {
                  const busy = busyId === a.id
                  return (
                    <tr key={a.id} className="border-t border-slate-800/80">
                      <td className="px-4 py-2 font-mono text-cyan-200">{a.id}</td>
                      <td className="px-4 py-2 font-mono text-xs text-slate-400">
                        <div className="flex items-center gap-2">
                          <span>{formatKeyDigest(a.admin_key_prefix, a.admin_key_suffix)}</span>
                          {a.admin_key_plaintext ? (
                            <button
                              type="button"
                              onClick={() => void copyAdminKey(a.admin_key_plaintext!)}
                              className="inline-flex items-center rounded border border-slate-600 px-1.5 py-0.5 text-slate-300 hover:bg-slate-800"
                              title="Copy admin key"
                            >
                              <Copy className="h-3 w-3" />
                            </button>
                          ) : null}
                        </div>
                      </td>
                      <td
                        className="max-w-[14rem] truncate px-4 py-2 font-mono text-xs text-slate-400"
                        title={formatAllowlist(a.model_allowlist)}
                      >
                        {formatAllowlist(a.model_allowlist)}
                      </td>
                      <td className="px-4 py-2">
                        {a.disabled ? (
                          <span className="text-rose-400">disabled</span>
                        ) : (
                          <span className="text-emerald-400">active</span>
                        )}
                      </td>
                      <td className="px-4 py-2 text-slate-500">
                        {new Date(a.created_at).toLocaleString()}
                      </td>
                      <td className="px-4 py-2">
                        <div className="flex flex-wrap gap-1">
                          {portalUrl ? (
                            <button
                              type="button"
                              disabled={busy || !a.admin_key_plaintext || a.disabled}
                              onClick={() => void openPortal(a)}
                              className="inline-flex items-center gap-1 rounded border border-slate-600 px-2 py-1 text-xs text-slate-300 hover:bg-slate-800 disabled:opacity-50"
                              title="Open account portal (one-time sign-in)"
                            >
                              <ExternalLink className="h-3 w-3" />
                              Portal
                            </button>
                          ) : null}
                          <button
                            type="button"
                            disabled={busy || !hasAdminKey}
                            onClick={() => openAllowlistEdit(a)}
                            className="inline-flex items-center gap-1 rounded border border-slate-600 px-2 py-1 text-xs text-slate-300 hover:bg-slate-800 disabled:opacity-50"
                          >
                            Allowlist
                          </button>
                          <button
                            type="button"
                            disabled={busy || !hasAdminKey}
                            onClick={() => openRotate(a)}
                            className="inline-flex items-center gap-1 rounded border border-slate-600 px-2 py-1 text-xs text-slate-300 hover:bg-slate-800 disabled:opacity-50"
                            title="Generate a new ak- key (shown once)"
                          >
                            {busy ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : (
                              <RefreshCw className="h-3 w-3" />
                            )}
                            Rotate
                          </button>
                          <button
                            type="button"
                            disabled={busy || !hasAdminKey}
                            onClick={() => setConfirm({ kind: 'toggle', account: a })}
                            className="inline-flex items-center gap-1 rounded border border-slate-600 px-2 py-1 text-xs text-slate-300 hover:bg-slate-800 disabled:opacity-50"
                          >
                            {a.disabled ? 'Enable' : 'Disable'}
                          </button>
                          <button
                            type="button"
                            disabled={busy || !hasAdminKey}
                            onClick={() => openDelete(a.id)}
                            className="inline-flex items-center gap-1 rounded border border-rose-500/40 px-2 py-1 text-xs text-rose-300 hover:bg-rose-950/40 disabled:opacity-50"
                          >
                            <Trash2 className="h-3 w-3" />
                            Delete
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <ConfirmDialog
        open={confirm?.kind === 'rotate'}
        title="Rotate admin key"
        message={
          <>
            <p>
              Rotate admin key for{' '}
              <code className="font-mono text-cyan-300">
                {confirm?.kind === 'rotate' ? confirm.account.id : ''}
              </code>
              ? The current ak- key will stop working immediately.
            </p>
            <label className="mt-3 flex items-center gap-2 text-slate-400">
              <input
                type="checkbox"
                checked={rotateSecure}
                onChange={(e) => setRotateSecure(e.target.checked)}
                className="rounded border-slate-600"
              />
              Secure (do not store plaintext; key shown once)
            </label>
          </>
        }
        confirmLabel="Rotate"
        busy={busyId === (confirm?.kind === 'rotate' ? confirm.account.id : null)}
        onConfirm={() => void onConfirmAction()}
        onCancel={() => setConfirm(null)}
      />

      <ConfirmDialog
        open={confirm?.kind === 'toggle'}
        title={toggleAccount?.disabled ? 'Enable account' : 'Disable account'}
        message={
          <>
            {toggleAccount?.disabled ? 'Enable' : 'Disable'} account{' '}
            <code className="font-mono text-cyan-300">{toggleAccount?.id}</code>?
          </>
        }
        confirmLabel={toggleAccount?.disabled ? 'Enable' : 'Disable'}
        variant={toggleAccount?.disabled ? 'default' : 'danger'}
        busy={busyId === toggleAccount?.id}
        onConfirm={() => void onConfirmAction()}
        onCancel={() => setConfirm(null)}
      />

      <AllowlistEditDialog
        open={allowlistAccount !== null}
        accountId={allowlistAccount?.id ?? null}
        value={allowlistDraft}
        onChange={setAllowlistDraft}
        routerBaseURL={routerBaseURL}
        apiEnv={apiEnv}
        busy={busyId === allowlistAccount?.id}
        onConfirm={() => void onSaveAllowlist()}
        onCancel={closeAllowlistEdit}
      />

      <TextInputDialog
        open={deleteAccountId !== null}
        title="Delete account"
        description={
          deleteAccountId ? (
            <>
              Delete account <code className="font-mono text-rose-300">{deleteAccountId}</code> and
              all its service keys? This cannot be undone. Type the account id to confirm.
            </>
          ) : null
        }
        label="Confirm account id"
        value={deleteConfirmText}
        onChange={setDeleteConfirmText}
        placeholder={deleteAccountId ?? ''}
        confirmLabel="Delete"
        variant="danger"
        busy={busyId === deleteAccountId}
        confirmDisabled={!deleteAccountId || deleteConfirmText !== deleteAccountId}
        onConfirm={() => void onConfirmDelete()}
        onCancel={closeDelete}
      />

      <Toast message={toastMessage} />
    </div>
  )
}
