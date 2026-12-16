// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { CircleCheck, CircleDashed, CircleHelp, ExternalLink } from 'lucide-react'
import { bySeverity, CopyBlock, SeverityIcon, severityOrder, useFindingStatus } from '@/components/findings'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative, registryLabel } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/listings')({ component: Listings })

interface NormalizedListing {
  description?: string
  keywords?: string[] | null
  homepage?: string
  repository_url?: string
  license?: string
  extra?: Record<string, unknown>
}

interface ManifestListing {
  one_liner?: string
  tags?: string[]
  homepage?: string
  license?: string
}

interface LintDetail {
  registry?: string
  identifier?: string
  field?: string
  expected?: string
  actual?: string
  fix?: string
}

type Field = 'description' | 'keywords' | 'homepage' | 'license' | 'repository'
const fields: { key: Field; label: string }[] = [
  { key: 'description', label: 'Short description' },
  { key: 'keywords', label: 'Keywords / topics' },
  { key: 'homepage', label: 'Homepage' },
  { key: 'license', label: 'License' },
  { key: 'repository', label: 'Repository' },
]

function value(l: NormalizedListing, f: Field): string {
  switch (f) {
    case 'description':
      return l.description ?? ''
    case 'keywords':
      return (l.keywords ?? []).join(', ')
    case 'homepage':
      return l.homepage ?? ''
    case 'license':
      return l.license ?? ''
    case 'repository':
      return l.repository_url ?? ''
  }
}

// lint rules name the field "topics" on GitHub and "full_description" etc.
// elsewhere; map them onto the table's rows.
function rowOf(field: string | undefined): Field | undefined {
  if (field === 'topics') return 'keywords'
  return fields.find((f) => f.key === field)?.key
}

const severityLabel: Record<string, string> = { high: 'error', medium: 'warning', info: 'info', low: 'low', critical: 'critical' }

function Listings() {
  const { workspace, project } = Route.useParams()
  const path = { params: { path: { project } } }
  const listings = useQuery({
    queryKey: ['listings', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/listings', path)).items,
  })
  const findings = useQuery({
    queryKey: ['findings', workspace, project, 'lint'],
    queryFn: async () =>
      unwrap(await api.GET('/api/v1/projects/{project}/findings', { params: { path: { project }, query: { category: 'lint' } } })).items,
  })
  if (listings.isPending || findings.isPending) return <Skeleton className="h-64" />
  if (listings.isError) return <p className="text-sm text-destructive">{listings.error.message}</p>
  if (findings.isError) return <p className="text-sm text-destructive">{findings.error.message}</p>

  const items = listings.data.filter((l) => l.registry !== 'go') // the Go proxy has no listing metadata
  const github = items.find((l) => l.registry === 'github')
  const gl = (github?.listing ?? {}) as NormalizedListing
  const manifest = gl.extra?.manifest_listing as ManifestListing | undefined
  const manifestError = gl.extra?.manifest_error as string | undefined
  const open = findings.data.filter((f) => f.status === 'open')
  const flagged = new Map<string, Schemas['Finding']>()
  for (const f of open) {
    const d = f.detail as LintDetail
    const row = rowOf(d.field)
    if (!row) continue
    const key = `${d.registry}:${d.identifier}:${row}`
    const prev = flagged.get(key)
    if (!prev || (severityOrder[f.severity] ?? 9) < (severityOrder[prev.severity] ?? 9)) flagged.set(key, f)
  }
  const reference: Record<Field, string> = manifest
    ? {
        description: manifest.one_liner ?? '',
        keywords: (manifest.tags ?? []).join(', '),
        homepage: manifest.homepage ?? '',
        license: manifest.license ?? '',
        repository: github ? `https://github.com/${github.identifier}` : '',
      }
    : {
        description: gl.description ?? '',
        keywords: (gl.keywords ?? []).join(', '),
        homepage: gl.homepage ?? '',
        license: gl.license ?? '',
        repository: gl.repository_url ?? '',
      }

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Listings across registries</CardTitle>
          <CardDescription>
            Reference: {manifest ? <>the <code>listing</code> section of <code>.liftoss.yaml</code></> : <>the GitHub repository (add a <code>listing</code> section to <code>.liftoss.yaml</code> to choose the reference yourself)</>}. Checked after every collection.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          {manifestError && <Alert variant="destructive">.liftoss.yaml could not be used: {manifestError}</Alert>}
          {items.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing collected yet.</p>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-36">Field</TableHead>
                    <TableHead className="min-w-56">Reference</TableHead>
                    {items.map((l) => (
                      <TableHead key={l.distribution_id} className="min-w-56">
                        {registryLabel[l.registry] ?? l.registry}
                        <span className="block text-xs font-normal text-muted-foreground">{l.identifier}</span>
                      </TableHead>
                    ))}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {fields.map((f) => (
                    <TableRow key={f.key}>
                      <TableCell className="align-top font-medium">{f.label}</TableCell>
                      <TableCell className="align-top text-xs">{reference[f.key] || <span className="text-muted-foreground">—</span>}</TableCell>
                      {items.map((l) => {
                        const v = value(l.listing as NormalizedListing, f.key)
                        const finding = flagged.get(`${l.registry}:${l.identifier}:${f.key}`)
                        return (
                          <TableCell key={l.distribution_id} className={`align-top text-xs ${finding ? 'bg-amber-50 dark:bg-amber-950/30' : ''}`}>
                            <div className="flex items-start gap-1.5">
                              {finding && <SeverityIcon severity={finding.severity} />}
                              <span className="line-clamp-4 break-words" title={finding?.title}>
                                {v || <span className="text-muted-foreground">—</span>}
                              </span>
                            </div>
                          </TableCell>
                        )
                      })}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
      <FindingsCard workspace={workspace} project={project} findings={findings.data} />
      <KitCard workspace={workspace} project={project} />
    </div>
  )
}

function FindingsCard({ workspace, project, findings }: { workspace: string; project: string; findings: Schemas['Finding'][] }) {
  const [showClosed, setShowClosed] = useState(false)
  const { can } = useRole(workspace)
  const update = useFindingStatus(workspace, project, 'lint')
  const shown = findings.filter((f) => showClosed || f.status === 'open').sort(bySeverity)
  const openCount = findings.filter((f) => f.status === 'open').length

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <div>
          <CardTitle>Findings ({openCount} open)</CardTitle>
          <CardDescription>Run the same checks in CI with <code>liftoss lint</code> or the GitHub Action.</CardDescription>
        </div>
        <Button variant="ghost" size="sm" onClick={() => setShowClosed((s) => !s)}>
          {showClosed ? 'Hide resolved and dismissed' : 'Show resolved and dismissed'}
        </Button>
      </CardHeader>
      <CardContent className="grid gap-2">
        {shown.length === 0 && <p className="text-sm text-muted-foreground">No open findings: listings are consistent.</p>}
        {shown.map((f) => {
          const d = f.detail as LintDetail
          return (
            <div key={f.id} className={`flex items-start gap-3 rounded-md border p-3 text-sm ${f.status !== 'open' ? 'opacity-60' : ''}`}>
              <SeverityIcon severity={f.severity} />
              <div className="grid flex-1 gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{registryLabel[d.registry ?? ''] ?? d.registry}</span>
                  <code className="text-xs">{d.identifier}</code>
                  <span>{f.title}</span>
                  <Badge variant="outline">{severityLabel[f.severity] ?? f.severity}</Badge>
                  {f.status !== 'open' && <Badge variant="secondary">{f.status}</Badge>}
                </div>
                {(d.expected || d.actual) && (
                  <div className="grid gap-0.5 text-xs text-muted-foreground">
                    {d.expected && <span>Expected: {d.expected}</span>}
                    {d.actual && <span>Found: {d.actual}</span>}
                  </div>
                )}
                {d.fix && <span className="text-xs">Fix: {d.fix}</span>}
                <span className="text-xs text-muted-foreground">
                  <code>{f.rule}</code> · first seen {formatRelative(f.first_seen_at)}
                </span>
              </div>
              {can('maintainer') && f.status !== 'resolved' && (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={update.isPending}
                  onClick={() => update.mutate({ id: f.id, status: f.status === 'open' ? 'dismissed' : 'open' })}
                >
                  {f.status === 'open' ? 'Dismiss' : 'Reopen'}
                </Button>
              )}
            </div>
          )
        })}
        {update.isError && <Alert variant="destructive">{update.error.message}</Alert>}
      </CardContent>
    </Card>
  )
}

const statusIcon: Record<string, React.ReactNode> = {
  done: <CircleCheck className="size-4 shrink-0 text-emerald-600" aria-label="done" />,
  todo: <CircleDashed className="size-4 shrink-0 text-amber-600" aria-label="to do" />,
  unknown: <CircleHelp className="size-4 shrink-0 text-muted-foreground" aria-label="unknown" />,
}

// KitCard: what to paste where. Fields only a registry website can set come
// first (with their status), then snippets for the files that feed each
// registry. liftoss never writes to a registry.
function KitCard({ workspace, project }: { workspace: string; project: string }) {
  const kit = useQuery({
    queryKey: ['listing-kit', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/listings/kit', { params: { path: { project } } })),
  })
  if (kit.isPending) return <Skeleton className="h-32" />
  if (kit.isError) return <p className="text-sm text-destructive">{kit.error.message}</p>
  const { checklist, snippets, reference_source } = kit.data
  const todo = checklist.filter((c) => c.status === 'todo').length

  return (
    <Card>
      <CardHeader>
        <CardTitle>Listing kit</CardTitle>
        <CardDescription>
          Rendered from {reference_source === 'GitHub' ? 'the GitHub repository' : <code>.liftoss.yaml</code>}. Also available offline with{' '}
          <code>liftoss generate</code>.
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-6">
        {checklist.length > 0 && (
          <section className="grid gap-2">
            <h3 className="text-sm font-medium">Set by hand on the registry websites ({todo} to do)</h3>
            {checklist.map((c) => (
              <div key={`${c.registry}:${c.identifier}:${c.field}`} className="flex items-start gap-3 rounded-md border p-3 text-sm">
                {statusIcon[c.status]}
                <div className="grid min-w-0 flex-1 gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{registryLabel[c.registry] ?? c.registry}</span>
                    <span>{c.label}</span>
                    {c.status === 'unknown' && <Badge variant="outline">not collected</Badge>}
                  </div>
                  {c.value && <code className="break-words text-xs">{c.value}</code>}
                </div>
                <Button variant="ghost" size="sm" asChild>
                  <a href={c.settings_url} target="_blank" rel="noreferrer noopener">
                    Edit <ExternalLink />
                  </a>
                </Button>
              </div>
            ))}
          </section>
        )}
        {snippets.length > 0 && (
          <section className="grid gap-2">
            <h3 className="text-sm font-medium">Snippets for your files</h3>
            {snippets.map((s) => (
              <details key={`${s.registry}:${s.file}`} className="rounded-md border p-3 text-sm">
                <summary className="cursor-pointer">
                  <span className="font-medium">{registryLabel[s.registry] ?? s.registry}</span> <code className="text-xs">{s.file}</code>
                </summary>
                <div className="mt-3 grid gap-2">
                  <CopyBlock text={s.content} label={`${s.file} snippet`} />
                  {s.note && <p className="text-xs text-muted-foreground">{s.note}</p>}
                </div>
              </details>
            ))}
          </section>
        )}
        {checklist.length === 0 && snippets.length === 0 && <p className="text-sm text-muted-foreground">Nothing collected yet.</p>}
      </CardContent>
    </Card>
  )
}
