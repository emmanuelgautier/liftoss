// SPDX-License-Identifier: AGPL-3.0-only
import type { QueryClient } from '@tanstack/react-query'
import { Outlet, createRootRouteWithContext } from '@tanstack/react-router'
import type { useAuth } from '@/lib/auth'
import type { AppConfig } from '@/lib/config'

export interface RouterContext {
  queryClient: QueryClient
  auth: ReturnType<typeof useAuth>
  config: AppConfig
}

export const Route = createRootRouteWithContext<RouterContext>()({
  component: () => <Outlet />,
  notFoundComponent: () => (
    <div className="p-10 text-center text-muted-foreground">Page not found.</div>
  ),
})
