// SPDX-License-Identifier: AGPL-3.0-only
import { Link } from '@tanstack/react-router'
import { LogOut } from 'lucide-react'
import type { ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/lib/auth'
import { Attribution } from './attribution'
import { WorkspaceSwitcher } from './workspace-switcher'

export function AppShell({ children }: { children: ReactNode }) {
  const auth = useAuth()
  return (
    <div className="flex min-h-screen flex-col">
      <header className="border-b bg-background">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-4 px-4">
          <Link to="/" className="flex items-center gap-2 font-semibold">
            <img src="/favicon.svg" alt="" className="size-6" />
            liftoss
          </Link>
          <WorkspaceSwitcher />
          <nav className="flex items-center gap-1 text-sm" aria-label="Main">
            <NavLink to="/w/$workspace/projects">Projects</NavLink>
            <NavLink to="/w/$workspace/notifications">Notifications</NavLink>
            <NavLink to="/w/$workspace/team">Team</NavLink>
            <NavLink to="/w/$workspace/audit">Audit log</NavLink>
          </nav>
          <div className="ml-auto flex items-center gap-2 text-sm text-muted-foreground">
            <span className="hidden sm:inline">{auth.session?.name}</span>
            <Button variant="ghost" size="icon" onClick={() => void auth.logout()} aria-label="Sign out">
              <LogOut />
            </Button>
          </div>
        </div>
      </header>
      <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-8">{children}</main>
      <footer className="border-t py-4">
        <div className="mx-auto max-w-6xl px-4">
          <Attribution />
        </div>
      </footer>
    </div>
  )
}

function NavLink({ to, children }: { to: '/w/$workspace/projects' | '/w/$workspace/notifications' | '/w/$workspace/team' | '/w/$workspace/audit'; children: ReactNode }) {
  return (
    <Link
      to={to}
      from="/w/$workspace"
      className="rounded-md px-3 py-1.5 text-muted-foreground hover:bg-accent hover:text-foreground"
      activeProps={{ className: 'text-foreground font-medium' }}
    >
      {children}
    </Link>
  )
}
