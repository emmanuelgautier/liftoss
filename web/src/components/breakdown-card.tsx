// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap } from '@/lib/api'
import { latestBreakdown } from '@/lib/breakdown'
import { formatDate, formatNumber } from '@/lib/format'

const dimensions = [
  { id: 'country', label: 'Country' },
  { id: 'version', label: 'Version' },
  { id: 'os', label: 'Operating system' },
  { id: 'channel', label: 'Channel' },
] as const

// BreakdownCard splits the Snap Store installed base (owner-only publisher
// metrics) by country, version, operating system or channel.
export function BreakdownCard({ workspace, project }: { workspace: string; project: string }) {
  const [dimension, setDimension] = useState<(typeof dimensions)[number]['id']>('country')
  const q = useQuery({
    queryKey: ['breakdowns', workspace, project, dimension],
    queryFn: async () =>
      unwrap(await api.GET('/api/v1/projects/{project}/breakdowns', { params: { path: { project }, query: { dimension } } })),
  })
  const latest = useMemo(() => latestBreakdown(q.data?.series ?? []), [q.data])
  return (
    <Card>
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
        <div>
          <CardTitle>Installed base breakdown</CardTitle>
          <CardDescription>
            Devices with the snap installed{latest.day ? ` on ${formatDate(latest.day)}` : ''}, from your publisher metrics. Small groups are summed under
            (other).
          </CardDescription>
        </div>
        <div className="flex flex-wrap gap-1" role="group" aria-label="Split by">
          {dimensions.map((d) => (
            <Button key={d.id} size="sm" variant={d.id === dimension ? 'secondary' : 'ghost'} aria-pressed={d.id === dimension} onClick={() => setDimension(d.id)}>
              {d.label}
            </Button>
          ))}
        </div>
      </CardHeader>
      <CardContent>
        {q.isPending ? (
          <Skeleton className="h-32" />
        ) : q.isError ? (
          <p className="text-sm text-destructive">{q.error.message}</p>
        ) : latest.rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">The store has no data for this split yet.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{dimensions.find((d) => d.id === dimension)?.label}</TableHead>
                <TableHead className="text-right">Devices</TableHead>
                <TableHead className="w-1/3">Share</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {latest.rows.map((r) => (
                <TableRow key={r.key}>
                  <TableCell className="font-medium">{r.key}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatNumber(r.value)}</TableCell>
                  <TableCell>
                    <div className="flex items-center gap-2">
                      <div className="h-2 flex-1 rounded bg-muted" aria-hidden>
                        <div className="h-2 rounded bg-primary" style={{ width: `${Math.max(r.share * 100, 1)}%` }} />
                      </div>
                      <span className="w-12 text-right text-xs text-muted-foreground tabular-nums">{(r.share * 100).toFixed(1)}%</span>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  )
}
