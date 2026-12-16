// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Download, ExternalLink } from 'lucide-react'
import { useMemo, useState, type FormEvent } from 'react'
import { AdoptionCard } from '@/components/adoption-card'
import { Attribution } from '@/components/attribution'
import { BreakdownCard } from '@/components/breakdown-card'
import { DailyChart } from '@/components/daily-chart'
import { MetricTile } from '@/components/metric'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, downloadExport, unwrap, type Schemas } from '@/lib/api'
import { formatDate, formatNumber, registryLabel } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/')({ component: Overview })

type SeriesMetric = 'downloads' | 'stars_delta' | 'views'
const metricLabel: Record<SeriesMetric, string> = { downloads: 'downloads', stars_delta: 'new stars', views: 'page views' }

function isoDay(d: Date) {
  return d.toISOString().slice(0, 10)
}

// dayRange is the `days` days ending yesterday (today is still being collected).
function dayRange(days: number) {
  const to = new Date()
  to.setUTCDate(to.getUTCDate() - 1)
  const from = new Date(to)
  from.setUTCDate(from.getUTCDate() - (days - 1))
  return { from: isoDay(from), to: isoDay(to) }
}

function Overview() {
  const { workspace, project } = Route.useParams()
  const path = { params: { path: { project } } }
  const overview = useQuery({
    queryKey: ['overview', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/overview', path)),
  })

  if (overview.isPending) return <Skeleton className="h-64" />
  if (overview.isError) return <p className="text-sm text-destructive">{overview.error.message}</p>
  const o = overview.data
  const ownerTraffic = o.cards.some((c) => c.metrics.some((m) => m.metric === 'views_14d'))
  const installedBase = o.cards.some((c) => c.metrics.some((m) => m.metric === 'active_installs' && m.value !== null))

  return (
    <div className="space-y-6">
      <Card>
        <CardContent className="grid grid-cols-2 gap-6 md:grid-cols-4">
          {o.totals.map((m) => (
            <MetricTile key={m.metric} m={m} large />
          ))}
        </CardContent>
      </Card>
      <ChartCard workspace={workspace} project={project} withViews={ownerTraffic} />
      <div className="grid gap-4 md:grid-cols-2">
        {o.cards.map((c) => (
          <DistributionCard key={c.distribution.id} card={c} />
        ))}
      </div>
      {installedBase && <BreakdownCard workspace={workspace} project={project} />}
      <PropagationCard workspace={workspace} project={project} />
      <AdoptionCard workspace={workspace} project={project} />
      <MilestonesCard workspace={workspace} project={project} />
      <CoverageCard workspace={workspace} project={project} />
      {o.attribution.length > 0 && <Attribution compact />}
    </div>
  )
}

function ChartCard({ workspace, project, withViews }: { workspace: string; project: string; withViews: boolean }) {
  const [metric, setMetric] = useState<SeriesMetric>('downloads')
  const [days, setDays] = useState(90)
  const [exporting, setExporting] = useState(false)
  const [exportError, setExportError] = useState<string | null>(null)
  const { can } = useRole(workspace)
  const query = useMemo(() => dayRange(days), [days])
  const series = useQuery({
    queryKey: ['series', workspace, project, metric, days],
    queryFn: async () =>
      unwrap(await api.GET('/api/v1/projects/{project}/series', { params: { path: { project }, query: { ...query, metric } } })),
  })
  const events = useQuery({
    queryKey: ['events', workspace, project, days],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/events', { params: { path: { project }, query } })).items,
  })
  const metrics: SeriesMetric[] = withViews ? ['downloads', 'stars_delta', 'views'] : ['downloads', 'stars_delta']

  return (
    <Card>
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
        <div>
          <CardTitle>Daily {metricLabel[metric]}</CardTitle>
          <CardDescription>Per channel, with releases and your annotations.</CardDescription>
        </div>
        <div className="flex flex-wrap gap-1" role="group" aria-label="Chart options">
          {metrics.map((m) => (
            <Button key={m} size="sm" variant={m === metric ? 'secondary' : 'ghost'} onClick={() => setMetric(m)} aria-pressed={m === metric}>
              {metricLabel[m]}
            </Button>
          ))}
          <span className="mx-1 w-px bg-border" />
          {(['csv', 'json'] as const).map((f) => (
            <Button
              key={f}
              size="sm"
              variant="ghost"
              disabled={exporting}
              onClick={() => {
                setExporting(true)
                setExportError(null)
                downloadExport(project, f, query)
                  .catch((e: unknown) => setExportError(e instanceof Error ? e.message : 'export failed'))
                  .finally(() => setExporting(false))
              }}
              aria-label={`Export the last ${days} days as ${f.toUpperCase()}`}
            >
              <Download /> {f.toUpperCase()}
            </Button>
          ))}
          <span className="mx-1 w-px bg-border" />
          {[30, 90, 365].map((d) => (
            <Button key={d} size="sm" variant={d === days ? 'secondary' : 'ghost'} onClick={() => setDays(d)} aria-pressed={d === days}>
              {d}d
            </Button>
          ))}
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {series.isPending || events.isPending ? (
          <Skeleton className="h-72" />
        ) : series.isError ? (
          <p className="text-sm text-destructive">{series.error.message}</p>
        ) : (
          <DailyChart series={series.data} events={events.data ?? []} unit={metricLabel[metric]} />
        )}
        {exportError && <p className="text-sm text-destructive">{exportError}</p>}
        {can('maintainer') && <AnnotationForm workspace={workspace} project={project} />}
      </CardContent>
    </Card>
  )
}

function AnnotationForm({ workspace, project }: { workspace: string; project: string }) {
  const [day, setDay] = useState(isoDay(new Date()))
  const [title, setTitle] = useState('')
  const [url, setURL] = useState('')
  const qc = useQueryClient()
  const add = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.POST('/api/v1/projects/{project}/events', {
          params: { path: { project } },
          body: { occurred_at: `${day}T12:00:00Z`, title, ...(url ? { url } : {}) },
        }),
      ),
    onSuccess: async () => {
      setTitle('')
      setURL('')
      await qc.invalidateQueries({ queryKey: ['events', workspace, project] })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (title.trim()) add.mutate()
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-center gap-2 border-t pt-4 text-sm">
      <span className="text-muted-foreground">Annotate:</span>
      <Input type="date" value={day} onChange={(e) => setDay(e.target.value)} className="w-40" aria-label="Date" />
      <Input placeholder="What happened (blog post, talk, HN…)" value={title} onChange={(e) => setTitle(e.target.value)} className="min-w-48 flex-1" maxLength={300} aria-label="Title" />
      <Input placeholder="Link (optional)" value={url} onChange={(e) => setURL(e.target.value)} className="w-56" aria-label="Link" />
      <Button type="submit" size="sm" variant="outline" disabled={!title.trim() || add.isPending}>
        Add
      </Button>
      {add.isError && <span className="text-destructive">{add.error.message}</span>}
    </form>
  )
}

function DistributionCard({ card }: { card: Schemas['DistributionCard'] }) {
  const d = card.distribution
  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2">
            <span className="inline-block size-2.5 rounded-sm" style={{ background: `var(--series-${d.registry}, var(--muted-foreground))` }} aria-hidden />
            {registryLabel[d.registry] ?? d.registry}
          </CardTitle>
          {card.latest_version && <Badge variant="secondary">{card.latest_version}</Badge>}
        </div>
        <CardDescription>
          <a href={card.url} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 hover:underline">
            {d.identifier} <ExternalLink className="size-3" />
          </a>
          {d.last_collected_at ? ` · collected ${formatDate(d.last_collected_at)}` : ' · not collected yet'}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
          {card.metrics.map((m) => (
            <MetricTile key={`${m.metric}-${m.label}`} m={m} />
          ))}
        </div>
        {d.last_error && <Alert variant="destructive">Last collection failed: {d.last_error}</Alert>}
        {card.notes
          .filter((n) => !card.metrics.some((m) => m.note === n))
          .map((n) => (
          <p key={n} className="text-xs text-muted-foreground">
            {n}
          </p>
        ))}
        {card.attribution.map((a) => (
          <p key={a} className="text-xs text-muted-foreground">
            {a}
          </p>
        ))}
      </CardContent>
    </Card>
  )
}

type StatusBadge = { label: string; variant: 'success' | 'warning' | 'secondary' | 'outline' }
const unknownStatus: StatusBadge = { label: 'unknown', variant: 'outline' }
const statusBadge: Record<string, StatusBadge> = {
  up_to_date: { label: 'up to date', variant: 'success' },
  behind: { label: 'behind', variant: 'warning' },
  ahead: { label: 'ahead', variant: 'secondary' },
  unknown: { label: 'unknown', variant: 'outline' },
}

function PropagationCard({ workspace, project }: { workspace: string; project: string }) {
  const prop = useQuery({
    queryKey: ['propagation', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/propagation', { params: { path: { project } } })),
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>Release propagation</CardTitle>
        <CardDescription>
          {prop.data?.reference_version
            ? `Latest GitHub release: ${prop.data.reference_version} (${formatDate(prop.data.reference_at)})`
            : 'No GitHub release collected yet.'}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {prop.isPending ? (
          <Skeleton className="h-20" />
        ) : prop.isError ? (
          <p className="text-sm text-destructive">{prop.error.message}</p>
        ) : prop.data.channels.length === 0 ? (
          <p className="text-sm text-muted-foreground">No other channel tracked.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Channel</TableHead>
                <TableHead>Latest version</TableHead>
                <TableHead>Published</TableHead>
                <TableHead>Status</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {prop.data.channels.map((c) => {
                const s = statusBadge[c.status] ?? unknownStatus
                return (
                  <TableRow key={c.distribution_id}>
                    <TableCell>
                      <span className="font-medium">{registryLabel[c.registry] ?? c.registry}</span>{' '}
                      <span className="text-xs text-muted-foreground">{c.identifier}</span>
                    </TableCell>
                    <TableCell>{c.latest_version || '—'}</TableCell>
                    <TableCell>{formatDate(c.latest_version_at)}</TableCell>
                    <TableCell>
                      <Badge variant={s.variant}>{s.label}</Badge> <span className="text-xs text-muted-foreground">{c.lag}</span>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  )
}

function CoverageCard({ workspace, project }: { workspace: string; project: string }) {
  const cov = useQuery({
    queryKey: ['coverage', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/coverage', { params: { path: { project } } })),
  })
  if (cov.isPending) return <Skeleton className="h-24" />
  if (cov.isError) return <p className="text-sm text-destructive">{cov.error.message}</p>
  const c = cov.data
  return (
    <Card>
      <CardHeader>
        <CardTitle>Distribution gaps</CardTitle>
        <CardDescription>
          {c.kinds.length > 0 ? `Looks like: ${c.kinds.join(', ')} (${c.evidence.join('; ')}).` : c.note}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {c.gaps.length === 0 ? (
          c.kinds.length > 0 && <p className="text-sm text-muted-foreground">{c.note}</p>
        ) : (
          <>
            <ul className="space-y-2">
              {c.gaps.map((g) => (
                <li key={g.registry} className="text-sm">
                  <Badge variant={g.priority === 'recommended' ? 'warning' : 'outline'}>{g.priority}</Badge>{' '}
                  <span className="font-medium">{registryLabel[g.registry] ?? g.registry}</span>{' '}
                  <span className="text-muted-foreground">{g.reason}</span>
                </li>
              ))}
            </ul>
            <p className="mt-3 text-xs text-muted-foreground">{c.note}</p>
          </>
        )}
      </CardContent>
    </Card>
  )
}

function MilestonesCard({ workspace, project }: { workspace: string; project: string }) {
  const ms = useQuery({
    queryKey: ['milestones', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/milestones', { params: { path: { project } } })),
  })
  if (ms.isPending) return <Skeleton className="h-24" />
  if (ms.isError) return <p className="text-sm text-destructive">{ms.error.message}</p>
  const { items, best_week: best } = ms.data
  if (items.length === 0 && !best) return null
  const fmt = formatNumber
  return (
    <Card>
      <CardHeader>
        <CardTitle>Milestones</CardTitle>
        <CardDescription>Round numbers passed, from the collected data.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2 text-sm">
        {items.map((m) => (
          <p key={m.metric}>
            <span className="font-medium">{m.label}</span>: {fmt(m.value)}
            {m.quality !== 'complete' && <span className="text-muted-foreground"> ({m.quality})</span>}
            {m.reached > 0 && <span> · passed {fmt(m.reached)}</span>}
            {m.next > 0 && <span className="text-muted-foreground"> · next {fmt(m.next)}</span>}
          </p>
        ))}
        {best && (
          <p>
            <span className="font-medium">Best week</span>: {fmt(best.value)} downloads, {best.from} to {best.to}
            {best.current && <Badge className="ml-2">in progress</Badge>}
            <span className="block text-xs text-muted-foreground">{best.note}</span>
          </p>
        )}
      </CardContent>
    </Card>
  )
}
