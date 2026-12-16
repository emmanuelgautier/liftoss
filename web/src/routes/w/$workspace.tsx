// SPDX-License-Identifier: AGPL-3.0-only
import { isSignedIn } from '@/lib/auth'
import { Outlet, createFileRoute, redirect } from '@tanstack/react-router'
import { AppShell } from '@/components/app-shell'
import { setCurrentWorkspace } from '@/lib/api'

export const Route = createFileRoute('/w/$workspace')({
  beforeLoad: ({ params, location }) => {
    if (!isSignedIn()) {
      throw redirect({ to: '/login', search: { returnTo: location.href, auto: true } })
    }
    setCurrentWorkspace(params.workspace)
  },
  component: () => (
    <AppShell>
      <Outlet />
    </AppShell>
  ),
})
