// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { isSignedIn } from '@/lib/auth'
import { Navigate, createFileRoute, redirect } from '@tanstack/react-router'
import { api, unwrap } from '@/lib/api'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'

export const Route = createFileRoute('/')({
  beforeLoad: () => {
    if (!isSignedIn()) throw redirect({ to: '/login', search: { returnTo: '/', auto: true } })
  },
  component: Home,
})

function Home() {
  const me = useQuery({ queryKey: ['me'], queryFn: async () => unwrap(await api.GET('/api/v1/me')) })
  if (me.isPending) return <Skeleton className="m-10 h-24" />
  const first = me.data?.memberships[0]
  if (first) return <Navigate to="/w/$workspace/projects" params={{ workspace: first.workspace.slug }} />
  return (
    <div className="mx-auto mt-24 max-w-lg">
      <Card>
        <CardHeader>
          <CardTitle>No workspace yet</CardTitle>
          <CardDescription>You are signed in, but not a member of any workspace.</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3 text-sm">
          <p>Ask an operator to add you, giving them your subject:</p>
          <code className="block rounded bg-muted p-2 break-all">{me.data?.subject}</code>
          <pre className="rounded bg-muted p-2 text-xs whitespace-pre-wrap">
            liftoss workspace create my-team --owner {me.data?.subject}
          </pre>
        </CardContent>
      </Card>
    </div>
  )
}
