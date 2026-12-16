// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { BadgeCheck, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { CopyField } from '@/components/copy-field'
import { CredentialsCard } from '@/components/credentials-card'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { api, unwrap } from '@/lib/api'
import { formatDate } from '@/lib/format'
import { useProject, useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project/settings')({ component: Settings })

function Settings() {
  const { workspace, project } = Route.useParams()
  const { can, publicBaseURL } = useRole(workspace)
  const p = useProject(workspace, project)
  const qc = useQueryClient()
  const visibility = useMutation({
    mutationFn: async (pub: boolean) =>
      unwrap(await api.PATCH('/api/v1/projects/{project}', { params: { path: { project } }, body: { visibility: pub ? 'public' : 'private' } })),
    onSuccess: (data) => qc.setQueryData(['project', workspace, project], data),
  })
  if (p.isPending) return <Skeleton className="h-40" />
  if (p.isError) return <p className="text-sm text-destructive">{p.error.message}</p>
  const owner = can('owner')
  const isPublic = p.data.visibility === 'public'

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Visibility</CardTitle>
          <CardDescription>
            Public projects get badges and a public JSON summary on the public server. Owner-only data (GitHub traffic) is never published.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex items-center gap-3">
          <Switch id="public" checked={isPublic} disabled={!owner || visibility.isPending} onCheckedChange={(v) => visibility.mutate(v)} />
          <Label htmlFor="public">{isPublic ? 'Public' : 'Private'}</Label>
          {!owner && <span className="text-xs text-muted-foreground">Only owners can change this.</span>}
          {visibility.isError && <span className="text-sm text-destructive">{visibility.error.message}</span>}
        </CardContent>
      </Card>
      <BadgesCard workspace={workspace} project={project} base={publicBaseURL} isPublic={isPublic} />
      {owner && <VerificationCard workspace={workspace} project={project} />}
      {owner && <CredentialsCard workspace={workspace} project={project} />}
      {owner && <DeleteCard workspace={workspace} project={project} />}
    </div>
  )
}

function BadgesCard({ workspace, project, base, isPublic }: { workspace: string; project: string; base: string; isPublic: boolean }) {
  const root = base.replace(/\/$/, '')
  const svg = `${root}/badge/${workspace}/${project}.svg`
  const shields = `https://img.shields.io/endpoint?url=${encodeURIComponent(`${root}/badge/${workspace}/${project}.json`)}`
  return (
    <Card>
      <CardHeader>
        <CardTitle>Badges</CardTitle>
        <CardDescription>
          Served by the public server, cached for an hour, with no cookies or tracking. Per-registry badges: add <code>/npm.svg</code>,{' '}
          <code>/pypi.svg</code>, <code>/dockerhub.svg</code>, <code>/github.svg</code> or <code>/go.svg</code> to the project path.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {!isPublic && <Alert>Badges and the public page show “not found” until the project is public.</Alert>}
        {isPublic && base && <img src={svg} alt="liftoss installs badge" className="h-5" />}
        <CopyField label="Markdown" value={`![installs](${svg})`} />
        <CopyField label="shields.io endpoint" value={shields} />
        <CopyField label="Public project page (shareable)" value={`${root}/p/${workspace}/${project}`} />
      </CardContent>
    </Card>
  )
}

function VerificationCard({ workspace, project }: { workspace: string; project: string }) {
  const qc = useQueryClient()
  const [domain, setDomain] = useState('')
  const v = useQuery({
    queryKey: ['verification', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/verification', { params: { path: { project } } })),
  })
  const check = useMutation({
    mutationFn: async (body: { method: 'repo_file' | 'dns_txt'; domain?: string }) =>
      unwrap(await api.POST('/api/v1/projects/{project}/verification', { params: { path: { project } }, body })),
    onSuccess: async (res) => {
      if (res.verified) {
        qc.setQueryData(['project', workspace, project], res.project)
        await qc.invalidateQueries({ queryKey: ['verification', workspace, project] })
      }
    },
  })
  if (v.isPending) return <Skeleton className="h-40" />
  if (v.isError) return <p className="text-sm text-destructive">{v.error.message}</p>
  const data = v.data
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Ownership {data.verified && <Badge variant="success"><BadgeCheck /> verified {formatDate(data.verified_at as string | null)}</Badge>}
        </CardTitle>
        <CardDescription>
          Proving that you control the repository unlocks owner-only data such as GitHub traffic. The token below is not a secret.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        <div className="space-y-2">
          <h3 className="text-sm font-medium">Option 1: a file in the repository</h3>
          <p className="text-sm text-muted-foreground">
            Commit <code>{data.repo_file.path}</code> to the default branch with:
          </p>
          <pre className="rounded-md bg-muted p-3 text-xs">{data.repo_file.snippet}</pre>
          <Button size="sm" variant="outline" onClick={() => check.mutate({ method: 'repo_file' })} disabled={check.isPending}>
            {check.isPending && check.variables?.method === 'repo_file' && <Loader2 className="animate-spin" />} Check the file
          </Button>
        </div>
        <div className="space-y-2">
          <h3 className="text-sm font-medium">Option 2: a DNS TXT record</h3>
          <p className="text-sm text-muted-foreground">
            On the domain of the repository's website (as set on GitHub), add a <code>{data.dns_record.type}</code> record named{' '}
            <code>{data.dns_record.name}.&lt;domain&gt;</code> with value:
          </p>
          <CopyField label="TXT value" value={data.dns_record.value} />
          <div className="flex items-center gap-2">
            <Input placeholder="example.com" value={domain} onChange={(e) => setDomain(e.target.value)} className="max-w-64" aria-label="Domain" />
            <Button size="sm" variant="outline" onClick={() => check.mutate({ method: 'dns_txt', domain })} disabled={!domain || check.isPending}>
              Check DNS
            </Button>
          </div>
        </div>
        {check.data && <Alert variant={check.data.verified ? 'default' : 'destructive'}>{check.data.message}</Alert>}
        {check.isError && <Alert variant="destructive">{check.error.message}</Alert>}
      </CardContent>
    </Card>
  )
}

function DeleteCard({ workspace, project }: { workspace: string; project: string }) {
  const [confirm, setConfirm] = useState('')
  const navigate = useNavigate()
  const qc = useQueryClient()
  const del = useMutation({
    mutationFn: async () => unwrap(await api.DELETE('/api/v1/projects/{project}', { params: { path: { project } } })),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ['projects', workspace] })
      void navigate({ to: '/w/$workspace/projects', params: { workspace } })
    },
  })
  return (
    <Card className="border-destructive/40">
      <CardHeader>
        <CardTitle>Delete project</CardTitle>
        <CardDescription>Deletes the project and all its collected history. This cannot be undone.</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-wrap items-center gap-2">
        <Input placeholder={`Type ${project} to confirm`} value={confirm} onChange={(e) => setConfirm(e.target.value)} className="max-w-64" aria-label="Confirm project slug" />
        <Button variant="destructive" disabled={confirm !== project || del.isPending} onClick={() => del.mutate()}>
          Delete
        </Button>
        {del.isError && <span className="text-sm text-destructive">{del.error.message}</span>}
      </CardContent>
    </Card>
  )
}
