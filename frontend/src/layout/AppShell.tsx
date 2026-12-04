import { useState } from 'react'
import {
  Activity,
  BarChart3,
  BellRing,
  BookOpen,
  Bug,
  ChevronDown,
  Film,
  Gauge,
  GitBranch,
  Image as ImageIcon,
  LayoutList,
  MessageSquareText,
  Radio,
  ScanText,
  Settings,
  Sparkles,
  Users,
  Volume2,
} from 'lucide-react'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import {
  isDashboardBcProdConfigured,
  isDashboardLocalConfigured,
  type DashboardApiEnv,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import AlertBanner from '../components/alerts/AlertBanner'
import DashboardSelect from '../components/DashboardSelect'
import { useHasStoredAdminKey } from '../hooks/useHasStoredAdminKey'

// `endpoint` is the pre-rename Chat path; keep it so /endpoint → /chat opens this group.
const PLAYGROUND_SEGMENTS = [
  'chat',
  'audio',
  'image',
  'video',
  'ocr',
  'realtime',
  'endpoint',
] as const

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-all ${
    isActive
      ? 'border border-cyan-400/35 bg-cyan-950/50 text-cyan-200 shadow-[0_0_20px_-6px_rgba(34,211,238,0.45)]'
      : 'border border-transparent text-slate-400 hover:border-slate-600 hover:bg-slate-900/60 hover:text-slate-200'
  }`

const childNavLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-2 rounded-lg px-3 py-1.5 text-sm font-medium transition-all ${
    isActive
      ? 'border border-cyan-400/35 bg-cyan-950/50 text-cyan-200 shadow-[0_0_20px_-6px_rgba(34,211,238,0.45)]'
      : 'border border-transparent text-slate-400 hover:border-slate-600 hover:bg-slate-900/60 hover:text-slate-200'
  }`

function pathHasSegment(pathname: string, segment: string): boolean {
  const normalized = pathname.replace(/\/+$/, '') || '/'
  return normalized === `/${segment}` || normalized.endsWith(`/${segment}`)
}

export default function AppShell() {
  const { envPickerEnabled, apiEnv, setApiEnv } = useRouterApiEnv()
  const hasAdminKey = useHasStoredAdminKey(apiEnv)
  const location = useLocation()
  const playgroundActive = PLAYGROUND_SEGMENTS.some((s) => pathHasSegment(location.pathname, s))
  const [playgroundOpen, setPlaygroundOpen] = useState(playgroundActive)
  const envPickerOptions: { value: DashboardApiEnv; label: string }[] = [
    ...(isDashboardLocalConfigured() ? [{ value: 'local' as const, label: 'local' }] : []),
    { value: 'dev', label: 'dev' },
    ...(isDashboardBcProdConfigured() ? [{ value: 'bc-prod' as const, label: 'bc-prod' }] : []),
  ]

  return (
    <div className="hysp-app-bg flex h-screen min-h-0 w-full overflow-hidden">
      <aside className="hidden h-full min-h-0 w-64 shrink-0 flex-col overflow-y-auto overflow-x-hidden border-r border-cyan-500/15 bg-slate-950/70 backdrop-blur-sm md:flex">
        <div className="border-b border-cyan-500/10 p-4">
          <div className="font-mono text-[10px] font-semibold uppercase tracking-[0.35em] text-cyan-500/90">
            Ghost Dash
          </div>
          <div className="mt-1 text-lg font-semibold tracking-wide text-slate-100">
            hysp-llm-router
          </div>
          <div className="mt-2 font-mono text-[10px] uppercase tracking-widest text-fuchsia-400/70">
            Admin
          </div>
        </div>
        {envPickerEnabled ? (
          <div className="border-b border-cyan-500/10 px-3 py-3">
            <label
              className="font-mono text-[10px] font-medium uppercase tracking-wider text-slate-500"
              htmlFor="dash-api-env"
            >
              API environment
            </label>
            <div className="mt-1.5">
              <DashboardSelect
                id="dash-api-env"
                value={apiEnv}
                onChange={(v) => setApiEnv(v as DashboardApiEnv)}
                options={envPickerOptions}
                className="border-cyan-500/25 focus:border-cyan-500/45"
              />
            </div>
          </div>
        ) : null}
        <nav className="flex flex-col gap-0.5 p-3">
          <NavLink to="." className={navLinkClass} end>
            <Activity className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Overview
          </NavLink>
          <NavLink to="accounts" className={navLinkClass}>
            <Users className="h-4 w-4 shrink-0 text-fuchsia-400/90" />
            Accounts
          </NavLink>
          <NavLink to="usage" className={navLinkClass}>
            <BarChart3 className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Usage
          </NavLink>
          <NavLink to="quotas" className={navLinkClass}>
            <Gauge className="h-4 w-4 shrink-0 text-amber-400/90" />
            Quotas
          </NavLink>
          {hasAdminKey ? (
            <>
              <NavLink to="routing" className={navLinkClass}>
                <GitBranch className="h-4 w-4 shrink-0 text-amber-400/90" />
                Routing
              </NavLink>
              <NavLink to="alerts" className={navLinkClass}>
                <BellRing className="h-4 w-4 shrink-0 text-rose-400/90" />
                Alerts
              </NavLink>
            </>
          ) : null}
          <div>
            <button
              type="button"
              aria-expanded={playgroundOpen}
              aria-controls="playground-nav"
              onClick={() => setPlaygroundOpen((open) => !open)}
              className={
                'flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-all ' +
                (playgroundActive
                  ? 'border border-cyan-400/25 bg-cyan-950/30 text-cyan-100'
                  : 'border border-transparent text-slate-400 hover:border-slate-600 hover:bg-slate-900/60 hover:text-slate-200')
              }
            >
              <Sparkles className="h-4 w-4 shrink-0 text-cyan-400/90" />
              <span className="flex-1 text-left">Playground</span>
              <ChevronDown
                className={
                  'h-4 w-4 shrink-0 text-slate-500 transition-transform ' +
                  (playgroundOpen ? 'rotate-0' : '-rotate-90')
                }
              />
            </button>
            {playgroundOpen ? (
              <div
                id="playground-nav"
                className="mt-0.5 ml-3 flex flex-col gap-0.5 border-l border-cyan-500/15 pl-2"
              >
                <NavLink to="chat" className={childNavLinkClass}>
                  <MessageSquareText className="h-4 w-4 shrink-0 text-cyan-400/90" />
                  Chat
                </NavLink>
                <NavLink to="audio" className={childNavLinkClass}>
                  <Volume2 className="h-4 w-4 shrink-0 text-emerald-400/90" />
                  Audio
                </NavLink>
                <NavLink to="image" className={childNavLinkClass}>
                  <ImageIcon className="h-4 w-4 shrink-0 text-amber-400/90" />
                  Image
                </NavLink>
                <NavLink to="video" className={childNavLinkClass}>
                  <Film className="h-4 w-4 shrink-0 text-rose-400/90" />
                  Video
                </NavLink>
                <NavLink to="ocr" className={childNavLinkClass}>
                  <ScanText className="h-4 w-4 shrink-0 text-lime-400/90" />
                  OCR
                </NavLink>
                <NavLink to="realtime" className={childNavLinkClass}>
                  <Radio className="h-4 w-4 shrink-0 text-violet-400/90" />
                  Realtime
                </NavLink>
              </div>
            ) : null}
          </div>
          <NavLink to="models" className={navLinkClass}>
            <LayoutList className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Models
          </NavLink>
          <NavLink to="settings" className={navLinkClass}>
            <Settings className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Settings
          </NavLink>
          <NavLink to="docs" className={navLinkClass}>
            <BookOpen className="h-4 w-4 shrink-0 text-emerald-400/90" />
            API docs
          </NavLink>
          {hasAdminKey ? (
            <NavLink to="debug" className={navLinkClass}>
              <Bug className="h-4 w-4 shrink-0 text-amber-400/90" />
              Debug
            </NavLink>
          ) : null}
        </nav>
      </aside>
      <main className="min-h-0 min-w-0 flex-1 overflow-auto p-4 md:p-6">
        <AlertBanner />
        <Outlet />
      </main>
    </div>
  )
}
