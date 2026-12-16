// SPDX-License-Identifier: AGPL-3.0-only
import { useMemo, useState } from 'react'
import { Bar, BarChart, CartesianGrid, Cell, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import type { Schemas } from '@/lib/api'
import { formatCompact, formatNumber } from '@/lib/format'
import { Button } from './ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'

type Point = Schemas['TelemetryPoint']

export interface TelemetryRow {
  day: string
  value?: number
  unique?: number | null
  spike?: boolean
}

// fillDays lays points out on every day of the range. Days without a
// counter stay without a value (an empty slot), never 0.
export function fillDays(points: Point[], from: string, to: string): TelemetryRow[] {
  const byDay = new Map(points.map((p) => [p.day, p]))
  const out: TelemetryRow[] = []
  const d = new Date(`${from}T00:00:00Z`)
  const end = new Date(`${to}T00:00:00Z`)
  while (d <= end) {
    const day = d.toISOString().slice(0, 10)
    const p = byDay.get(day)
    out.push(p ? { day, value: p.value, unique: p.unique, spike: p.spike } : { day })
    d.setUTCDate(d.getUTCDate() + 1)
  }
  return out
}

export function TelemetryChart({ points, from, to, label }: { points: Point[]; from: string; to: string; label: string }) {
  const [asTable, setAsTable] = useState(false)
  const rows = useMemo(() => fillDays(points, from, to), [points, from, to])
  if (points.length === 0) {
    return <p className="py-6 text-center text-sm text-muted-foreground">Nothing counted in this period.</p>
  }
  return (
    <div className="space-y-2">
      <div className="flex justify-end">
        <Button variant="ghost" size="sm" onClick={() => setAsTable((t) => !t)}>
          {asTable ? 'Show chart' : 'Show table'}
        </Button>
      </div>
      {asTable ? (
        <div className="max-h-72 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Day</TableHead>
                <TableHead className="text-right">Count</TableHead>
                <TableHead className="text-right">Distinct visitors</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {[...rows].reverse().map((r) => (
                <TableRow key={r.day}>
                  <TableCell>
                    {r.day} {r.spike && <span className="text-xs text-amber-700 dark:text-amber-300">(possible inflation)</span>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{r.value === undefined ? 'n/a' : formatNumber(r.value)}</TableCell>
                  <TableCell className="text-right tabular-nums">{r.unique == null ? 'n/a' : formatNumber(r.unique)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        <div className="h-48" role="img" aria-label={`${label} per day, ${from} to ${to}`}>
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={rows} margin={{ top: 8, right: 8, left: 0, bottom: 0 }} barCategoryGap={1}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis dataKey="day" tickLine={false} axisLine={false} minTickGap={40} fontSize={11} stroke="var(--muted-foreground)" />
              <YAxis tickFormatter={(v: number) => formatCompact(v)} tickLine={false} axisLine={false} width={44} fontSize={11} stroke="var(--muted-foreground)" allowDecimals={false} />
              <Tooltip
                cursor={{ fill: 'var(--accent)' }}
                contentStyle={{ background: 'var(--popover)', border: '1px solid var(--border)', borderRadius: 8, fontSize: 12, color: 'var(--popover-foreground)' }}
                formatter={(v, _name, item) => {
                  const r = item.payload as TelemetryRow
                  const extra = r.unique != null ? ` (${formatNumber(r.unique)} distinct)` : ''
                  return [`${formatNumber(Number(v))}${extra}${r.spike ? ', possible inflation' : ''}`, label]
                }}
              />
              <Bar dataKey="value" radius={[2, 2, 0, 0]} isAnimationActive={false}>
                {rows.map((r) => (
                  <Cell key={r.day} fill={r.spike ? 'var(--chart-4)' : 'var(--series-github)'} />
                ))}
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </div>
  )
}
