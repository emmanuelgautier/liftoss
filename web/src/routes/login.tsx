// SPDX-License-Identifier: AGPL-3.0-only
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { KeyRound, LogIn } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { useAuth } from '@/lib/auth'

interface LoginSearch {
  returnTo?: string
  auto?: boolean
}

export const Route = createFileRoute('/login')({
  validateSearch: (s: Record<string, unknown>): LoginSearch => ({
    returnTo: typeof s.returnTo === 'string' ? s.returnTo : undefined,
    auto: s.auto === true || s.auto === 'true',
  }),
  component: Login,
})

function Login() {
  const { returnTo, auto } = Route.useSearch()
  const auth = useAuth()
  const navigate = useNavigate()
  const [key, setKey] = useState('')
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (auth.session) void navigate({ to: safeReturn(returnTo), replace: true })
  }, [auth.session, navigate, returnTo])

  useEffect(() => {
    // Coming from a protected page (e.g. after a reload): go straight to
    // the identity provider, whose session usually makes this invisible.
    if (auto && auth.oidcEnabled && !auth.session) {
      auth.login(returnTo).catch((e: unknown) => setError(String(e)))
    }
  }, [auto, auth, returnTo])

  return (
    <div className="flex min-h-screen items-center justify-center bg-muted/40 p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle className="text-xl">liftoss</CardTitle>
          <CardDescription>Adoption tracking for open-source maintainers</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {auth.oidcEnabled && (
            <Button className="w-full" onClick={() => auth.login(returnTo).catch((e: unknown) => setError(String(e)))}>
              <LogIn /> Sign in
            </Button>
          )}
          {auth.oidcEnabled && <Separator />}
          <form
            className="space-y-2"
            onSubmit={(e) => {
              e.preventDefault()
              if (!key.startsWith('lft_')) {
                setError('API keys start with lft_')
                return
              }
              auth.loginWithAPIKey(key)
              void navigate({ to: safeReturn(returnTo) })
            }}
          >
            <Label htmlFor="apikey">Or use an API key</Label>
            <Input id="apikey" type="password" autoComplete="off" placeholder="lft_…" value={key} onChange={(e) => setKey(e.target.value)} />
            <Button type="submit" variant="outline" className="w-full">
              <KeyRound /> Continue with API key
            </Button>
          </form>
          {error && <p className="text-sm text-destructive">{error}</p>}
        </CardContent>
      </Card>
    </div>
  )
}

function safeReturn(to: string | undefined): string {
  return to?.startsWith('/') && !to.startsWith('//') ? to : '/'
}
