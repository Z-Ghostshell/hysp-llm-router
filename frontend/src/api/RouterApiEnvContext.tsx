import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react'
import {
  DASHBOARD_ENV_STORAGE_KEY,
  dashboardApiBaseForEnv,
  isDashboardBcProdConfigured,
  isDashboardEnvPickerConfigured,
  isDashboardLocalConfigured,
  legacyRouterBaseURL,
  type DashboardApiEnv,
} from './client'

type RouterApiEnvContextValue = {
  /** Effective router API base: '' = same origin (proxy / gateway), else absolute URL without trailing slash. */
  routerBaseURL: string
  envPickerEnabled: boolean
  apiEnv: DashboardApiEnv
  setApiEnv: (e: DashboardApiEnv) => void
}

const RouterApiEnvContext = createContext<RouterApiEnvContextValue | null>(null)

function isStoredApiEnv(value: string | null, hasBcProd: boolean): value is DashboardApiEnv {
  return (
    value === 'local' ||
    value === 'dev' ||
    (value === 'bc-prod' && hasBcProd) ||
    (value === 'prod' && hasBcProd)
  )
}

function readInitialApiEnv(envPickerEnabled: boolean): DashboardApiEnv {
  const hasBcProd = isDashboardBcProdConfigured()
  const localConfigured = isDashboardLocalConfigured()
  if (!envPickerEnabled) {
    return 'local'
  }
  try {
    let raw = localStorage.getItem(DASHBOARD_ENV_STORAGE_KEY)
    if (raw === 'prod' && hasBcProd) {
      raw = 'bc-prod'
    }
    if (!isStoredApiEnv(raw, hasBcProd)) {
      let legacy = sessionStorage.getItem(DASHBOARD_ENV_STORAGE_KEY)
      if (legacy === 'prod' && hasBcProd) {
        legacy = 'bc-prod'
      }
      if (isStoredApiEnv(legacy, hasBcProd)) {
        const normalized = legacy as DashboardApiEnv
        try {
          localStorage.setItem(DASHBOARD_ENV_STORAGE_KEY, normalized)
          sessionStorage.removeItem(DASHBOARD_ENV_STORAGE_KEY)
        } catch {
          /* ignore */
        }
        raw = normalized
      }
    }
    if (raw === 'local' && localConfigured) {
      return 'local'
    }
    if (raw === 'dev') {
      return 'dev'
    }
    if (raw === 'bc-prod' && hasBcProd) {
      return 'bc-prod'
    }
  } catch {
    /* ignore */
  }
  const b = import.meta.env.VITE_DASHBOARD_DEFAULT_ENV
  if (b === 'local' && localConfigured) {
    return 'local'
  }
  if (b === 'dev') {
    return 'dev'
  }
  if ((b === 'bc-prod' || b === 'prod') && hasBcProd) {
    return 'bc-prod'
  }
  if (!localConfigured) {
    return 'dev'
  }
  return 'local'
}

export function RouterApiEnvProvider({ children }: { children: ReactNode }) {
  const envPickerEnabled = isDashboardEnvPickerConfigured()
  const [apiEnv, setApiEnvState] = useState<DashboardApiEnv>(() =>
    readInitialApiEnv(envPickerEnabled),
  )

  const setApiEnv = useCallback(
    (e: DashboardApiEnv) => {
      if (!envPickerEnabled) {
        return
      }
      setApiEnvState(e)
      try {
        localStorage.setItem(DASHBOARD_ENV_STORAGE_KEY, e)
      } catch {
        /* ignore */
      }
    },
    [envPickerEnabled],
  )

  const routerBaseURL = useMemo(() => {
    if (!envPickerEnabled) {
      return legacyRouterBaseURL()
    }
    return dashboardApiBaseForEnv(apiEnv)
  }, [envPickerEnabled, apiEnv])

  const value = useMemo(
    () => ({ routerBaseURL, envPickerEnabled, apiEnv, setApiEnv }),
    [routerBaseURL, envPickerEnabled, apiEnv, setApiEnv],
  )

  return <RouterApiEnvContext.Provider value={value}>{children}</RouterApiEnvContext.Provider>
}

/** Colocated hook for the provider above. */
// eslint-disable-next-line react-refresh/only-export-components -- hook must live next to provider
export function useRouterApiEnv(): RouterApiEnvContextValue {
  const ctx = useContext(RouterApiEnvContext)
  if (!ctx) {
    throw new Error('useRouterApiEnv must be used within RouterApiEnvProvider')
  }
  return ctx
}
