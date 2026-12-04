import type { AlertSeverity, FiringAlert } from '../../api/client'

/** How long a firing alert may be left out of the banner. */
export const ALERT_POLL_MS = 30_000

export function severityTone(severity: AlertSeverity): {
  text: string
  border: string
  bg: string
  dot: string
} {
  if (severity === 'critical') {
    return {
      text: 'text-rose-200',
      border: 'border-rose-500/40',
      bg: 'bg-rose-950/40',
      dot: 'bg-rose-400',
    }
  }
  return {
    text: 'text-amber-200',
    border: 'border-amber-500/35',
    bg: 'bg-amber-950/30',
    dot: 'bg-amber-400',
  }
}

export function countBySeverity(firing: FiringAlert[]): { critical: number; warning: number } {
  let critical = 0
  let warning = 0
  for (const a of firing) {
    if (a.severity === 'critical') critical += 1
    else warning += 1
  }
  return { critical, warning }
}

/** Worst severity present, for the banner's own colour. */
export function worstSeverity(firing: FiringAlert[]): AlertSeverity {
  return firing.some((a) => a.severity === 'critical') ? 'critical' : 'warning'
}

/**
 * Turns a rule id into a heading. The ids are stable identifiers written to the
 * event table and the webhook, so they are not phrased for humans.
 */
export function ruleTitle(ruleID: string): string {
  return ruleID.replace(/_/g, ' ').replace(/^\w/, (c) => c.toUpperCase())
}
