// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Loader2, Plus, Search, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative, registryLabel } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/distributions')({ component: Distributions })

type Registry = Schemas['Registry']
const addable: Registry[] = ['npm', 'pypi', 'crates', 'dockerhub', 'ghcr', 'go', 'homebrew', 'snapcraft', 'chocolatey', 'nuget', 'winget', 'scoop', 'mcp', 'githubmcp', 'smithery']
const placeholder: Record<string, string> = {
  npm: 'package or @scope/package',
  pypi: 'project name',
  dockerhub: 'namespace/repository',
  go: 'module path, e.g. github.com/o/r',
  ghcr: 'owner/image, e.g. acme/widget',
  homebrew: 'formula or cask (jq), or owner/tap/name',
  crates: 'crate name',
  snapcraft: 'snap name',
  chocolatey: 'package id',
  nuget: 'package id, e.g. Acme.Widget',
  winget: 'Publisher.Package, e.g. Acme.gadget',
  scoop: 'app in Main/Extras, or owner/bucket-repo/app',
  mcp: 'server name, e.g. io.github.acme/widget-mcp',
  githubmcp: 'server name, e.g. io.github.acme/widget-mcp',
  smithery: 'qualified name, e.g. acme/widget',
}

function Distributions() {
  const { workspace, project } = Route.useParams()
  const { can } = useRole(workspace)
  const qc = useQueryClient()
  const key = ['distributions', workspace, project]
  const ds = useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/distributions', { params: { path: { project } } })).items,
  })
  const refresh = async () => {
    await qc.invalidateQueries({ queryKey: key })
    await qc.invalidateQueries({ queryKey: ['overview', workspace, project] })
  }
  const toggle = useMutation({
    mutationFn: async ({ id, enabled }: { id: string; enabled: boolean }) =>
      unwrap(await api.PATCH('/api/v1/projects/{project}/distributions/{id}', { params: { path: { project, id } }, body: { enabled } })),
    onSuccess: refresh,
  })
  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE('/api/v1/projects/{project}/distributions/{id}', { params: { path: { project, id } } })),
    onSuccess: refresh,
  })
  const maintainer = can('maintainer')

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Distributions</CardTitle>
          <CardDescription>The channels liftoss collects every day. Disable one to pause it; remove it to delete its history.</CardDescription>
        </CardHeader>
        <CardContent>
          {ds.isPending ? (
            <Skeleton className="h-32" />
          ) : ds.isError ? (
            <p className="text-sm text-destructive">{ds.error.message}</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Registry</TableHead>
                  <TableHead>Identifier</TableHead>
                  <TableHead>Found in</TableHead>
                  <TableHead>Last collected</TableHead>
                  <TableHead>Enabled</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {ds.data.map((d) => (
                  <TableRow key={d.id}>
                    <TableCell className="font-medium">{registryLabel[d.registry] ?? d.registry}</TableCell>
                    <TableCell>
                      <code className="text-xs">{d.identifier}</code>
                      {d.last_error && <p className="max-w-xs truncate text-xs text-destructive" title={d.last_error}>{d.last_error}</p>}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">{d.discovered_from}</TableCell>
                    <TableCell className="text-xs">{formatRelative(d.last_collected_at)}</TableCell>
                    <TableCell>
                      <Switch
                        checked={d.enabled}
                        disabled={!maintainer || toggle.isPending}
                        onCheckedChange={(enabled) => toggle.mutate({ id: d.id, enabled })}
                        aria-label={`Collect ${d.identifier}`}
                      />
                    </TableCell>
                    <TableCell className="text-right">
                      {maintainer && d.discovered_from !== 'project' && (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`Remove ${d.identifier}`}
                          onClick={() => {
                            if (window.confirm(`Remove ${d.identifier} and its collected history?`)) remove.mutate(d.id)
                          }}
                        >
                          <Trash2 />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {(toggle.isError || remove.isError) && <Alert variant="destructive">{(toggle.error ?? remove.error)?.message}</Alert>}
        </CardContent>
      </Card>
      {maintainer && <AddDistribution project={project} onAdded={refresh} />}
      {maintainer && <Rediscover workspace={workspace} project={project} onAdded={refresh} />}
    </div>
  )
}

function AddDistribution({ project, onAdded }: { project: string; onAdded: () => Promise<void> }) {
  const [registry, setRegistry] = useState<Registry>('npm')
  const [identifier, setIdentifier] = useState('')
  const add = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST('/api/v1/projects/{project}/distributions', { params: { path: { project } }, body: { registry, identifier, enabled: true } })),
    onSuccess: async () => {
      setIdentifier('')
      await onAdded()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (identifier.trim()) add.mutate()
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>Add a distribution</CardTitle>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="flex flex-wrap items-center gap-2">
          <select
            value={registry}
            onChange={(e) => setRegistry(e.target.value as Registry)}
            className="h-9 rounded-md border bg-background px-3 text-sm"
            aria-label="Registry"
          >
            {addable.map((r) => (
              <option key={r} value={r}>
                {registryLabel[r]}
              </option>
            ))}
          </select>
          <Input value={identifier} onChange={(e) => setIdentifier(e.target.value)} placeholder={placeholder[registry]} className="min-w-64 flex-1" aria-label="Identifier" />
          <Button type="submit" disabled={add.isPending || !identifier.trim()}>
            <Plus /> Add
          </Button>
        </form>
        {add.isError && <Alert variant="destructive" className="mt-3">{add.error.message}</Alert>}
      </CardContent>
    </Card>
  )
}

function Rediscover({ workspace, project, onAdded }: { workspace: string; project: string; onAdded: () => Promise<void> }) {
  const disc = useQuery({
    queryKey: ['discover', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/discover', { params: { path: { project } } })),
    enabled: false,
  })
  const add = useMutation({
    mutationFn: async (c: Schemas['Candidate']) =>
      unwrap(
        await api.POST('/api/v1/projects/{project}/distributions', {
          params: { path: { project } },
          body: { registry: c.registry as Registry, identifier: c.identifier, discovered_from: c.source, confidence: c.confidence, enabled: true },
        }),
      ),
    onSuccess: async () => {
      await onAdded()
      await disc.refetch()
    },
  })
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <div>
          <CardTitle>Detect again</CardTitle>
          <CardDescription>Re-read the repository for channels added since.</CardDescription>
        </div>
        <Button variant="outline" onClick={() => void disc.refetch()} disabled={disc.isFetching}>
          {disc.isFetching ? <Loader2 className="animate-spin" /> : <Search />} Detect
        </Button>
      </CardHeader>
      {disc.isError && (
        <CardContent>
          <Alert variant="destructive">{disc.error.message}</Alert>
        </CardContent>
      )}
      {disc.data && (
        <CardContent className="grid gap-2">
          {disc.data.candidates.map((c) => (
            <div key={`${c.registry}:${c.identifier}`} className="flex flex-wrap items-center gap-2 rounded-md border p-2 text-sm">
              <span className="font-medium">{registryLabel[c.registry] ?? c.registry}</span>
              <code className="text-xs">{c.identifier}</code>
              <Badge variant={c.confidence >= 0.9 ? 'success' : 'secondary'}>{Math.round(c.confidence * 100)}%</Badge>
              <span className="text-xs text-muted-foreground">{c.reason}</span>
              <span className="ml-auto">
                {c.already_added ? (
                  <Badge variant="outline">tracked</Badge>
                ) : !c.supported ? (
                  <Badge variant="outline">not supported yet</Badge>
                ) : (
                  <Button size="sm" variant="outline" onClick={() => add.mutate(c)} disabled={add.isPending}>
                    Add
                  </Button>
                )}
              </span>
            </div>
          ))}
          {disc.data.candidates.length === 0 && <p className="text-sm text-muted-foreground">Nothing detected.</p>}
        </CardContent>
      )}
    </Card>
  )
}
