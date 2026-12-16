// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { BellRing, Check, ExternalLink, Minus, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { bySeverity, CopyBlock, SeverityIcon, useFindingStatus } from '@/components/findings'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatDate, formatRelative, registryLabel } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/security')({ component: Security })

// Mirrors connectors.Security (internal/connectors/security.go). Every
// field is optional: missing means "not known", never "no".
interface SecurityFacts {
  provenance?: { version: string; attested: boolean }[]
  maintainers?: string[]
  latest_digest?: string
  latest_signed?: boolean
  osv?: { version: string; vulnerabilities: { id: string; severity: string }[] }
  scorecard?: { date: string; score: number; checks: { name: string; score: number }[] }
  baseline?: {
    security_policy?: boolean
    code_owners?: boolean
    private_vulnerability_reporting?: boolean
    default_branch_protected?: boolean
    default_branch?: string
  }
  release_attestations?: { release: string; checked: number; attested: number; signatures?: string[] }
}

interface ListingData {
  latest_version?: string
  security?: SecurityFacts
}

interface SecurityDetail {
  registry?: string
  identifier?: string
  alert?: boolean
  version?: string
  evidence?: string[]
  source?: string
  url?: string
  advice?: { id: string; title?: string; text?: string; snippet?: string; lang?: string; docs?: string }
}

const packageRegistries = new Set(['npm', 'pypi', 'crates', 'go'])
const imageRegistries = new Set(['dockerhub', 'ghcr'])

function Security() {
  const { workspace, project } = Route.useParams()
  const path = { params: { path: { project } } }
  const listings = useQuery({
    queryKey: ['listings', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/listings', path)).items,
  })
  const findings = useQuery({
    queryKey: ['findings', workspace, project, 'security'],
    queryFn: async () =>
      unwrap(await api.GET('/api/v1/projects/{project}/findings', { params: { path: { project }, query: { category: 'security' } } })).items,
  })
  if (listings.isPending || findings.isPending) return <Skeleton className="h-64" />
  if (listings.isError) return <p className="text-sm text-destructive">{listings.error.message}</p>
  if (findings.isError) return <p className="text-sm text-destructive">{findings.error.message}</p>

  const alerts = findings.data.filter((f) => f.status === 'open' && (f.detail as SecurityDetail).alert)
  const github = listings.data.find((l) => l.registry === 'github')
  const channels = listings.data.filter((l) => packageRegistries.has(l.registry) || imageRegistries.has(l.registry))
  return (
    <div className="space-y-6">
      {alerts.length > 0 && (
        <Alert variant="destructive">
          <BellRing />
          <div className="grid gap-1">
            <span className="font-medium">
              {alerts.length === 1 ? 'One alert needs' : `${alerts.length} alerts need`} your attention: possible signs of an account takeover.
            </span>
            {alerts.map((a) => (
              <span key={a.id} className="text-xs">
                {registryLabel[(a.detail as SecurityDetail).registry ?? ''] ?? (a.detail as SecurityDetail).registry}: {a.title}
              </span>
            ))}
          </div>
        </Alert>
      )}
      <ChannelsCard channels={channels} />
      <RepositoryCard listing={github} />
      <FindingsCard workspace={workspace} project={project} findings={findings.data} />
    </div>
  )
}

function Fact({ ok, yes, no, unknown = 'not available' }: { ok: boolean | undefined; yes: string; no: string; unknown?: string }) {
  if (ok === undefined) return <span className="text-xs text-muted-foreground">{unknown}</span>
  return <Badge variant={ok ? 'success' : 'warning'}>{ok ? yes : no}</Badge>
}

function ChannelsCard({ channels }: { channels: Schemas['ListingItem'][] }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Packages and images</CardTitle>
        <CardDescription>What the registries say about the latest version. "Not available" means the registry does not publish it.</CardDescription>
      </CardHeader>
      <CardContent>
        {channels.length === 0 ? (
          <p className="text-sm text-muted-foreground">No package or image distribution collected yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Channel</TableHead>
                  <TableHead>Provenance</TableHead>
                  <TableHead>Known vulnerabilities</TableHead>
                  <TableHead>Publishers</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {channels.map((l) => {
                  const data = l.listing as ListingData
                  const s = data.security ?? {}
                  const latest = s.provenance?.[0]
                  const attested = latest && latest.version === data.latest_version ? latest.attested : undefined
                  return (
                    <TableRow key={l.distribution_id}>
                      <TableCell className="align-top">
                        <span className="font-medium">{registryLabel[l.registry] ?? l.registry}</span>
                        <span className="block text-xs text-muted-foreground">
                          {l.identifier} {data.latest_version && `· ${data.latest_version}`}
                        </span>
                      </TableCell>
                      <TableCell className="align-top">
                        {imageRegistries.has(l.registry) ? (
                          <Fact ok={s.latest_signed} yes="signed" no="unsigned" />
                        ) : (
                          <Fact ok={attested} yes="attested" no="none" />
                        )}
                      </TableCell>
                      <TableCell className="align-top">
                        <Vulnerabilities osv={s.osv} latest={data.latest_version} registry={l.registry} />
                      </TableCell>
                      <TableCell className="align-top text-xs">
                        {s.maintainers ? (
                          <span title={s.maintainers.join(', ')}>
                            {s.maintainers.length} account{s.maintainers.length === 1 ? '' : 's'}
                          </span>
                        ) : (
                          <span className="text-muted-foreground">{l.registry === 'npm' || l.registry === 'pypi' ? 'not public' : '—'}</span>
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function Vulnerabilities({ osv, latest, registry }: { osv: SecurityFacts['osv']; latest?: string; registry: string }) {
  if (!packageRegistries.has(registry)) return <span className="text-xs text-muted-foreground">not checked (images)</span>
  if (!osv || osv.version !== latest) return <span className="text-xs text-muted-foreground">not checked yet</span>
  if (osv.vulnerabilities.length === 0) return <Badge variant="success">none known</Badge>
  return (
    <Badge variant="destructive" title={osv.vulnerabilities.map((v) => `${v.id} (${v.severity})`).join('\n')}>
      {osv.vulnerabilities.length} in {osv.version}
    </Badge>
  )
}

function Check3({ ok, children }: { ok: boolean | undefined; children: ReactNode }) {
  const icon =
    ok === undefined ? (
      <Minus className="size-4 text-muted-foreground" aria-label="unknown" />
    ) : ok ? (
      <Check className="size-4 text-emerald-600" aria-label="yes" />
    ) : (
      <X className="size-4 text-amber-600" aria-label="no" />
    )
  return (
    <li className="flex items-center gap-2 text-sm">
      {icon}
      <span className={ok === undefined ? 'text-muted-foreground' : ''}>{children}</span>
    </li>
  )
}

function RepositoryCard({ listing }: { listing?: Schemas['ListingItem'] }) {
  if (!listing) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Repository</CardTitle>
          <CardDescription>The GitHub repository has not been collected yet.</CardDescription>
        </CardHeader>
      </Card>
    )
  }
  const s = (listing.listing as ListingData).security ?? {}
  const b = s.baseline ?? {}
  const ra = s.release_attestations
  return (
    <Card>
      <CardHeader>
        <CardTitle>Repository</CardTitle>
        <CardDescription>
          OpenSSF Scorecard and{' '}
          <a href="https://baseline.openssf.org/" target="_blank" rel="noreferrer noopener" className="underline">
            OSPS Baseline
          </a>{' '}
          controls checkable from public data. A dash means it could not be checked.
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4">
        <div className="flex flex-wrap items-baseline gap-2">
          {s.scorecard ? (
            <>
              <span className="text-3xl font-semibold tabular-nums">{s.scorecard.score.toFixed(1)}</span>
              <span className="text-sm text-muted-foreground">/ 10 Scorecard, scanned {formatDate(s.scorecard.date)}</span>
              <a
                href={`https://scorecard.dev/viewer/?uri=github.com/${listing.identifier}`}
                target="_blank"
                rel="noreferrer noopener"
                className="inline-flex items-center gap-1 text-xs hover:underline"
              >
                details <ExternalLink className="size-3" />
              </a>
            </>
          ) : (
            <span className="text-sm text-muted-foreground">
              Not in the Scorecard dataset (it scans popular repositories weekly). Run ossf/scorecard-action to get a score.
            </span>
          )}
        </div>
        <ul className="grid gap-1.5">
          <Check3 ok={b.security_policy}>Security policy (SECURITY.md)</Check3>
          <Check3 ok={b.private_vulnerability_reporting}>Private vulnerability reporting</Check3>
          <Check3 ok={b.default_branch_protected}>Default branch{b.default_branch ? ` (${b.default_branch})` : ''} protected</Check3>
          <Check3 ok={b.code_owners}>CODEOWNERS</Check3>
          <Check3 ok={ra ? ra.attested > 0 : undefined}>
            Release {ra?.release ?? ''} artifact attestations
            {ra && ra.attested === 0 && ra.signatures && ra.signatures.length > 0 ? ' (signed, not attested)' : ''}
          </Check3>
        </ul>
      </CardContent>
    </Card>
  )
}

function FindingsCard({ workspace, project, findings }: { workspace: string; project: string; findings: Schemas['Finding'][] }) {
  const [showClosed, setShowClosed] = useState(false)
  const { can } = useRole(workspace)
  const update = useFindingStatus(workspace, project, 'security')
  const shown = findings
    .filter((f) => showClosed || f.status === 'open')
    .sort((a, b) => Number(!!(b.detail as SecurityDetail).alert) - Number(!!(a.detail as SecurityDetail).alert) || bySeverity(a, b))
  const openCount = findings.filter((f) => f.status === 'open').length

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <div>
          <CardTitle>Findings ({openCount} open)</CardTitle>
          <CardDescription>Checked after every collection, from public data only. Each finding comes with a fix.</CardDescription>
        </div>
        <Button variant="ghost" size="sm" onClick={() => setShowClosed((s) => !s)}>
          {showClosed ? 'Hide resolved and dismissed' : 'Show resolved and dismissed'}
        </Button>
      </CardHeader>
      <CardContent className="grid gap-2">
        {shown.length === 0 && <p className="text-sm text-muted-foreground">No open findings.</p>}
        {shown.map((f) => {
          const d = f.detail as SecurityDetail
          return (
            <div key={f.id} className={`flex items-start gap-3 rounded-md border p-3 text-sm ${f.status !== 'open' ? 'opacity-60' : ''}`}>
              <SeverityIcon severity={f.severity} />
              <div className="grid min-w-0 flex-1 gap-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{registryLabel[d.registry ?? ''] ?? d.registry}</span>
                  <code className="text-xs">{d.identifier}</code>
                  <span>{f.title}</span>
                  <Badge variant="outline">{f.severity}</Badge>
                  {d.alert && (
                    <Badge variant="destructive">
                      <BellRing /> alert
                    </Badge>
                  )}
                  {f.status !== 'open' && <Badge variant="secondary">{f.status}</Badge>}
                </div>
                {d.evidence && d.evidence.length > 0 && (
                  <ul className="grid gap-0.5 text-xs text-muted-foreground">
                    {d.evidence.map((e) => (
                      <li key={e} className="break-words">
                        {e}
                      </li>
                    ))}
                  </ul>
                )}
                {d.advice?.title && (
                  <details className="group text-xs">
                    <summary className="cursor-pointer font-medium text-foreground">Fix: {d.advice.title}</summary>
                    <div className="mt-2 grid gap-2">
                      {d.advice.text && <p className="leading-relaxed">{d.advice.text}</p>}
                      {d.advice.snippet && <CopyBlock text={d.advice.snippet} label={`${d.advice.title} snippet`} />}
                      {d.advice.docs && (
                        <a href={d.advice.docs} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 hover:underline">
                          Documentation <ExternalLink className="size-3" />
                        </a>
                      )}
                    </div>
                  </details>
                )}
                <span className="text-xs text-muted-foreground">
                  <code>{f.rule}</code>
                  {d.source && <> · source: {d.source}</>}
                  {d.url && (
                    <>
                      {' · '}
                      <a href={d.url} target="_blank" rel="noreferrer noopener" className="hover:underline">
                        reference
                      </a>
                    </>
                  )}{' '}
                  · first seen {formatRelative(f.first_seen_at)}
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
