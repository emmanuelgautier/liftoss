// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute, Link } from '@tanstack/react-router'
import { ExternalLink, RotateCcw, ShieldCheck, Trash2, TriangleAlert } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { CopyBlock } from '@/components/findings'
import { QualityBadge } from '@/components/metric'
import { TelemetryChart } from '@/components/telemetry-chart'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatNumber } from '@/lib/format'
import { useProject, useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/telemetry')({ component: Telemetry })

type Telemetry = Schemas['Telemetry']
type Kind = Schemas['TelemetryKind']

const kindLabel: Record<Kind['kind'], { title: string; unit: string; empty: string }> = {
  pixel: { title: 'README views', unit: 'views', empty: 'Add the README snippet to start counting.' },
  beacon: { title: 'Documentation page views', unit: 'page views', empty: 'Add the documentation snippet to your docs site.' },
  redirect: { title: 'Downloads through liftoss links', unit: 'downloads', empty: 'Use the download links in your README or install docs.' },
  client: { title: 'AI clients connecting to your MCP server', unit: 'sessions', empty: 'Add the MCP snippet to your server to see which clients connect.' },
}

const dimensionLabel: Record<string, string> = {
  source: 'Source',
  country: 'Country',
  path: 'Page',
  referrer_host: 'Referrer',
  asset: 'File',
  version: 'Version',
  client: 'AI client',
  protocol: 'MCP protocol version',
}

const valueLabel: Record<string, string> = { github_readme: 'GitHub README (image proxy)' }

const ranges = [7, 30, 90, 365]

function dayISO(d: Date) {
  return d.toISOString().slice(0, 10)
}

function Telemetry() {
  const { workspace, project } = Route.useParams()
  const { can } = useRole(workspace)
  const p = useProject(workspace, project)
  const qc = useQueryClient()
  const [days, setDays] = useState(30)
  const to = new Date()
  const from = new Date(to)
  from.setUTCDate(from.getUTCDate() - (days - 1))
  const t = useQuery({
    queryKey: ['telemetry', workspace, project, days],
    queryFn: async () =>
      unwrap(
        await api.GET('/api/v1/projects/{project}/telemetry', {
          params: { path: { project }, query: { from: dayISO(from), to: dayISO(to) } },
        }),
      ),
  })
  const refresh = async (data: Schemas['Project']) => {
    qc.setQueryData(['project', workspace, project], data)
    await qc.invalidateQueries({ queryKey: ['telemetry', workspace, project] })
  }
  const toggle = useMutation({
    mutationFn: async (on: boolean) =>
      unwrap(await api.PATCH('/api/v1/projects/{project}', { params: { path: { project } }, body: { telemetry_enabled: on } })),
    onSuccess: refresh,
  })
  const rotate = useMutation({
    mutationFn: async () => unwrap(await api.POST('/api/v1/projects/{project}/telemetry/rotate', { params: { path: { project } } })),
    onSuccess: refresh,
  })

  if (t.isPending || p.isPending) return <Skeleton className="h-64" />
  if (t.isError) return <p className="text-sm text-destructive">{t.error.message}</p>
  if (p.isError) return <p className="text-sm text-destructive">{p.error.message}</p>
  const data = t.data
  const owner = can('owner')

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Privacy-friendly telemetry</CardTitle>
          <CardDescription>
            Counts README views, documentation page views and downloads without tracking people: no cookies, no stored IP address, daily totals
            only. Visitors sending Do Not Track or Global Privacy Control only add to the total.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {!data.instance_enabled && (
            <Alert>
              Telemetry is turned off on this liftoss instance. An operator can turn it on with <code>public.telemetry.enabled</code> (see
              docs/telemetry.md).
            </Alert>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Switch
              id="telemetry"
              checked={data.enabled}
              disabled={!owner || toggle.isPending || (!data.instance_enabled && !data.enabled)}
              onCheckedChange={(v) => toggle.mutate(v)}
            />
            <Label htmlFor="telemetry">{data.enabled ? 'Counting' : 'Off'}</Label>
            {!owner && <span className="text-xs text-muted-foreground">Only owners can change this.</span>}
            {toggle.isError && <span className="text-sm text-destructive">{toggle.error.message}</span>}
          </div>
          {data.endpoints && (
            <div className="flex flex-wrap items-center gap-3 text-sm">
              <a href={data.endpoints.policy} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 hover:underline">
                Public page: what this project measures <ExternalLink className="size-3" />
              </a>
              {owner && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={rotate.isPending}
                  onClick={() => {
                    if (window.confirm('Every snippet and link with the current ID stops counting and redirecting. Continue?')) rotate.mutate()
                  }}
                >
                  <RotateCcw /> New telemetry ID
                </Button>
              )}
              {rotate.isError && <span className="text-sm text-destructive">{rotate.error.message}</span>}
            </div>
          )}
        </CardContent>
      </Card>

      {data.endpoints && <SnippetsCard data={data} />}

      {(data.enabled || data.kinds.some((k) => k.points.length > 0)) && (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-lg font-semibold">Counts</h2>
            <div className="flex gap-1" role="group" aria-label="Period">
              {ranges.map((r) => (
                <Button key={r} variant={r === days ? 'secondary' : 'ghost'} size="sm" onClick={() => setDays(r)} aria-pressed={r === days}>
                  {r} days
                </Button>
              ))}
            </div>
          </div>
          {data.kinds.map((k) => (
            <KindCard key={k.kind} k={k} data={data} />
          ))}
          {data.country_enabled && data.attribution && <p className="text-xs text-muted-foreground">{data.attribution}</p>}
        </>
      )}

      {data.endpoints && <LinksCard workspace={workspace} project={project} data={data} owner={owner} />}
    </div>
  )
}

function SnippetsCard({ data }: { data: Telemetry }) {
  const { workspace, project } = Route.useParams()
  return (
    <Card>
      <CardHeader>
        <CardTitle>Snippets</CardTitle>
        <CardDescription>
          {data.enabled ? 'Paste them where you want to count.' : 'Nothing is counted while telemetry is off: the pixel and the beacon answer without counting.'}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        {!data.redirects_enabled && (
          <Alert>
            <ShieldCheck />
            <span>
              Download links redirect only once{' '}
              <Link to="/w/$workspace/projects/$project/settings" params={{ workspace, project }} className="underline">
                ownership is verified
              </Link>
              .
            </span>
          </Alert>
        )}
        {data.snippets.map((s) => (
          <div key={s.id} className="space-y-1.5">
            <h3 className="text-sm font-medium">{s.label}</h3>
            <CopyBlock text={s.content} label={s.label} />
            {s.note && <p className="text-xs text-muted-foreground">{s.note}</p>}
          </div>
        ))}
      </CardContent>
    </Card>
  )
}

function KindCard({ k, data }: { k: Kind; data: Telemetry }) {
  const meta = kindLabel[k.kind]
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          {meta.title} <QualityBadge quality={k.quality} note={k.notes.join(' ')} />
        </CardTitle>
        <CardDescription>
          {formatNumber(k.total)} {meta.unit}
          {k.unique > 0 && ` · ${formatNumber(k.unique)} distinct visitors (summed per day)`} · {data.from} to {data.to}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {k.notes.map((n) => (
          <p key={n} className="flex items-start gap-2 text-xs text-muted-foreground">
            <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden /> {n}
          </p>
        ))}
        {k.points.length === 0 && !data.enabled ? null : <TelemetryChart points={k.points} from={data.from} to={data.to} label={meta.title} />}
        {k.points.length === 0 && data.enabled && <p className="text-xs text-muted-foreground">{meta.empty}</p>}
        {k.breakdowns.length > 0 && (
          <div className="grid gap-4 md:grid-cols-2">
            {k.breakdowns.map((b) => (
              <BreakdownTable key={b.dimension} b={b} min={data.min_breakdown_count} />
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function BreakdownTable({ b, min }: { b: Kind['breakdowns'][number]; min: number }) {
  return (
    <div>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{dimensionLabel[b.dimension] ?? b.dimension}</TableHead>
            <TableHead className="text-right">Count</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {b.items.map((it) => (
            <TableRow key={it.value}>
              <TableCell className="max-w-64 truncate font-mono text-xs" title={it.value}>
                {valueLabel[it.value] ?? it.value}
              </TableCell>
              <TableCell className="text-right tabular-nums">{formatNumber(it.count)}</TableCell>
            </TableRow>
          ))}
          {b.other > 0 && (
            <TableRow>
              <TableCell className="text-xs text-muted-foreground" title={`Values with fewer than ${min} hits on a day are not shown.`}>
                other (fewer than {min} a day)
              </TableCell>
              <TableCell className="text-right tabular-nums">{formatNumber(b.other)}</TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  )
}

function LinksCard({ workspace, project, data, owner }: { workspace: string; project: string; data: Telemetry; owner: boolean }) {
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [target, setTarget] = useState('')
  const invalidate = () => qc.invalidateQueries({ queryKey: ['telemetry', workspace, project] })
  const put = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT('/api/v1/projects/{project}/telemetry/links/{name}', {
          params: { path: { project, name: name.trim() } },
          body: { target_url: target.trim() },
        }),
      ),
    onSuccess: async () => {
      setName('')
      setTarget('')
      await invalidate()
    },
  })
  const del = useMutation({
    mutationFn: async (n: string) =>
      unwrap(await api.DELETE('/api/v1/projects/{project}/telemetry/links/{name}', { params: { path: { project, name: n } } })),
    onSuccess: invalidate,
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    put.mutate()
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>Download links</CardTitle>
        <CardDescription>
          Release assets of the repository work without setup ({data.endpoints?.redirect}&lt;tag or latest&gt;/&lt;file&gt;). Named links redirect
          anywhere else you choose, such as an install script: {data.endpoints?.redirect}&lt;name&gt;.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {data.links.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Redirects to</TableHead>
                {owner && <TableHead className="w-12" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.links.map((l) => (
                <TableRow key={l.name}>
                  <TableCell className="font-mono text-xs">{l.name}</TableCell>
                  <TableCell className="max-w-96 truncate font-mono text-xs" title={l.target_url}>
                    {l.target_url}
                  </TableCell>
                  {owner && (
                    <TableCell>
                      <Button variant="ghost" size="icon" aria-label={`Delete ${l.name}`} disabled={del.isPending} onClick={() => del.mutate(l.name)}>
                        <Trash2 />
                      </Button>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {owner && (
          <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
            <div className="grid gap-1">
              <Label htmlFor="link-name">Name</Label>
              <Input id="link-name" placeholder="install.sh" value={name} onChange={(e) => setName(e.target.value)} className="w-40" />
            </div>
            <div className="grid flex-1 gap-1">
              <Label htmlFor="link-target">Target (https)</Label>
              <Input
                id="link-target"
                placeholder="https://raw.githubusercontent.com/owner/repo/main/install.sh"
                value={target}
                onChange={(e) => setTarget(e.target.value)}
                className="min-w-64"
              />
            </div>
            <Button type="submit" disabled={!name || !target || put.isPending}>
              Save link
            </Button>
          </form>
        )}
        {put.isError && <p className="text-sm text-destructive">{put.error.message}</p>}
        {del.isError && <p className="text-sm text-destructive">{del.error.message}</p>}
      </CardContent>
    </Card>
  )
}
