// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import { createColumnHelper, tableFeatures, useTable } from '@tanstack/react-table'
import { BadgeCheck, FolderGit2 } from 'lucide-react'
import { AddProjectDialog } from '@/components/add-project-dialog'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { useRole } from '@/lib/hooks'
import { formatDate } from '@/lib/format'

export const Route = createFileRoute('/w/$workspace/projects/')({ component: Projects })

type Project = Schemas['Project']
const features = tableFeatures({})
const helper = createColumnHelper<typeof features, Project>()
const columns = helper.columns([
  helper.accessor('name', {
    header: 'Project',
    cell: (info) => <ProjectLink project={info.row.original} />,
  }),
  helper.accessor('repo_url', {
    header: 'Repository',
    cell: (info) => <span className="text-muted-foreground">{info.row.original.repo_owner}/{info.row.original.repo_name}</span>,
  }),
  helper.accessor('ownership_verified_at', {
    header: 'Ownership',
    cell: (info) =>
      info.getValue() ? (
        <Badge variant="success"><BadgeCheck /> verified</Badge>
      ) : (
        <Badge variant="outline">unverified</Badge>
      ),
  }),
  helper.accessor('visibility', { header: 'Visibility', cell: (info) => <Badge variant="secondary">{info.getValue()}</Badge> }),
  helper.accessor('created_at', { header: 'Added', cell: (info) => formatDate(info.getValue()) }),
])

const empty: Project[] = []

function ProjectLink({ project }: { project: Project }) {
  const { workspace } = Route.useParams()
  return (
    <Link to="/w/$workspace/projects/$project" params={{ workspace, project: project.slug }} className="font-medium hover:underline">
      {project.name}
    </Link>
  )
}

function Projects() {
  const { workspace } = Route.useParams()
  const projects = useQuery({
    queryKey: ['projects', workspace],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects')).items,
  })
  const table = useTable({ features, columns, data: projects.data ?? empty })
  const { can } = useRole(workspace)
  const add = can('maintainer') ? <AddProjectDialog workspace={workspace} /> : null

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold">Projects</h1>
          <p className="text-sm text-muted-foreground">One repository, every channel it ships through.</p>
        </div>
        {add}
      </div>
      {projects.isPending ? (
        <Skeleton className="h-40" />
      ) : projects.isError ? (
        <p className="text-sm text-destructive">Could not load projects: {projects.error.message}</p>
      ) : projects.data.length === 0 ? (
        <Card className="items-center py-14 text-center">
          <FolderGit2 className="size-10 text-muted-foreground" />
          <CardHeader>
            <CardTitle>No projects yet</CardTitle>
            <CardDescription>Add a GitHub repository; liftoss finds its npm, PyPI, Go and Docker Hub distributions.</CardDescription>
          </CardHeader>
          <CardContent>{add}</CardContent>
        </Card>
      ) : (
        <Card className="py-2">
          <CardContent className="px-2">
            <Table>
              <TableHeader>
                {table.getHeaderGroups().map((group) => (
                  <TableRow key={group.id}>
                    {group.headers.map((header) => (
                      <TableHead key={header.id}>{header.isPlaceholder ? null : <table.FlexRender header={header} />}</TableHead>
                    ))}
                  </TableRow>
                ))}
              </TableHeader>
              <TableBody>
                {table.getRowModel().rows.map((row) => (
                  <TableRow key={row.id}>
                    {row.getAllCells().map((cell) => (
                      <TableCell key={cell.id}>
                        <table.FlexRender cell={cell} />
                      </TableCell>
                    ))}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
