// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from '@tanstack/react-query'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap } from '@/lib/api'
import { formatNumber, registryLabel } from '@/lib/format'

// AdoptionCard shows the adoption index: each channel against its own
// history, never a total across units.
export function AdoptionCard({ workspace, project }: { workspace: string; project: string }) {
  const q = useQuery({
    queryKey: ['adoption', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/adoption', { params: { path: { project } } })),
  })
  if (q.isPending) return <Skeleton className="h-24" />
  if (q.isError) return <p className="text-sm text-destructive">{q.error.message}</p>
  const a = q.data
  if (a.index === null && a.left_out.length === 0) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle>Adoption index</CardTitle>
        <CardDescription>Downloads of the last 30 days against the channel's own usual level (100 = as usual).</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {a.index === null ? (
          <p className="text-muted-foreground">{a.note}</p>
        ) : (
          <>
            <p>
              <span className="text-3xl font-semibold">{a.index.toFixed(1)}</span>
              {a.quality !== 'complete' && <Badge className="ml-2">{a.quality}</Badge>}
            </p>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Channel</TableHead>
                  <TableHead className="text-right">Last 30 days</TableHead>
                  <TableHead className="text-right">Usual</TableHead>
                  <TableHead className="text-right">Index</TableHead>
                  <TableHead className="text-right">Weight</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {a.channels.map((c) => (
                  <TableRow key={c.distribution_id}>
                    <TableCell>
                      {registryLabel[c.registry] ?? c.registry} <span className="text-muted-foreground">{c.identifier}</span>
                      {c.quality !== 'complete' && <span className="text-muted-foreground"> ({c.quality})</span>}
                    </TableCell>
                    <TableCell className="text-right">{formatNumber(c.recent)}</TableCell>
                    <TableCell className="text-right">{formatNumber(c.typical)}</TableCell>
                    <TableCell className="text-right">{c.index.toFixed(1)}</TableCell>
                    <TableCell className="text-right">{Math.round(c.weight * 100)}%</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </>
        )}
        {a.left_out.length > 0 && (
          <ul className="text-xs text-muted-foreground">
            {a.left_out.map((l) => (
              <li key={l.distribution_id}>
                Left out: {registryLabel[l.registry] ?? l.registry} {l.identifier}, {l.reason}
              </li>
            ))}
          </ul>
        )}
        <p className="text-xs text-muted-foreground">{a.formula}</p>
        {a.index !== null && <p className="text-xs text-muted-foreground">{a.note}</p>}
      </CardContent>
    </Card>
  )
}
