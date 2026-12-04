import { useMemo } from 'react'
import SwaggerUI from 'swagger-ui-react'
import 'swagger-ui-react/swagger-ui.css'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'

function openAPISpecUrl(routerBase: string): string {
  if (routerBase !== '') {
    return `${routerBase}/openapi.json`
  }
  if (typeof window !== 'undefined') {
    return `${window.location.origin}/openapi.json`
  }
  return '/openapi.json'
}

export default function DocsPage() {
  const { routerBaseURL } = useRouterApiEnv()
  const url = useMemo(() => openAPISpecUrl(routerBaseURL), [routerBaseURL])

  return (
    <div className="hysp-openapi-docs min-h-[70vh] rounded-xl border border-cyan-500/20 bg-slate-950/80 p-2 shadow-[0_0_24px_-8px_rgba(34,211,238,0.25)] md:p-4">
      <p className="mb-4 px-1 font-mono text-[11px] text-slate-500">
        Spec:{' '}
        <span className="break-all text-cyan-500/90" title={url}>
          {url}
        </span>
      </p>
      <div className="swagger-ui-wrap rounded-lg border border-slate-700/50 bg-white text-slate-900">
        <SwaggerUI url={url} deepLinking persistAuthorization />
      </div>
    </div>
  )
}
