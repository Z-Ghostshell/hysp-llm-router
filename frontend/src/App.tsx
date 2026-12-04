import { Loader2 } from 'lucide-react'
import { lazy, Suspense } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { RouterApiEnvProvider } from './api/RouterApiEnvContext'
import AppShell from './layout/AppShell'
import AccountsPage from './pages/AccountsPage'
import AlertsPage from './pages/AlertsPage'
import AudioPage from './pages/AudioPage'
import ChatPage from './pages/ChatPage'
import ImagePage from './pages/ImagePage'
import ModelsPage from './pages/ModelsPage'
import OcrPage from './pages/OcrPage'
import OverviewPage from './pages/OverviewPage'
import QuotasPage from './pages/QuotasPage'
import RoutingPage from './pages/RoutingPage'
import UsagePage from './pages/UsagePage'
import RealtimePage from './pages/RealtimePage'
import SettingsPage from './pages/SettingsPage'
import VideoPage from './pages/VideoPage'
import DebugPage from './pages/DebugPage'

const DocsPage = lazy(() => import('./pages/DocsPage'))

const rawBase = import.meta.env.BASE_URL ?? '/'
const routerBasename =
  rawBase === '/' || rawBase === '' ? undefined : rawBase.replace(/\/$/, '') || undefined

export default function App() {
  return (
    <RouterApiEnvProvider>
      <BrowserRouter basename={routerBasename}>
        <Routes>
          <Route path="/" element={<AppShell />}>
            <Route index element={<OverviewPage />} />
            <Route path="usage" element={<UsagePage />} />
            <Route path="quotas" element={<QuotasPage />} />
            <Route path="routing" element={<RoutingPage />} />
            <Route path="alerts" element={<AlertsPage />} />
            <Route path="accounts" element={<AccountsPage />} />
            <Route path="chat" element={<ChatPage />} />
            <Route path="endpoint" element={<Navigate to="../chat" replace />} />
            <Route path="realtime" element={<RealtimePage />} />
            <Route path="audio" element={<AudioPage />} />
            <Route path="image" element={<ImagePage />} />
            <Route path="ocr" element={<OcrPage />} />
            <Route path="video" element={<VideoPage />} />
            <Route path="models" element={<ModelsPage />} />
            <Route path="settings" element={<SettingsPage />} />
            <Route
              path="docs"
              element={
                <Suspense
                  fallback={
                    <div className="flex items-center gap-2 py-12 font-mono text-sm text-slate-400">
                      <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
                      Loading API docs…
                    </div>
                  }
                >
                  <DocsPage />
                </Suspense>
              }
            />
            <Route path="debug" element={<DebugPage />} />
            <Route path="*" element={<Navigate to="." replace />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </RouterApiEnvProvider>
  )
}
