/** Legacy single-key session storage (pre–per-env localStorage). */
const ADMIN_KEY_SESSION_LEGACY = 'hysp-llm-router-admin-key'
const INBOUND_KEY_SESSION_LEGACY = 'hysp-llm-router-inbound-key'

const ADMIN_KEY_PREFIX = 'hysp-llm-router-admin-key'
const INBOUND_KEY_PREFIX = 'hysp-llm-router-inbound-key'

export const ADMIN_KEY_STORAGE_EVENT = 'hysp-llm-router-admin-key-changed'

export const DASHBOARD_ENV_STORAGE_KEY = 'hysp-llm-router-dashboard-api-env'

declare global {
  interface Window {
    /**
     * Runtime config injected by the Docker entrypoint (docker-entrypoint.sh) from the
     * LLM_ROUTER_DASHBOARD_API_BASE_URL deployment env. Lets one image serve different
     * clusters: when `apiBaseUrl` is a string (including ''), the dashboard talks to that
     * single router (''/empty = same origin) and the dev/prod env picker is disabled.
     */
    __LLM_ROUTER_DASHBOARD__?: { apiBaseUrl?: string }
  }
}

/**
 * Runtime single-router override. Returns the configured base (trailing slash stripped, ''
 * = same origin) when a string was injected, otherwise undefined (no override -> build-time
 * VITE_DASHBOARD_API_* picker config applies).
 */
export function runtimeRouterBaseURL(): string | undefined {
  if (typeof window === 'undefined') return undefined
  const v = window.__LLM_ROUTER_DASHBOARD__?.apiBaseUrl
  return typeof v === 'string' ? v.replace(/\/$/, '') : undefined
}

export type DashboardApiEnv = 'local' | 'dev' | 'bc-prod'

const ALL_DASHBOARD_ENVS: DashboardApiEnv[] = ['local', 'dev', 'bc-prod']

function scopedAdminKey(env: DashboardApiEnv): string {
  return `${ADMIN_KEY_PREFIX}:${env}`
}

function scopedInboundKey(env: DashboardApiEnv): string {
  return `${INBOUND_KEY_PREFIX}:${env}`
}

function readLocal(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

function writeLocal(key: string, value: string): void {
  try {
    if (value === '') {
      localStorage.removeItem(key)
    } else {
      localStorage.setItem(key, value)
    }
  } catch {
    /* ignore */
  }
}

/**
 * If session had legacy global keys, copy into every per-env slot that is still empty, then drop session keys.
 */
function migrateLegacySessionKeys(): void {
  try {
    const adminLegacy = sessionStorage.getItem(ADMIN_KEY_SESSION_LEGACY)
    const inboundLegacy = sessionStorage.getItem(INBOUND_KEY_SESSION_LEGACY)
    if (adminLegacy && adminLegacy.trim() !== '') {
      for (const e of ALL_DASHBOARD_ENVS) {
        const k = scopedAdminKey(e)
        if (!(localStorage.getItem(k) ?? '').trim()) {
          localStorage.setItem(k, adminLegacy)
        }
      }
      sessionStorage.removeItem(ADMIN_KEY_SESSION_LEGACY)
    }
    if (inboundLegacy && inboundLegacy.trim() !== '') {
      for (const e of ALL_DASHBOARD_ENVS) {
        const k = scopedInboundKey(e)
        if (!(localStorage.getItem(k) ?? '').trim()) {
          localStorage.setItem(k, inboundLegacy)
        }
      }
      sessionStorage.removeItem(INBOUND_KEY_SESSION_LEGACY)
    }
  } catch {
    /* ignore */
  }
}

/** Loopback/local API URL is set (`make frontend-dev PRJ=llm-router-gw`). Hosted builds omit this. */
export function isDashboardLocalConfigured(): boolean {
  return (import.meta.env.VITE_DASHBOARD_API_LOCAL ?? '').trim() !== ''
}

/** Local dev: LOCAL+DEV from `make frontend-dev PRJ=llm-router-gw`. Hosted cluster builds omit picker via runtime env. */
export function isDashboardEnvPickerConfigured(): boolean {
  // Runtime single-router override (a deployed same-origin router) pins one endpoint -> no picker.
  if (runtimeRouterBaseURL() !== undefined) return false
  const dev = (import.meta.env.VITE_DASHBOARD_API_DEV ?? '').trim()
  const local = (import.meta.env.VITE_DASHBOARD_API_LOCAL ?? '').trim()
  return local !== '' && dev !== ''
}

/** True when **`bc-prod.vite`** injected **`VITE_DASHBOARD_API_BC_PROD`** (local `make frontend-dev` only). */
export function isDashboardBcProdConfigured(): boolean {
  return (import.meta.env.VITE_DASHBOARD_API_BC_PROD ?? '').trim() !== ''
}

export function dashboardApiBaseForEnv(env: DashboardApiEnv): string {
  const raw =
    env === 'local'
      ? (import.meta.env.VITE_DASHBOARD_API_LOCAL ?? '').trim()
      : env === 'bc-prod'
        ? (import.meta.env.VITE_DASHBOARD_API_BC_PROD ?? '').trim()
        : (import.meta.env.VITE_DASHBOARD_API_DEV ?? '').trim()
  return raw.replace(/\/$/, '')
}

/**
 * Production / static builds: same-origin when unset; else explicit `VITE_HYSP_LLM_ROUTER_BASE_URL`.
 * Not used when the env picker is configured.
 */
export function legacyRouterBaseURL(): string {
  // Runtime override wins (deploy-time LLM_ROUTER_DASHBOARD_API_BASE_URL); '' = same origin.
  const runtime = runtimeRouterBaseURL()
  if (runtime !== undefined) {
    return runtime
  }
  const u = import.meta.env.VITE_HYSP_LLM_ROUTER_BASE_URL
  if (typeof u === 'string' && u.trim() !== '') {
    return u.replace(/\/$/, '')
  }
  return ''
}

function joinRouterPath(routerBaseURL: string, path: string): string {
  const p = path.startsWith('/') ? path : `/${path}`
  const b = routerBaseURL.trim()
  if (!b) {
    return p
  }
  return `${b.replace(/\/$/, '')}${p}`
}

/** Fallback when capabilities are unknown (older router or edited JSON). Realtime models use /v1/realtime. */
export function isRouterRealtimeModel(modelId: string): boolean {
  const m = modelId.toLowerCase()
  return m.startsWith('gpt-realtime') || m.startsWith('gemini-live-')
}

/** Vertex Gemini Live: no `realtime` WebSocket subprotocol (OpenAI Realtime is different on the wire). */
export function isRouterVertexLiveModel(modelId: string): boolean {
  return modelId.toLowerCase().startsWith('gemini-live-')
}

/**
 * WebSocket URL for the router's Realtime proxy. `apiKey` is appended as `?api_key=` because
 * browsers cannot set Authorization on WebSocket; see authorizeKey in the Go server.
 */
export function getRouterRealtimeWebSocketUrl(
  routerBaseURL: string,
  model: string,
  options?: { apiKey?: string },
): string {
  const base = routerBaseURL.trim()
  const origin =
    base === ''
      ? typeof window !== 'undefined'
        ? (window.location.protocol === 'https:' ? 'wss' : 'ws') + '://' + window.location.host
        : 'ws://127.0.0.1:8080'
      : (() => {
          const p = new URL(base.startsWith('//') ? `https:${base}` : base)
          return (p.protocol === 'https:' ? 'wss' : 'ws') + '://' + p.host
        })()
  const u = new URL('/v1/realtime', origin.endsWith('/') ? origin : origin + '/')
  u.searchParams.set('model', model.trim())
  const k = options?.apiKey?.trim()
  if (k) {
    u.searchParams.set('api_key', k)
  }
  return u.toString()
}

export function getStoredAdminKey(env: DashboardApiEnv): string {
  migrateLegacySessionKeys()
  return readLocal(scopedAdminKey(env))
}

export function setStoredAdminKey(value: string, env: DashboardApiEnv): void {
  migrateLegacySessionKeys()
  writeLocal(scopedAdminKey(env), value.trim())
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(ADMIN_KEY_STORAGE_EVENT, { detail: { env } }))
  }
}

function authHeaders(env: DashboardApiEnv): Record<string, string> {
  const k = getStoredAdminKey(env).trim()
  if (!k) {
    return {}
  }
  return { Authorization: `Bearer ${k}` }
}

export function getStoredRouterApiKey(env: DashboardApiEnv): string {
  migrateLegacySessionKeys()
  return readLocal(scopedInboundKey(env))
}

export function setStoredRouterApiKey(value: string, env: DashboardApiEnv): void {
  migrateLegacySessionKeys()
  writeLocal(scopedInboundKey(env), value.trim())
}

function routerAuthHeaders(env: DashboardApiEnv): Record<string, string> {
  const k = getStoredRouterApiKey(env).trim()
  if (!k) {
    return {}
  }
  return { Authorization: `Bearer ${k}` }
}

/** Default storage slot when callers omit `apiEnv` (single-env / legacy builds). */
function resolveDashboardApiEnv(apiEnv?: DashboardApiEnv): DashboardApiEnv {
  return apiEnv ?? 'local'
}

/** Inbound router API shape for a logical model (from GET /v1/models). */
export type InboundClientAPI = {
  id: string
  label: string
}

export type ModelsListResponse = {
  object: string
  data: {
    id: string
    object: string
    owned_by?: string
    capabilities?: string[]
    input_modalities?: Array<'text' | 'image' | 'audio' | 'video'>
    /** Distinct provider ids from routing.accounts (chat / realtime model lists). */
    accounts?: string[]
    /** Which client-facing router paths apply (OpenAI chat, Anthropic messages, Gemini native, …). */
    inbound_client_apis?: InboundClientAPI[]
  }[]
}

export type FetchRouterModelsOptions = {
  /** Filter: GET /v1/models?capability=… */
  capability?: 'chat' | 'realtime' | 'image' | 'video' | 'audio' | 'ocr' | 'embedding'
  /** Which dashboard env’s stored router API key to use (localStorage per env). */
  apiEnv?: DashboardApiEnv
}

export async function fetchRouterModels(
  routerBaseURL: string,
  options?: FetchRouterModelsOptions,
): Promise<ModelsListResponse> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const path = joinRouterPath(routerBaseURL, '/v1/models')
  const q = new URLSearchParams()
  if (options?.capability) {
    q.set('capability', options.capability)
  }
  const url = q.size ? `${path}?${q.toString()}` : path
  const res = await fetch(url, {
    method: 'GET',
    headers: { ...routerAuthHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as ModelsListResponse
}

export async function fetchRealtimeModels(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<ModelsListResponse> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  return fetchRouterModels(routerBaseURL, { capability: 'realtime', apiEnv: env })
}

/** Logical embedding models: GET /v1/models?capability=embedding */
export async function fetchEmbeddingModels(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<ModelsListResponse> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  return fetchRouterModels(routerBaseURL, { capability: 'embedding', apiEnv: env })
}

export async function fetchHealth(routerBaseURL: string): Promise<{
  ok: boolean
  text: string
  status: number
}> {
  const res = await fetch(joinRouterPath(routerBaseURL, '/health'), { method: 'GET' })
  const text = await res.text()
  return { ok: res.ok, text: text.trim(), status: res.status }
}

export type DashboardMeta = {
  /** True when inbound auth is required (shared key or account keys). */
  router_inbound_key_required: boolean
  /** True when `router.admin_api_key_env` is set (dashboard must send admin Bearer for protected admin routes). */
  admin_api_key_required: boolean
  /** True when multi-tenant account API keys are enabled. */
  account_keys_enabled?: boolean
}

/**
 * Unauthenticated: whether the router requires an inbound client API key (`router.api_key_env`).
 */
export async function fetchDashboardMeta(routerBaseURL: string): Promise<DashboardMeta> {
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/dashboard/meta'), { method: 'GET' })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as DashboardMeta
}

/** One (model, provider) routing row served by an admission gate. */
export type GateMember = {
  section: string
  model: string
  provider: string
  kind?: string
  breaker_open: boolean
  breaker_trips_total: number
}

export type GateStats = {
  active: number
  waiting: number
  capacity: number
  queue_depth: number
  rpm_in_window: number
  tpm_in_window: number
  eta_seconds: number
  max_rpm?: number
  max_tpm?: number
  max_concurrency?: number
  rejected_total: number
  rpm_throttled_total: number
  tpm_throttled_total: number
  queue_abandoned_total: number
}

/** One admission gate, with every routing row sharing its quota window. */
export type GateSnapshot = {
  quota_key: string
  model: string
  provider: string
  members?: GateMember[]
  stats: GateStats
}

export type AdminOverview = {
  auth: string
  health: string
  models: string[]
  version: string
  gates?: GateSnapshot[]
}

export async function fetchAdminOverview(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<AdminOverview> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/overview'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as AdminOverview
}

// --- Quota telemetry (admin) ---

export type QuotaMember = {
  section: string
  model: string
  provider: string
  kind?: string
}

/** What one instance has contributed to a shared window. */
export type QuotaPeerUsage = {
  rpm: number
  tpm: number
}

/** Live state of one rate-limit boundary. Limits of 0 mean "not limited". */
export type QuotaState = {
  quota_key: string
  members: QuotaMember[]
  max_rpm: number
  /** The ceiling admission enforces: max_rpm reduced by the peer headroom/clamp. */
  effective_max_rpm: number
  rpm_in_window: number
  max_tpm: number
  effective_max_tpm: number
  tpm_in_window: number
  /**
   * The same windows split by who spent them. On a quota shared across
   * instances, "almost full but hardly any of it ours" is the common case.
   */
  local_rpm_in_window: number
  local_tpm_in_window: number
  peer_rpm_in_window: number
  peer_tpm_in_window: number
  peers?: Record<string, QuotaPeerUsage>
  /** Present with scope=fleet: the window attributed per instance. */
  by_instance?: Record<string, QuotaPeerUsage>
  max_concurrency: number
  queue_capacity: number
  active: number
  waiting: number
  queue_depth: number
  eta_seconds: number
  breaker_open: boolean
  rejected_total: number
  rpm_throttled_total: number
  tpm_throttled_total: number
  queue_abandoned_total: number
  breaker_trips_total: number
  rpm_utilization: number
  tpm_utilization: number
  /** The tighter of the two utilizations — the one that throttles first. */
  utilization: number
}

export type QuotaScope = 'local' | 'fleet'

export type QuotaSnapshot = {
  at: string
  instance_id: string
  interval: string
  scope: QuotaScope
  /** False when sampling runs without a database (live view only, no history). */
  persisted: boolean
  samples_dropped_total: number
  quotas: QuotaState[]
}

export type QuotaSamplingMeta = {
  enabled: boolean
  sampling: boolean
  row_count?: number
  earliest?: string
  latest?: string
}

export type QuotaTimeseriesPoint = {
  t: string
  samples: number
  rpm_limit: number
  rpm_effective_limit: number
  rpm_in_window_avg: number
  rpm_in_window_max: number
  tpm_limit: number
  tpm_effective_limit: number
  tpm_in_window_avg: number
  tpm_in_window_max: number
  /** The averages split by source, so a chart can stack local under peer. */
  local_rpm_in_window_avg: number
  peer_rpm_in_window_avg: number
  local_tpm_in_window_avg: number
  peer_tpm_in_window_avg: number
  active_max: number
  waiting_max: number
  eta_seconds_max: number
  breaker_open: boolean
  rejected_total: number
  rpm_throttled_total: number
  tpm_throttled_total: number
  queue_abandoned_total: number
  breaker_trips_total: number
}

export type QuotaTimeseries = {
  bucket: string
  range: { from: string; to: string }
  quota_key: string
  points: QuotaTimeseriesPoint[]
}

export type QuotaQueryParams = {
  quota_key?: string
  instance_id?: string
  scope?: QuotaScope
  from?: string
  to?: string
  bucket?: string
  apiEnv?: DashboardApiEnv
}

async function fetchQuotaAdmin<T>(
  routerBaseURL: string,
  path: string,
  params: QuotaQueryParams,
): Promise<T> {
  const env = resolveDashboardApiEnv(params.apiEnv)
  const q = new URLSearchParams()
  if (params.quota_key) q.set('quota_key', params.quota_key)
  if (params.instance_id) q.set('instance_id', params.instance_id)
  if (params.scope) q.set('scope', params.scope)
  if (params.from) q.set('from', params.from)
  if (params.to) q.set('to', params.to)
  if (params.bucket) q.set('bucket', params.bucket)
  const qs = q.toString()
  const res = await fetch(joinRouterPath(routerBaseURL, path) + (qs ? `?${qs}` : ''), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as T
}

/** Live quota windows. Served from memory, so it works without a database. */
export async function fetchQuotas(
  routerBaseURL: string,
  params?: QuotaQueryParams,
): Promise<QuotaSnapshot> {
  return fetchQuotaAdmin<QuotaSnapshot>(routerBaseURL, '/v1/admin/quotas', params ?? {})
}

export async function fetchQuotaSamplingMeta(
  routerBaseURL: string,
  params?: QuotaQueryParams,
): Promise<QuotaSamplingMeta> {
  return fetchQuotaAdmin<QuotaSamplingMeta>(routerBaseURL, '/v1/admin/quotas/meta', params ?? {})
}

export async function fetchQuotaTimeseries(
  routerBaseURL: string,
  params?: QuotaQueryParams,
): Promise<QuotaTimeseries> {
  return fetchQuotaAdmin<QuotaTimeseries>(
    routerBaseURL,
    '/v1/admin/quotas/timeseries',
    params ?? {},
  )
}

// --- Ephemeral routing pins (admin) ---

export type RoutingCandidate = {
  provider: string
  kind?: string
  quota?: string
}

export type RoutingRow = {
  model: string
  section: string
  strategy: string
  yaml_default: RoutingCandidate
  active: RoutingCandidate
  pinned: boolean
  candidates: RoutingCandidate[]
}

export type RoutingSnapshot = {
  ephemeral: boolean
  note?: string
  models: RoutingRow[]
}

function routingModelPath(model: string): string {
  return `/v1/admin/routing/${model
    .split('/')
    .map((seg) => encodeURIComponent(seg))
    .join('/')}`
}

export async function fetchRouting(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<RoutingSnapshot> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/routing'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as RoutingSnapshot
}

export async function putRoutingPin(
  routerBaseURL: string,
  model: string,
  body: { provider: string; kind?: string },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<RoutingRow> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, routingModelPath(model)), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json', ...authHeaders(env) },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as RoutingRow
}

export async function deleteRoutingPin(
  routerBaseURL: string,
  model: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<void> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, routingModelPath(model)), {
    method: 'DELETE',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
}

// --- Cross-instance usage exchange (admin) ---

/** One peer's exchange health, as this instance sees it. */
export type PeerStatus = {
  id: string
  base_url: string
  /** False when the edge is wired up but deliberately turned off. */
  enabled: boolean
  /** No exchange has succeeded within stale_after: its spending is unknown. */
  stale: boolean
  /** False until an exchange with this peer has ever succeeded. */
  reachable: boolean
  silent_seconds: number
  last_success_at?: string
  last_attempt_at?: string
  last_error?: string
  consecutive_failures: number
  exchanges_sent_total: number
  exchanges_received_total: number
  exchanges_failed_total: number
  quotas_applied_total: number
  /** Deltas dropped because this instance does not route that quota key. */
  unknown_quotas_total: number
}

export type FleetStatus = {
  instance_id: string
  enabled: boolean
  interval: string
  stale_after: string
  /** Fraction of each configured limit admission currently enforces. */
  limit_scale: number
  headroom_ratio: number
  peers: PeerStatus[]
}

export async function fetchPeers(
  routerBaseURL: string,
  params?: { apiEnv?: DashboardApiEnv },
): Promise<FleetStatus> {
  return fetchQuotaAdmin<FleetStatus>(routerBaseURL, '/v1/admin/peers', {
    apiEnv: params?.apiEnv,
  })
}

// --- Built-in alerting (admin) ---

export type AlertSeverity = 'critical' | 'warning'

export type FiringAlert = {
  rule_id: string
  severity: AlertSeverity
  subject_kind: 'quota' | 'peer' | 'instance'
  subject: string
  summary: string
  value: number
  threshold: number
  since: string
  active_for: string
  active_for_seconds: number
}

export type AlertEvent = {
  at: string
  instance_id: string
  rule_id: string
  subject: string
  state: 'firing' | 'resolved'
  severity: AlertSeverity
  value: number
  threshold: number
  summary: string
}

export type AlertRule = {
  id: string
  severity: AlertSeverity
  subject_kind: string
  for_seconds: number
  description: string
}

export type AlertsState = {
  enabled: boolean
  instance_id: string
  interval: string
  evaluated_at?: string | null
  firing: FiringAlert[]
  /** False when the router has no database, in which case history is empty. */
  history_available: boolean
  history: AlertEvent[]
  rules: AlertRule[]
}

export type AlertsQueryParams = {
  rule_id?: string
  subject?: string
  from?: string
  to?: string
  limit?: number
  apiEnv?: DashboardApiEnv
}

export async function fetchAlerts(
  routerBaseURL: string,
  params?: AlertsQueryParams,
): Promise<AlertsState> {
  const env = resolveDashboardApiEnv(params?.apiEnv)
  const q = new URLSearchParams()
  if (params?.rule_id) q.set('rule_id', params.rule_id)
  if (params?.subject) q.set('subject', params.subject)
  if (params?.from) q.set('from', params.from)
  if (params?.to) q.set('to', params.to)
  if (params?.limit) q.set('limit', String(params.limit))
  const qs = q.toString()
  const res = await fetch(
    joinRouterPath(routerBaseURL, '/v1/admin/alerts') + (qs ? `?${qs}` : ''),
    {
      method: 'GET',
      headers: { ...authHeaders(env) },
    },
  )
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as AlertsState
}

// --- Usage analytics (admin) ---

export type UsageModality = 'lm' | 'tts' | 'image' | 'video'

export type UsageGroupBy =
  | 'provider_id'
  | 'provider_kind'
  | 'logical_model'
  | 'upstream_model'
  | 'endpoint'
  | 'account_id'
  | 'api_key_id'

export type UsageMeta = {
  enabled: boolean
  row_count?: number
  earliest?: string
  latest?: string
  providers?: string[]
}

export type UsageTotals = {
  requests: number
  success_count: number
  success_rate: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  tokens_parse_miss: number
  unit_kind?: string
  units: number
  unit_secondary: number
}

export type UsageLatency = {
  queue_wait_p50?: number | null
  queue_wait_p95?: number | null
  ttfb_p50?: number | null
  ttfb_p95?: number | null
  decode_p50?: number | null
  decode_p95?: number | null
  total_p50?: number | null
  total_p95?: number | null
}

export type UsageBreakdownRow = {
  group: string
  key: string
  requests: number
  success_count: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  units: number
  share_requests: number
}

export type UsageSummary = {
  range: { from: string; to: string }
  group_by: UsageGroupBy
  totals: UsageTotals
  latency_ms: UsageLatency
  breakdown: UsageBreakdownRow[] | null
}

export type UsageTimeseriesPoint = {
  t: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  units: number
  unit_secondary: number
}

export type UsageTimeseries = {
  bucket: string
  range: { from: string; to: string }
  points: UsageTimeseriesPoint[]
}

export type UsageRecord = {
  id: number
  request_id: string
  created_at: string
  endpoint: string
  modality: string
  provider_id?: string | null
  provider_kind?: string | null
  logical_model?: string | null
  upstream_model?: string | null
  account_id?: string | null
  api_key_id?: number | null
  stream: boolean
  status_code: number
  success: boolean
  queue_wait_ms: number
  upstream_headers_ms: number
  ttfb_ms: number
  decode_ms: number
  total_ms: number
  input_tokens?: number | null
  output_tokens?: number | null
  cache_read_tokens?: number | null
  cache_write_tokens?: number | null
  reasoning_tokens?: number | null
  total_tokens?: number | null
  image_input_tokens?: number | null
  image_cached_tokens?: number | null
  image_output_tokens?: number | null
  unit_kind?: string | null
  units?: number | null
  unit_secondary?: number | null
  usage_json?: unknown
}

export type UsageRecordsPage = {
  range: { from: string; to: string }
  total: number
  limit: number
  offset: number
  records: UsageRecord[]
}

export type UsageQueryParams = {
  from?: string
  to?: string
  modality?: UsageModality
  group_by?: UsageGroupBy
  endpoint?: string
  provider_id?: string
  account_id?: string
  all?: boolean
  bucket?: string
  limit?: number
  offset?: number
  apiEnv?: DashboardApiEnv
}

function usageQueryString(params: UsageQueryParams): string {
  const q = new URLSearchParams()
  if (params.from) q.set('from', params.from)
  if (params.to) q.set('to', params.to)
  if (params.modality) q.set('modality', params.modality)
  if (params.group_by) q.set('group_by', params.group_by)
  if (params.endpoint) q.set('endpoint', params.endpoint)
  if (params.provider_id) q.set('provider_id', params.provider_id)
  if (params.account_id) q.set('account_id', params.account_id)
  if (params.all) q.set('all', 'true')
  if (params.bucket) q.set('bucket', params.bucket)
  if (params.limit != null) q.set('limit', String(params.limit))
  if (params.offset != null) q.set('offset', String(params.offset))
  const s = q.toString()
  return s ? `?${s}` : ''
}

async function fetchUsageAdmin<T>(
  routerBaseURL: string,
  path: string,
  params: UsageQueryParams,
): Promise<T> {
  const env = resolveDashboardApiEnv(params.apiEnv)
  const url = joinRouterPath(routerBaseURL, path) + usageQueryString(params)
  const res = await fetch(url, {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as T
}

export async function fetchUsageMeta(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<UsageMeta> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/usage/meta'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as UsageMeta
}

export async function fetchUsageSummary(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageSummary> {
  return fetchUsageAdmin<UsageSummary>(routerBaseURL, '/v1/admin/usage/summary', params ?? {})
}

export async function fetchUsageTimeseries(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageTimeseries> {
  return fetchUsageAdmin<UsageTimeseries>(routerBaseURL, '/v1/admin/usage/timeseries', params ?? {})
}

export type UsageCostEstimate = {
  range: { from: string; to: string }
  total: number
  input: number
  input_uncached: number
  input_cached: number
  output: number
  image_input?: number
  image_output?: number
  rows: number
  priced_rows: number
}

export async function fetchUsageCostEstimate(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageCostEstimate> {
  return fetchUsageAdmin<UsageCostEstimate>(
    routerBaseURL,
    '/v1/admin/usage/cost-estimate',
    params ?? {},
  )
}

export type UsageCostTimeseriesPoint = {
  t: string
  input_uncached: number
  input_cached: number
  input: number
  output: number
  image_input?: number
  image_output?: number
  total: number
}

export type UsageCostTimeseries = {
  bucket: string
  range: { from: string; to: string }
  points: UsageCostTimeseriesPoint[]
}

export async function fetchUsageCostTimeseries(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageCostTimeseries> {
  return fetchUsageAdmin<UsageCostTimeseries>(
    routerBaseURL,
    '/v1/admin/usage/cost-timeseries',
    params ?? {},
  )
}

export type UsageCostBreakdownRow = {
  group: string
  key: string
  requests: number
  input_uncached: number
  input_cached: number
  input: number
  output: number
  image_input?: number
  image_output?: number
  total: number
  share_total: number
}

export type UsageCostBreakdown = {
  range: { from: string; to: string }
  group_by: UsageGroupBy
  breakdown: UsageCostBreakdownRow[] | null
}

export async function fetchUsageCostBreakdown(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageCostBreakdown> {
  return fetchUsageAdmin<UsageCostBreakdown>(
    routerBaseURL,
    '/v1/admin/usage/cost-breakdown',
    params ?? {},
  )
}

export type VideoTaskDuration = {
  avg_ms?: number
  p50_ms?: number
  p95_ms?: number
  max_ms?: number
  n: number
}

export type VideoTaskRow = {
  id: number
  request_id?: string
  task_id: string
  provider_id: string
  provider_kind?: string
  logical_model?: string
  upstream_model?: string
  account_id?: string
  api_key_id?: number
  mode?: string
  resolution?: string
  quality?: string
  duration_s?: number
  ratio?: string
  prompt_chars?: number
  ref_image_count?: number
  ref_video_count?: number
  ref_audio_count?: number
  has_first_frame?: boolean
  has_last_frame?: boolean
  created_at: string
  create_ms?: number
  create_retries?: number
  router_queue_wait_ms?: number
  upstream_headers_ms?: number
  queue_ahead_at_submit?: number
  status: string
  upstream_enqueued_at?: string
  upstream_started_at?: string
  upstream_finished_at?: string
  observed_processing_at?: string
  observed_terminal_at?: string
  queue_wait_ms?: number
  run_ms?: number
  e2e_ms?: number
  timing_source?: string
  file_id?: string
  video_width?: number
  video_height?: number
  output_frames?: number
  output_seconds?: number
  gpu_exec_ms?: number
  prepare_ms?: number
  cold_start?: boolean
  peak_vram?: unknown
  error_message?: string
  metrics_json?: unknown
  poll_count: number
  poll_errors: number
}

export type VideoTaskPage = {
  tasks: VideoTaskRow[]
  total: number
}

export type VideoTaskSummaryGroup = {
  key: string
  counts: Record<string, number>
  queue_wait_ms: VideoTaskDuration
  run_ms: VideoTaskDuration
  e2e_ms: VideoTaskDuration
  gpu_exec_ms: VideoTaskDuration
  cold_start_rate?: number
}

export type VideoTaskSummary = {
  counts: Record<string, number>
  queue_wait_ms: VideoTaskDuration
  run_ms: VideoTaskDuration
  e2e_ms: VideoTaskDuration
  gpu_exec_ms: VideoTaskDuration
  cold_start_rate?: number
  open_count: number
  oldest_queue_wait_ms?: number
  groups?: VideoTaskSummaryGroup[]
}

export type VideoTaskQuery = Omit<UsageQueryParams, 'group_by'> & {
  status?: string
  mode?: string
  group_by?: 'model' | 'mode' | 'resolution' | 'quality'
}

function videoTaskQueryString(params: VideoTaskQuery): string {
  const { group_by: groupBy, status, mode, ...rest } = params
  const q = new URLSearchParams(usageQueryString(rest).replace(/^\?/, ''))
  if (status) q.set('status', status)
  if (mode) q.set('mode', mode)
  if (groupBy) q.set('group_by', groupBy)
  const s = q.toString()
  return s ? `?${s}` : ''
}

async function fetchVideoTaskAdmin<T>(
  routerBaseURL: string,
  path: string,
  params: VideoTaskQuery,
): Promise<T> {
  const env = resolveDashboardApiEnv(params.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, path) + videoTaskQueryString(params), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as T
}

export async function fetchVideoTasks(
  routerBaseURL: string,
  params: VideoTaskQuery,
): Promise<VideoTaskPage> {
  return fetchVideoTaskAdmin<VideoTaskPage>(routerBaseURL, '/v1/admin/usage/video-tasks', params)
}

export async function fetchVideoTaskSummary(
  routerBaseURL: string,
  params: VideoTaskQuery,
): Promise<VideoTaskSummary> {
  return fetchVideoTaskAdmin<VideoTaskSummary>(
    routerBaseURL,
    '/v1/admin/usage/video-tasks/summary',
    params,
  )
}

export async function fetchUsageRecords(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageRecordsPage> {
  return fetchUsageAdmin<UsageRecordsPage>(routerBaseURL, '/v1/admin/usage/records', params ?? {})
}

export type AdminServiceKeyRow = {
  id: number
  account_id: string
  key_prefix: string
  key_suffix?: string | null
  label?: string
  disabled: boolean
  last_used_at?: string | null
  created_at: string
  revoked_at?: string | null
}

export async function fetchAdminKeys(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ keys: AdminServiceKeyRow[] }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/keys'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { keys: AdminServiceKeyRow[] }
}

export type UsageDeleteResult = {
  deleted: number
}

export async function deleteUsageRecords(
  routerBaseURL: string,
  params?: UsageQueryParams,
): Promise<UsageDeleteResult> {
  const env = resolveDashboardApiEnv(params?.apiEnv)
  const url =
    joinRouterPath(routerBaseURL, '/v1/admin/usage/records') + usageQueryString(params ?? {})
  const res = await fetch(url, {
    method: 'DELETE',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as UsageDeleteResult
}

export async function exportUsageRecords(
  routerBaseURL: string,
  params?: UsageQueryParams,
  filename?: string,
): Promise<void> {
  const env = resolveDashboardApiEnv(params?.apiEnv)
  const url =
    joinRouterPath(routerBaseURL, '/v1/admin/usage/export') + usageQueryString(params ?? {})
  const res = await fetch(url, {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  const blob = await res.blob()
  const dispo = res.headers.get('Content-Disposition') ?? ''
  const match = /filename="([^"]+)"/.exec(dispo)
  const name = filename ?? match?.[1] ?? `usage-export-${Date.now()}.csv`
  const objectURL = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = objectURL
  a.download = name
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(objectURL)
}

// --- Debug capture (admin) ---

export type DebugMeta = {
  enabled: boolean
  row_count?: number
  retention?: string
  earliest?: string
  latest?: string
  providers?: string[]
}

export type DebugRecord = {
  id: number
  request_id: string
  created_at: string
  endpoint: string
  provider_id?: string | null
  provider_kind?: string | null
  logical_model?: string | null
  upstream_model?: string | null
  account_id?: string | null
  api_key_id?: number | null
  stream: boolean
  status_code: number
  error?: string | null
  request_body_bytes: number
  response_body_bytes: number
  request_truncated: boolean
  response_truncated: boolean
}

export type DebugRecordDetail = DebugRecord & {
  request_body?: string
  response_body?: string
}

export type DebugRecordsPage = {
  range: { from: string; to: string }
  total: number
  limit: number
  offset: number
  records: DebugRecord[]
}

export type DebugQueryParams = {
  from?: string
  to?: string
  endpoint?: string
  provider_id?: string
  logical_model?: string
  account_id?: string
  request_id?: string
  limit?: number
  offset?: number
  apiEnv?: DashboardApiEnv
}

function debugQueryString(params: DebugQueryParams): string {
  const q = new URLSearchParams()
  if (params.from) q.set('from', params.from)
  if (params.to) q.set('to', params.to)
  if (params.endpoint) q.set('endpoint', params.endpoint)
  if (params.provider_id) q.set('provider_id', params.provider_id)
  if (params.logical_model) q.set('logical_model', params.logical_model)
  if (params.account_id) q.set('account_id', params.account_id)
  if (params.request_id) q.set('request_id', params.request_id)
  if (params.limit != null) q.set('limit', String(params.limit))
  if (params.offset != null) q.set('offset', String(params.offset))
  const s = q.toString()
  return s ? `?${s}` : ''
}

export async function fetchDebugMeta(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<DebugMeta> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/debug/meta'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as DebugMeta
}

export async function fetchDebugRecords(
  routerBaseURL: string,
  params?: DebugQueryParams,
): Promise<DebugRecordsPage> {
  const env = resolveDashboardApiEnv(params?.apiEnv)
  const url =
    joinRouterPath(routerBaseURL, '/v1/admin/debug/records') + debugQueryString(params ?? {})
  const res = await fetch(url, {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as DebugRecordsPage
}

export async function fetchDebugRecordDetail(
  routerBaseURL: string,
  id: number,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<DebugRecordDetail> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, `/v1/admin/debug/records/${id}`), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as DebugRecordDetail
}

// --- Account keys (admin) ---

export type AccountRow = {
  id: string
  admin_key_prefix: string
  admin_key_suffix?: string | null
  admin_key_plaintext?: string | null
  model_allowlist?: string[] | null
  limits?: Record<string, unknown> | null
  disabled: boolean
  created_at: string
}

export async function fetchAdminAccounts(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ accounts: AccountRow[] }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/accounts'), {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { accounts: AccountRow[] }
}

export async function createAdminAccount(
  routerBaseURL: string,
  body: { id: string; model_allowlist?: string[]; secure?: boolean },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ account: AccountRow; admin_key: string }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(joinRouterPath(routerBaseURL, '/v1/admin/accounts'), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders(env) },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { account: AccountRow; admin_key: string }
}

export async function patchAdminAccount(
  routerBaseURL: string,
  id: string,
  body: { disabled?: boolean; model_allowlist?: string[] },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ account: AccountRow }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(
    joinRouterPath(routerBaseURL, `/v1/admin/accounts/${encodeURIComponent(id)}`),
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', ...authHeaders(env) },
      body: JSON.stringify(body),
    },
  )
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { account: AccountRow }
}

export async function rotateAdminAccountKey(
  routerBaseURL: string,
  id: string,
  options?: { apiEnv?: DashboardApiEnv; secure?: boolean },
): Promise<{ admin_key: string; account: AccountRow }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(
    joinRouterPath(routerBaseURL, `/v1/admin/accounts/${encodeURIComponent(id)}/rotate-admin-key`),
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...authHeaders(env) },
      body: JSON.stringify({ secure: options?.secure ?? false }),
    },
  )
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { admin_key: string; account: AccountRow }
}

export async function mintPortalBootstrap(
  routerBaseURL: string,
  id: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ token: string; expires_at: string }> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(
    joinRouterPath(routerBaseURL, `/v1/admin/accounts/${encodeURIComponent(id)}/portal-bootstrap`),
    {
      method: 'POST',
      headers: { ...authHeaders(env) },
    },
  )
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as { token: string; expires_at: string }
}

export async function deleteAdminAccount(
  routerBaseURL: string,
  id: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<void> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const res = await fetch(
    joinRouterPath(routerBaseURL, `/v1/admin/accounts/${encodeURIComponent(id)}`),
    {
      method: 'DELETE',
      headers: { ...authHeaders(env) },
    },
  )
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
}

// --- Usage pricing (admin) ---

export type PriceCollection = {
  id: string
  display_name: string
  notes?: string | null
  created_at: string
}

export type PriceRate = {
  id: number
  collection_id: string
  upstream_model: string
  input_uncached_per_mtok: number | null
  input_cached_per_mtok: number | null
  output_uncached_per_mtok: number | null
  output_cached_per_mtok: number | null
  image_input_uncached_per_mtok?: number | null
  image_input_cached_per_mtok?: number | null
  image_output_per_mtok?: number | null
  currency: string
  notes?: string | null
  effective_from: string
  effective_to?: string | null
  created_at: string
}

export type PriceBinding = {
  provider_id: string
  collection_id: string
  updated_at: string
}

export type PriceSeedResult = {
  collections_created: number
  rates_created: number
  bindings_created: number
}

export type PriceImportResult = {
  collections_upserted: number
  rates_created: number
  rates_updated: number
  rates_unchanged: number
  rates_pruned: number
  bindings_upserted: number
}

export type PriceRateInput = {
  collection_id: string
  upstream_model: string
  input_uncached_per_mtok?: number | null
  input_cached_per_mtok?: number | null
  output_uncached_per_mtok?: number | null
  output_cached_per_mtok?: number | null
  image_input_uncached_per_mtok?: number | null
  image_input_cached_per_mtok?: number | null
  image_output_per_mtok?: number | null
  currency?: string
  notes?: string | null
}

async function pricingFetch<T>(
  routerBaseURL: string,
  path: string,
  options: {
    method?: string
    body?: unknown
    query?: Record<string, string | undefined>
    apiEnv?: DashboardApiEnv
  } = {},
): Promise<T> {
  const env = resolveDashboardApiEnv(options.apiEnv)
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(options.query ?? {})) {
    if (v != null && v !== '') q.set(k, v)
  }
  const qs = q.toString()
  const url = joinRouterPath(routerBaseURL, path) + (qs ? `?${qs}` : '')
  const headers: Record<string, string> = { ...authHeaders(env) }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(url, {
    method: options.method ?? 'GET',
    headers,
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  return (await res.json()) as T
}

export async function fetchPriceCollections(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceCollection[]> {
  const data = await pricingFetch<{ collections: PriceCollection[] }>(
    routerBaseURL,
    '/v1/admin/usage/pricing/collections',
    { apiEnv: options?.apiEnv },
  )
  return data.collections ?? []
}

export async function upsertPriceCollection(
  routerBaseURL: string,
  body: { id: string; display_name: string; notes?: string | null },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceCollection> {
  return pricingFetch<PriceCollection>(routerBaseURL, '/v1/admin/usage/pricing/collections', {
    method: 'PUT',
    body,
    apiEnv: options?.apiEnv,
  })
}

export async function deletePriceCollection(
  routerBaseURL: string,
  collectionId: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ ok: boolean; rates_deleted: number; bindings_deleted: number }> {
  return pricingFetch(routerBaseURL, '/v1/admin/usage/pricing/collections', {
    method: 'DELETE',
    query: { id: collectionId },
    apiEnv: options?.apiEnv,
  })
}

export async function fetchLatestPriceRates(
  routerBaseURL: string,
  options?: { collectionId?: string; apiEnv?: DashboardApiEnv },
): Promise<PriceRate[]> {
  const data = await pricingFetch<{ rates: PriceRate[] }>(
    routerBaseURL,
    '/v1/admin/usage/pricing/rates',
    {
      query: { collection_id: options?.collectionId },
      apiEnv: options?.apiEnv,
    },
  )
  return data.rates ?? []
}

export async function fetchPriceRateHistory(
  routerBaseURL: string,
  collectionId: string,
  upstreamModel: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceRate[]> {
  const data = await pricingFetch<{ rates: PriceRate[] }>(
    routerBaseURL,
    '/v1/admin/usage/pricing/rates',
    {
      query: { history: '1', collection_id: collectionId, upstream_model: upstreamModel },
      apiEnv: options?.apiEnv,
    },
  )
  return data.rates ?? []
}

export async function fetchOverlappingPriceRates(
  routerBaseURL: string,
  from: string,
  to: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceRate[]> {
  const data = await pricingFetch<{ rates: PriceRate[] }>(
    routerBaseURL,
    '/v1/admin/usage/pricing/rates',
    {
      query: { from, to },
      apiEnv: options?.apiEnv,
    },
  )
  return data.rates ?? []
}

export async function upsertLatestPriceRate(
  routerBaseURL: string,
  body: PriceRateInput,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceRate> {
  return pricingFetch<PriceRate>(routerBaseURL, '/v1/admin/usage/pricing/rates', {
    method: 'PUT',
    body,
    apiEnv: options?.apiEnv,
  })
}

export async function updatePriceRate(
  routerBaseURL: string,
  body: {
    id: number
    effective_from: string
    input_uncached_per_mtok?: number | null
    input_cached_per_mtok?: number | null
    output_uncached_per_mtok?: number | null
    output_cached_per_mtok?: number | null
    image_input_uncached_per_mtok?: number | null
    image_input_cached_per_mtok?: number | null
    image_output_per_mtok?: number | null
    currency?: string
    notes?: string | null
  },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceRate> {
  return pricingFetch<PriceRate>(routerBaseURL, '/v1/admin/usage/pricing/rates', {
    method: 'PATCH',
    body,
    apiEnv: options?.apiEnv,
  })
}

export async function deletePriceRateSeries(
  routerBaseURL: string,
  collectionId: string,
  upstreamModel: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<{ ok: boolean; rates_deleted: number }> {
  return pricingFetch(routerBaseURL, '/v1/admin/usage/pricing/rates', {
    method: 'DELETE',
    query: { collection_id: collectionId, upstream_model: upstreamModel },
    apiEnv: options?.apiEnv,
  })
}

export async function downloadPriceConfig(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv; filename?: string },
): Promise<void> {
  const env = resolveDashboardApiEnv(options?.apiEnv)
  const url = joinRouterPath(routerBaseURL, '/v1/admin/usage/pricing/export')
  const res = await fetch(url, {
    method: 'GET',
    headers: { ...authHeaders(env) },
  })
  if (!res.ok) {
    const t = await res.text()
    throw new Error(`HTTP ${res.status}: ${t.slice(0, 200)}`)
  }
  const blob = await res.blob()
  const dispo = res.headers.get('Content-Disposition') ?? ''
  const match = /filename="([^"]+)"/.exec(dispo)
  const name = options?.filename ?? match?.[1] ?? `llm-router-pricing-${Date.now()}.json`
  const objectURL = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = objectURL
  a.download = name
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(objectURL)
}

export async function importPriceConfig(
  routerBaseURL: string,
  body: unknown,
  options?: { apiEnv?: DashboardApiEnv; pruneMissingRates?: boolean },
): Promise<PriceImportResult> {
  return pricingFetch<PriceImportResult>(routerBaseURL, '/v1/admin/usage/pricing/import', {
    method: 'POST',
    body,
    query: options?.pruneMissingRates ? { prune_missing_rates: '1' } : undefined,
    apiEnv: options?.apiEnv,
  })
}

export async function fetchPriceBindings(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceBinding[]> {
  const data = await pricingFetch<{ bindings: PriceBinding[] }>(
    routerBaseURL,
    '/v1/admin/usage/pricing/bindings',
    { apiEnv: options?.apiEnv },
  )
  return data.bindings ?? []
}

export async function upsertPriceBinding(
  routerBaseURL: string,
  body: { provider_id: string; collection_id: string },
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceBinding> {
  return pricingFetch<PriceBinding>(routerBaseURL, '/v1/admin/usage/pricing/bindings', {
    method: 'PUT',
    body,
    apiEnv: options?.apiEnv,
  })
}

export async function deletePriceBinding(
  routerBaseURL: string,
  providerId: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<void> {
  await pricingFetch<{ ok: boolean }>(routerBaseURL, '/v1/admin/usage/pricing/bindings', {
    method: 'DELETE',
    query: { provider_id: providerId },
    apiEnv: options?.apiEnv,
  })
}

export async function seedPriceDefaults(
  routerBaseURL: string,
  options?: { apiEnv?: DashboardApiEnv },
): Promise<PriceSeedResult> {
  return pricingFetch<PriceSeedResult>(routerBaseURL, '/v1/admin/usage/pricing/seed', {
    method: 'POST',
    apiEnv: options?.apiEnv,
  })
}
