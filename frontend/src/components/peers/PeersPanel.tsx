import { CircleSlash, Network, PlugZap, RefreshCw, WifiOff } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { useRouterApiEnv } from '../../api/RouterApiEnvContext'
import { fetchPeers, type FleetStatus, type PeerStatus } from '../../api/client'
import { formatDateTime } from '../usage/usageFormat'

/** Peer health changes on the exchange interval (1s), so poll modestly. */
const POLL_MS = 15_000

/**
 * Cross-instance usage exchange, per peer. This is the panel that answers "are
 * we still sharing quotas", which no other view can show: a broken exchange
 * looks like healthy traffic right up until the vendor starts refusing it.
 */
export default function PeersPanel() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [fleet, setFleet] = useState<FleetStatus | null>(null)
  const [err, setErr] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      setFleet(await fetchPeers(routerBaseURL, { apiEnv }))
      setErr(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void load()
    const id = window.setInterval(() => void load(), POLL_MS)
    return () => window.clearInterval(id)
  }, [load])

  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
          <Network className="h-4 w-4 text-cyan-400/90" />
          Peer instances
        </h2>
        <button
          type="button"
          onClick={() => void load()}
          className="flex items-center gap-1.5 rounded-md border border-cyan-500/30 px-2 py-1 text-xs text-cyan-200 hover:bg-cyan-950/40"
        >
          <RefreshCw className="h-3 w-3" />
          Refresh
        </button>
      </div>

      {err ? <p className="mt-3 text-sm text-amber-300/90">{err}</p> : null}

      {fleet && !fleet.enabled ? (
        <p className="mt-3 text-sm text-slate-500">
          Quotas are not shared with any other instance. Each router limits against its own windows,
          so several of them on one vendor account will together admit more than the account allows.
          Enable a peer under <code className="text-cyan-500/90">cluster.peers</code> to federate.
        </p>
      ) : null}

      {fleet?.enabled ? (
        <>
          <div className="mt-3 flex flex-wrap items-baseline gap-x-4 gap-y-1 font-mono text-[11px] text-slate-500">
            <span>
              this instance <span className="text-slate-300">{fleet.instance_id || '—'}</span>
            </span>
            <span>exchange every {fleet.interval}</span>
            <span>stale after {fleet.stale_after}</span>
            <span
              className={fleet.limit_scale < fleet.headroom_ratio ? 'text-amber-300' : undefined}
              title="Fraction of each configured limit admission currently enforces"
            >
              admitting at {(fleet.limit_scale * 100).toFixed(0)}% of limits
            </span>
          </div>
          <ul className="mt-3 space-y-2">
            {fleet.peers.map((p) => (
              <PeerRow key={p.id} peer={p} />
            ))}
          </ul>
        </>
      ) : null}
    </div>
  )
}

type PeerTone = {
  icon: typeof PlugZap
  label: string
  className: string
  border: string
}

/**
 * A peer nobody turned on has to read differently from one that cannot be
 * reached: the first is a decision, the second is an outage.
 */
function toneFor(p: PeerStatus): PeerTone {
  if (!p.enabled) {
    return {
      icon: CircleSlash,
      label: 'off',
      className: 'text-slate-500',
      border: 'border-slate-700',
    }
  }
  if (!p.reachable) {
    return {
      icon: WifiOff,
      label: 'never answered',
      className: 'text-rose-300',
      border: 'border-rose-500/30',
    }
  }
  if (p.stale) {
    return {
      icon: WifiOff,
      label: 'silent',
      className: 'text-amber-300',
      border: 'border-amber-500/35',
    }
  }
  return {
    icon: PlugZap,
    label: 'exchanging',
    className: 'text-emerald-300',
    border: 'border-emerald-500/25',
  }
}

function PeerRow({ peer }: { peer: PeerStatus }) {
  const tone = toneFor(peer)
  const Icon = tone.icon
  return (
    <li className={`rounded-lg border bg-slate-950/40 p-3 ${tone.border}`}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div className="flex items-center gap-2">
          <Icon className={`h-4 w-4 shrink-0 ${tone.className}`} />
          <span className="font-mono text-sm text-slate-200">{peer.id}</span>
          <span className={`text-xs ${tone.className}`}>{tone.label}</span>
        </div>
        <span className="truncate font-mono text-[11px] text-slate-600">
          {peer.base_url || 'no base_url'}
        </span>
      </div>
      {peer.enabled ? (
        <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px] text-slate-500">
          <span className={peer.stale ? 'text-amber-300' : undefined}>
            silent {formatSeconds(peer.silent_seconds)}
          </span>
          <span>
            last ok{' '}
            {peer.last_success_at ? formatDateTime(peer.last_success_at) : <span>never</span>}
          </span>
          <span>
            {peer.exchanges_sent_total.toLocaleString()} sent ·{' '}
            {peer.exchanges_received_total.toLocaleString()} received
          </span>
          {peer.exchanges_failed_total > 0 ? (
            <span className="text-amber-300/80">
              {peer.exchanges_failed_total.toLocaleString()} failed
              {peer.consecutive_failures > 0 ? ` (${peer.consecutive_failures} in a row)` : ''}
            </span>
          ) : null}
          <span>{peer.quotas_applied_total.toLocaleString()} quota deltas applied</span>
          {peer.unknown_quotas_total > 0 ? (
            <span
              className="text-amber-300/80"
              title="Quota keys this instance does not route: the two configs disagree"
            >
              {peer.unknown_quotas_total.toLocaleString()} unknown keys
            </span>
          ) : null}
        </div>
      ) : null}
      {peer.enabled && peer.last_error ? (
        <p
          className="mt-1.5 truncate font-mono text-[11px] text-rose-300/70"
          title={peer.last_error}
        >
          {peer.last_error}
        </p>
      ) : null}
    </li>
  )
}

function formatSeconds(s: number): string {
  if (!Number.isFinite(s) || s < 0) return '—'
  if (s < 60) return `${s.toFixed(0)}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${(s % 60).toFixed(0)}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}
