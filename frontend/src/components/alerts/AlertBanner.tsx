import { AlertTriangle } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useRouterApiEnv } from '../../api/RouterApiEnvContext'
import { fetchAlerts, type FiringAlert } from '../../api/client'
import { useHasStoredAdminKey } from '../../hooks/useHasStoredAdminKey'
import { ALERT_POLL_MS, countBySeverity, severityTone, worstSeverity } from './alertFormat'

/**
 * Sits above every page while anything is firing. The alerts worth this much
 * screen space are the ones invisible everywhere else — a peer that stopped
 * reporting looks exactly like a healthy router until the vendor pushes back.
 */
export default function AlertBanner() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [firing, setFiring] = useState<FiringAlert[]>([])
  const hasAdminKey = useHasStoredAdminKey(apiEnv)

  const load = useCallback(async () => {
    if (!hasAdminKey) {
      setFiring([])
      return
    }
    try {
      const state = await fetchAlerts(routerBaseURL, { apiEnv, limit: 1 })
      setFiring(state.firing ?? [])
    } catch {
      // A banner cannot report its own failure without becoming the noise it is
      // meant to surface; the Alerts page shows the error.
      setFiring([])
    }
  }, [routerBaseURL, apiEnv, hasAdminKey])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount
    void load()
    const id = window.setInterval(() => void load(), ALERT_POLL_MS)
    return () => window.clearInterval(id)
  }, [load])

  if (firing.length === 0) return null

  const tone = severityTone(worstSeverity(firing))
  const { critical, warning } = countBySeverity(firing)
  const lead = firing[0]

  return (
    <Link
      to="alerts"
      className={`mb-4 flex items-start gap-2 rounded-xl border px-3 py-2 text-sm transition-colors hover:brightness-125 ${tone.border} ${tone.bg} ${tone.text}`}
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
      <div className="min-w-0">
        <div className="font-medium">
          {critical > 0 ? `${critical} critical` : null}
          {critical > 0 && warning > 0 ? ' · ' : null}
          {warning > 0 ? `${warning} warning` : null}
          {firing.length === 1 ? '' : ' alerts'} firing
        </div>
        <div className="truncate text-xs opacity-80">
          {lead.summary} · {lead.active_for}
        </div>
      </div>
    </Link>
  )
}
