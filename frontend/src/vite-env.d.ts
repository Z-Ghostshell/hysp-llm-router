/// <reference types="vite/client" />

/** https://w3c.github.io/audio-session/#dom-audiocontext-setsinkid */
interface AudioContext {
  setSinkId?(
    sinkId: string | { type: 'none' } | { type: 'deviceId'; id: string },
  ): Promise<undefined>
}

interface ImportMetaEnv {
  /** Empty = same origin (docker gateway or Vite dev proxy). */
  readonly VITE_HYSP_LLM_ROUTER_BASE_URL?: string
  /** Subpath for production (e.g. /dashboard/); omit for local dev at /. */
  readonly VITE_DASHBOARD_BASE?: string
  /** Dev-only: where Vite proxies /v1, /health, /metrics (default http://127.0.0.1:8080). */
  readonly VITE_DEV_PROXY_API?: string
  /** `make frontend-dev PRJ=llm-router-gw`: session default for the API env picker (`local` | `dev` | `bc-prod`). */
  readonly VITE_DASHBOARD_DEFAULT_ENV?: string
  /** Loopback router base URL for the picker (from servers.yaml local.api_*). */
  readonly VITE_DASHBOARD_API_LOCAL?: string
  /** Remote dev router base URL for the picker (from servers.yaml dev.vite). */
  readonly VITE_DASHBOARD_API_DEV?: string
  /** Remote bc-prod router base URL for the picker (from servers.yaml bc-prod.vite; local dev only). */
  readonly VITE_DASHBOARD_API_BC_PROD?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}
