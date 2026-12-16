// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider, createRouter } from '@tanstack/react-router'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { AuthProvider, useAuth } from '@/lib/auth'
import { loadConfig, type AppConfig } from '@/lib/config'
import { APIError } from '@/lib/api'
import type { RouterContext } from './routes/__root'
import { routeTree } from './routeTree.gen'
import './index.css'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      retry: (count, err) => !(err instanceof APIError && err.status < 500) && count < 2,
    },
  },
})

const router = createRouter({
  routeTree,
  // auth and config are provided by <App> through RouterProvider.
  context: { queryClient } as RouterContext,
  defaultPreload: 'intent',
  scrollRestoration: true,
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

function App({ config }: { config: AppConfig }) {
  const auth = useAuth()
  return <RouterProvider router={router} context={{ queryClient, auth, config }} />
}

const el = document.getElementById('root')
if (!el) throw new Error('missing #root')
const root = createRoot(el)
loadConfig()
  .then((config) =>
    root.render(
      <StrictMode>
        <QueryClientProvider client={queryClient}>
          <AuthProvider config={config}>
            <App config={config} />
          </AuthProvider>
        </QueryClientProvider>
      </StrictMode>,
    ),
  )
  .catch((err: unknown) => {
    root.render(<p style={{ padding: 24, fontFamily: 'sans-serif' }}>liftoss could not start: {String(err)}</p>)
  })
