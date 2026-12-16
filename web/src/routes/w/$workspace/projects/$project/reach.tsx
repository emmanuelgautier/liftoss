// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute, Link } from '@tanstack/react-router'
import { useState } from 'react'
import { CircleCheck, CircleDashed, CircleMinus, ExternalLink } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { api, unwrap } from '@/lib/api'
import { registryLabel } from '@/lib/format'
import { useRole } from '@/lib/hooks'
import { canDismiss, canRestore, canTick, fixTab, groupLabel, groupReach, progress, type ReachItem } from '@/lib/reach'

export const Route = createFileRoute('/w/$workspace/projects/$project/reach')({ component: Reach })

const impactVariant = { high: 'warning', medium: 'secondary', low: 'outline' } as const
const effortLabel: Record<string, string> = { minutes: 'minutes', hour: 'about an hour', day: 'a day' }

function Reach() {
  const { workspace, project } = Route.useParams()
  const reach = useQuery({
    queryKey: ['reach', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/reach', { params: { path: { project } } })),
  })
  if (reach.isPending) return <Skeleton className="h-64" />
  if (reach.isError) return <p className="text-sm text-destructive">{reach.error.message}</p>

  const { items, note, types } = reach.data
  const { done, total } = progress(items)
  const groups = groupReach(items)

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Reach</CardTitle>
          <CardDescription>
            What to do next to make the project easier to find and adopt. Impact and effort are our judgement, not a measurement.
            {types.length > 0 && <> Project type: {types.join(', ')}.</>}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {total > 0 ? (
            <p className="text-sm">
              <span className="font-medium">{done}</span> of <span className="font-medium">{total}</span> done
              {note && <span className="text-muted-foreground"> — {note}</span>}
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">{note || 'Nothing to suggest yet.'}</p>
          )}
        </CardContent>
      </Card>
      {groups.map((g) => (
        <section key={g.group} className="space-y-2">
          <h2 className="text-sm font-medium text-muted-foreground">{groupLabel[g.group] ?? g.group}</h2>
          <ul className="divide-y rounded-md border">
            {g.items.map((it) => (
              <ReachRow key={it.key} item={it} workspace={workspace} project={project} />
            ))}
          </ul>
        </section>
      ))}
    </div>
  )
}

function StatusIcon({ status }: { status: ReachItem['status'] }) {
  if (status === 'done') return <CircleCheck className="size-4 text-emerald-600" aria-label="Done" />
  if (status === 'dismissed') return <CircleMinus className="size-4 text-muted-foreground" aria-label="Not applicable" />
  return <CircleDashed className="size-4 text-muted-foreground" aria-label="To do" />
}

// useReachChange ticks, dismisses or reopens an item and refreshes the list.
function useReachChange(workspace: string, project: string) {
  const qc = useQueryClient()
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['reach', workspace, project] })
    void qc.invalidateQueries({ queryKey: ['findings', workspace, project] })
  }
  const set = useMutation({
    mutationFn: async (b: { key: string; status: 'done' | 'dismissed'; note?: string }) =>
      unwrap(await api.PUT('/api/v1/projects/{project}/reach/items', { params: { path: { project } }, body: b })),
    onSuccess: refresh,
  })
  const reopen = useMutation({
    mutationFn: async (key: string) =>
      unwrap(await api.DELETE('/api/v1/projects/{project}/reach/items', { params: { path: { project }, query: { key } } })),
    onSuccess: refresh,
  })
  return { set, reopen, error: set.error ?? reopen.error }
}

function ReachRow({ item, workspace, project }: { item: ReachItem; workspace: string; project: string }) {
  const tab = fixTab(item)
  const { can } = useRole(workspace)
  const change = useReachChange(workspace, project)
  const [note, setNote] = useState('')
  const writable = can('maintainer')
  const busy = change.set.isPending || change.reopen.isPending
  return (
    <li className={item.status === 'todo' ? '' : 'opacity-70'}>
      <details className="group px-3 py-2">
        <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2 text-sm">
          {writable && canTick(item) ? (
            <input
              type="checkbox"
              className="size-4"
              checked={item.status === 'done'}
              disabled={busy}
              aria-label={`Mark "${item.title}" as done`}
              onClick={(e) => e.stopPropagation()}
              onChange={(e) => (e.target.checked ? change.set.mutate({ key: item.key, status: 'done' }) : change.reopen.mutate(item.key))}
            />
          ) : (
            <StatusIcon status={item.status} />
          )}
          <span className={item.status === 'todo' ? 'font-medium' : 'line-through'}>{item.title}</span>
          {item.registry && <Badge variant="outline">{registryLabel[item.registry] ?? item.registry}</Badge>}
          <Badge variant={impactVariant[item.impact]}>{item.impact} impact</Badge>
          <Badge variant="outline">{effortLabel[item.effort] ?? item.effort}</Badge>
          {item.kind === 'manual' && <Badge variant="outline">by hand</Badge>}
        </summary>
        <div className="mt-2 space-y-2 pl-6 text-sm text-muted-foreground">
          {item.why && <p>Why: {item.why}.</p>}
          {item.how && <p>How: {item.how}</p>}
          {item.note && <p>Note: {item.note}</p>}
          <div className="flex flex-wrap gap-3">
            {tab === 'listings' && (
              <Link to="/w/$workspace/projects/$project/listings" params={{ workspace, project }} className="text-foreground hover:underline">
                Open Listings
              </Link>
            )}
            {tab === 'distributions' && (
              <Link to="/w/$workspace/projects/$project/distributions" params={{ workspace, project }} className="text-foreground hover:underline">
                Open Distributions
              </Link>
            )}
            {item.link && (
              <a href={item.link} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-foreground hover:underline">
                Open the page <ExternalLink className="size-3" />
              </a>
            )}
          </div>
          {writable && canDismiss(item) && (
            <div className="flex flex-wrap items-center gap-2">
              <Input className="h-8 max-w-xs" placeholder="Note (optional)" maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />
              <Button variant="outline" size="sm" disabled={busy} onClick={() => change.set.mutate({ key: item.key, status: 'dismissed', note })}>
                Not applicable
              </Button>
            </div>
          )}
          {writable && canRestore(item) && (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => change.reopen.mutate(item.key)}>
              Restore
            </Button>
          )}
          {change.error && <p className="text-destructive">{change.error.message}</p>}
        </div>
      </details>
    </li>
  )
}
