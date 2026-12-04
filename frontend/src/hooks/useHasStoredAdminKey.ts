import { useEffect, useState } from 'react'
import { ADMIN_KEY_STORAGE_EVENT, getStoredAdminKey, type DashboardApiEnv } from '../api/client'

export function useHasStoredAdminKey(apiEnv: DashboardApiEnv): boolean {
  const [hasKey, setHasKey] = useState(() => getStoredAdminKey(apiEnv).trim() !== '')

  useEffect(() => {
    const sync = () => {
      setHasKey(getStoredAdminKey(apiEnv).trim() !== '')
    }
    sync()
    const onChanged = (e: Event) => {
      const detail = (e as CustomEvent<{ env?: DashboardApiEnv }>).detail
      if (!detail?.env || detail.env === apiEnv) {
        sync()
      }
    }
    window.addEventListener(ADMIN_KEY_STORAGE_EVENT, onChanged)
    window.addEventListener('storage', sync)
    return () => {
      window.removeEventListener(ADMIN_KEY_STORAGE_EVENT, onChanged)
      window.removeEventListener('storage', sync)
    }
  }, [apiEnv])

  return hasKey
}
