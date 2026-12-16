// SPDX-License-Identifier: AGPL-3.0-only
import { useInfiniteQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ScrollText } from 'lucide-react'
import { useState } from 'react'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative } from '@/lib/format'
import { useRole } from '@/lib/hooks'

type AuditPage = { items: Schemas['AuditEntry'][]; next_cursor: string | null }

export const Route = createFileRoute('/w/$workspace/audit')({ component: Audit })

function Audit() {
  const { workspace } = Route.useParams()
  const { can } = useRole(workspace)
  const [actor, setActor] = useState('')
  const [action, setAction] = useState('')
  const q = useInfiniteQuery<AuditPage>({
    queryKey: ['audit', workspace, actor, action],
    enabled: can('owner'),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: AuditPage) => last.next_cursor ?? undefined,
    queryFn: async ({ pageParam }): Promise<AuditPage> =>
      unwrap(
        await api.GET('/api/v1/audit-log', {
          params: { query: { actor: actor || undefined, action: action || undefined, cursor: pageParam as string | undefined, limit: 50 } },
        }),
      ),
  })
  if (!can('owner')) return <Alert>Only workspace owners read the audit log.</Alert>
  const entries = q.data?.pages.flatMap((p: AuditPage) => p.items) ?? []
  return (
    <div className="grid gap-6">
      <div>
        <h1 className="flex items-center gap-2 text-2xl font-semibold">
          <ScrollText className="size-5" /> Audit log
        </h1>
        <p className="text-sm text-muted-foreground">Every change to the workspace, newest first. Secrets are never recorded.</p>
      </div>
      <Card>
        <CardHeader>
          <CardTitle>Activity</CardTitle>
          <CardDescription>
            Filter by actor (<code>oidc:issuer|subject</code>, <code>apikey:id</code>) or by action; end an action with a dot to match a family, like{' '}
            <code>project.</code>.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1.5">
              <Label htmlFor="audit-actor">Actor</Label>
              <Input id="audit-actor" value={actor} onChange={(e) => setActor(e.target.value.trim())} />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="audit-action">Action</Label>
              <Input id="audit-action" value={action} onChange={(e) => setAction(e.target.value.trim())} placeholder="member." />
            </div>
          </div>
          {q.isError && <Alert variant="destructive">{q.error.message}</Alert>}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>When</TableHead>
                <TableHead>Actor</TableHead>
                <TableHead>Action</TableHead>
                <TableHead>Target</TableHead>
                <TableHead>Details</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e) => (
                <TableRow key={e.id}>
                  <TableCell className="whitespace-nowrap text-muted-foreground" title={e.created_at}>
                    {formatRelative(e.created_at)}
                  </TableCell>
                  <TableCell>
                    <code className="text-xs break-all">{e.actor}</code>
                  </TableCell>
                  <TableCell className="font-medium">{e.action}</TableCell>
                  <TableCell>
                    <span className="text-muted-foreground">{e.target_type}</span> <code className="text-xs break-all">{e.target_id}</code>
                  </TableCell>
                  <TableCell>
                    <code className="text-xs break-all text-muted-foreground">
                      {Object.keys(e.metadata).length > 0 ? JSON.stringify(e.metadata) : ''}
                    </code>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {q.isSuccess && entries.length === 0 && <p className="text-sm text-muted-foreground">Nothing recorded yet.</p>}
          {q.hasNextPage && (
            <Button variant="outline" className="justify-self-start" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
              Older entries
            </Button>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
