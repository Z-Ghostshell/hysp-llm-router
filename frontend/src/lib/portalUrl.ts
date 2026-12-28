import type { DashboardApiEnv } from '../api/client'

/** Customer portal URL for the selected dashboard API env, or null when no portal is deployed. */
export function portalUrlForEnv(apiEnv: DashboardApiEnv, routerBaseURL: string): string | null {
  // The standalone distribution does not include an account portal.
  if (import.meta.env.VITE_ACCOUNT_PORTAL_ENABLED !== 'true') return null
  const base = routerBaseURL.trim()
  if (!base) {
    if (typeof window !== 'undefined') {
      return `${window.location.origin}/portal/`
    }
    return '/portal/'
  }

  // Loopback Vite portal only when the dashboard actually targets the local API.
  if (apiEnv === 'local') {
    const localApi = (import.meta.env.VITE_DASHBOARD_API_LOCAL ?? '').trim().replace(/\/$/, '')
    if (localApi && base === localApi) {
      const raw = (import.meta.env.VITE_PORTAL_URL_LOCAL ?? '').trim()
      if (!raw) {
        return null
      }
      return raw.endsWith('/') ? raw : `${raw}/`
    }
  }

  return `${base.replace(/\/$/, '')}/portal/`
}
