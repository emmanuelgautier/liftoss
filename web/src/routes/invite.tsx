// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createFileRoute, redirect, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef } from 'react'
import { Alert } from '@/components/ui/alert'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { api, unwrap } from '@/lib/api'
import { isSignedIn } from '@/lib/auth'

// The token travels in the URL fragment (/invite#lfi_…), so it never reaches
// a server log, a proxy or a Referer header.
export const Route = createFileRoute('/invite')({
  beforeLoad: ({ location }) => {
    if (!isSignedIn()) throw redirect({ to: '/login', search: { returnTo: location.href, auto: true } })
  },
  component: Invite,
})

function Invite() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const token = window.location.hash.replace(/^#/, '')
  const started = useRef(false)
  const accept = useMutation({
    mutationFn: async () => unwrap(await api.POST('/api/v1/invitations/accept', { body: { token } })),
    onSuccess: async (out) => {
      // Drop the token from the address bar and the history entry.
      window.history.replaceState(null, '', '/invite')
      await qc.invalidateQueries({ queryKey: ['me'] })
      void navigate({ to: '/w/$workspace/projects', params: { workspace: out.workspace.slug }, replace: true })
    },
  })
  useEffect(() => {
    // Accepting uses up the invitation: do it once, even under StrictMode.
    if (token && !started.current) {
      started.current = true
      accept.mutate()
    }
  }, [token, accept])

  return (
    <div className="mx-auto mt-24 max-w-lg">
      <Card>
        <CardHeader>
          <CardTitle>Joining a workspace</CardTitle>
          <CardDescription>Accepting your invitation…</CardDescription>
        </CardHeader>
        <CardContent>
          {!token && <Alert variant="destructive">This link has no invitation token. Ask the owner to send it again.</Alert>}
          {accept.isError && (
            <Alert variant="destructive">
              {accept.error.message}. Ask a workspace owner for a new invitation.
            </Alert>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
