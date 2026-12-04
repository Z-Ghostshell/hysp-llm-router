import path from 'node:path'
import { fileURLToPath } from 'node:url'

import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, loadEnv } from 'vite'

const __dirname = path.dirname(fileURLToPath(import.meta.url))

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, __dirname, ['VITE_'])
  const v = (key: 'VITE_DEV_PORT' | 'VITE_DASHBOARD_BASE' | 'VITE_DEV_PROXY_API') =>
    process.env[key] ?? env[key]
  const port =
    Number.parseInt(process.env.FE_DEV_PORT || process.env.VITE_DEV_PORT || '18473', 10) || 18473
  // Subpath under gateway nginx (e.g. /dashboard/) in Docker; default / for local `make frontend-dev PRJ=llm-router-gw`
  const rawBase = (v('VITE_DASHBOARD_BASE') || '/').trim()
  const base = rawBase === '/' ? '/' : rawBase.endsWith('/') ? rawBase : `${rawBase}/`
  const apiTarget =
    v('VITE_DEV_PROXY_API') ??
    // Matches docker-compose HYSP_LLM_ROUTER_PORT default + configs/dashboard/servers.yaml local.api_port
    'http://127.0.0.1:28473'
  return {
    base,
    plugins: [react(), tailwindcss()],
    envPrefix: 'VITE_',
    server: {
      host: true,
      port,
      proxy: {
        // rewriteWsOrigin: WebSocket Upgrade from the dev server keeps Origin: http://localhost:PORT;
        // some stacks reject when Host/Origin do not match the proxy target (see vitejs/vite#16557).
        '/v1': { target: apiTarget, changeOrigin: true, ws: true, rewriteWsOrigin: true },
        '/v1beta': { target: apiTarget, changeOrigin: true },
        '/images': { target: apiTarget, changeOrigin: true },
        '/health': { target: apiTarget, changeOrigin: true },
        '/metrics': { target: apiTarget, changeOrigin: true },
        '/openapi.json': { target: apiTarget, changeOrigin: true },
      },
    },
    build: {
      outDir: 'dist',
    },
  }
})
