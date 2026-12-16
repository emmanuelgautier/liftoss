// SPDX-License-Identifier: AGPL-3.0-only
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { useAuth } from '@/lib/auth'

export const Route = createFileRoute('/auth/callback')({ component: Callback })

function Callback() {
  const auth = useAuth()
  const navigate = useNavigate()
  const [error, setError] = useState<string | null>(null)
  const done = useRef(false)

  useEffect(() => {
    if (done.current) return
    done.current = true
    auth
      .completeLogin()
      .then((to) => navigate({ to, replace: true }))
      .catch((e: unknown) => setError(String(e)))
  }, [auth, navigate])

  return (
    <div className="p-10 text-center text-sm text-muted-foreground">
      {error ? (
        <span className="text-destructive">
          Login failed: {error}. <a className="underline" href="/login">Try again</a>
        </span>
      ) : (
        'Signing in…'
      )}
    </div>
  )
}
