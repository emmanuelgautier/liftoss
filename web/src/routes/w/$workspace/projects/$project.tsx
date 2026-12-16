// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation } from '@tanstack/react-query'
import { Link, Outlet, createFileRoute } from '@tanstack/react-router'
import { BadgeCheck, ExternalLink, Lock, RefreshCw, Globe } from 'lucide-react'
import type { ReactNode } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { api, unwrap } from '@/lib/api'
import { useProject, useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/projects/$project')({ component: ProjectLayout })

function ProjectLayout() {
  const { workspace, project } = Route.useParams()
  const p = useProject(workspace, project)
  const { can } = useRole(workspace)
  const collect = useMutation({
    mutationFn: async () => unwrap(await api.POST('/api/v1/projects/{project}/collect', { params: { path: { project } } })),
  })

  if (p.isPending) return <Skeleton className="h-24" />
  if (p.isError) return <p className="text-sm text-destructive">Could not load the project: {p.error.message}</p>
  const data = p.data
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-2xl font-semibold">{data.name}</h1>
            {data.ownership_verified_at ? (
              <Badge variant="success">
                <BadgeCheck /> verified owner
              </Badge>
            ) : (
              <Badge variant="outline">ownership not verified</Badge>
            )}
            <Badge variant="secondary">
              {data.visibility === 'public' ? <Globe /> : <Lock />} {data.visibility}
            </Badge>
          </div>
          <a href={data.repo_url} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:underline">
            {data.repo_owner}/{data.repo_name} <ExternalLink className="size-3" />
          </a>
          {data.description && <p className="max-w-2xl text-sm text-muted-foreground">{data.description}</p>}
        </div>
        {can('maintainer') && (
          <div className="flex flex-col items-end gap-1">
            <Button variant="outline" size="sm" onClick={() => collect.mutate()} disabled={collect.isPending || collect.isSuccess}>
              <RefreshCw className={collect.isPending ? 'animate-spin' : ''} /> Collect now
            </Button>
            {collect.isSuccess && <span className="text-xs text-muted-foreground">Queued: the worker picks it up within a minute.</span>}
            {collect.isError && <span className="text-xs text-destructive">{collect.error.message}</span>}
          </div>
        )}
      </div>
      <nav className="flex gap-1 border-b text-sm" aria-label="Project">
        <Tab to="/w/$workspace/projects/$project" exact>
          Overview
        </Tab>
        <Tab to="/w/$workspace/projects/$project/distributions">Distributions</Tab>
        <Tab to="/w/$workspace/projects/$project/listings">Listings</Tab>
        <Tab to="/w/$workspace/projects/$project/reach">Reach</Tab>
        <Tab to="/w/$workspace/projects/$project/security">Security</Tab>
        <Tab to="/w/$workspace/projects/$project/telemetry">Telemetry</Tab>
        <Tab to="/w/$workspace/projects/$project/settings">Settings</Tab>
      </nav>
      <Outlet />
    </div>
  )
}

function Tab({
  to,
  exact,
  children,
}: {
  to:
    | '/w/$workspace/projects/$project'
    | '/w/$workspace/projects/$project/distributions'
    | '/w/$workspace/projects/$project/listings'
    | '/w/$workspace/projects/$project/reach'
    | '/w/$workspace/projects/$project/security'
    | '/w/$workspace/projects/$project/telemetry'
    | '/w/$workspace/projects/$project/settings'
  exact?: boolean
  children: ReactNode
}) {
  return (
    <Link
      to={to}
      from="/w/$workspace/projects/$project"
      activeOptions={{ exact }}
      className="-mb-px border-b-2 border-transparent px-3 py-2 text-muted-foreground hover:text-foreground"
      activeProps={{ className: 'border-primary! text-foreground font-medium' }}
    >
      {children}
    </Link>
  )
}
