// SPDX-License-Identifier: AGPL-3.0-only
import { useMemo, useState } from 'react'
import { Bar, BarChart, CartesianGrid, Legend, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import type { Schemas } from '@/lib/api'
import { formatCompact, formatNumber, registryLabel } from '@/lib/format'
import { Button } from './ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'

type Series = Schemas['Series']
type Event = Schemas['Event']

// Color follows the registry (entity), never the series index.
const color = (registry: string) => `var(--series-${registry}, var(--muted-foreground))`

function daysBetween(from: string, to: string): string[] {
  const out: string[] = []
  const d = new Date(`${from}T00:00:00Z`)
  const end = new Date(`${to}T00:00:00Z`)
  while (d <= end) {
    out.push(d.toISOString().slice(0, 10))
    d.setUTCDate(d.getUTCDate() + 1)
  }
  return out
}

// Releases appear once per version (GitHub, Docker and Go all publish
// v1.2.3): keep the earliest date.
export function releaseMarkers(events: Event[]) {
  const byVersion = new Map<string, Event>()
  for (const e of events) {
    if (e.kind !== 'release') continue
    const v = e.version.replace(/^v/, '')
    const prev = byVersion.get(v)
    if (!prev || e.occurred_at < prev.occurred_at) byVersion.set(v, e)
  }
  return [...byVersion.values()]
}

export function DailyChart({ series, events, unit }: { series: Series; events: Event[]; unit: string }) {
  const [asTable, setAsTable] = useState(false)
  const keys = series.series.map((s) => s.distribution_id)
  const label = (id: string) => {
    const s = series.series.find((x) => x.distribution_id === id)
    return s ? `${registryLabel[s.registry] ?? s.registry} ${s.registry === 'github' ? '' : s.identifier}`.trim() : id
  }
  const rows = useMemo(() => {
    const byDay = new Map<string, Record<string, number | string>>()
    for (const day of daysBetween(series.from, series.to)) byDay.set(day, { day })
    for (const s of series.series) {
      for (const p of s.points) {
        const row = byDay.get(p.day)
        // Days without data stay absent (an empty slot), never 0.
        if (row) row[s.distribution_id] = p.value
      }
    }
    return [...byDay.values()]
  }, [series])
  const inRange = (iso: string) => {
    const d = iso.slice(0, 10)
    return d >= series.from && d <= series.to
  }
  const releases = releaseMarkers(events).filter((e) => inRange(e.occurred_at))
  const annotations = events.filter((e) => e.kind === 'annotation' && inRange(e.occurred_at))

  if (series.series.length === 0) {
    return <p className="py-10 text-center text-sm text-muted-foreground">No daily {unit} yet. Values appear after the first collections.</p>
  }
  return (
    <div className="space-y-2">
      <div className="flex justify-end">
        <Button variant="ghost" size="sm" onClick={() => setAsTable((t) => !t)}>
          {asTable ? 'Show chart' : 'Show table'}
        </Button>
      </div>
      {asTable ? (
        <div className="max-h-80 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Day</TableHead>
                {keys.map((k) => (
                  <TableHead key={k} className="text-right">
                    {label(k)}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {[...rows].reverse().map((r) => (
                <TableRow key={r.day as string}>
                  <TableCell>{r.day}</TableCell>
                  {keys.map((k) => (
                    <TableCell key={k} className="text-right tabular-nums">
                      {r[k] === undefined ? 'n/a' : formatNumber(r[k] as number)}
                    </TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        <div className="h-72" role="img" aria-label={`Daily ${unit} per channel, ${series.from} to ${series.to}`}>
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={rows} margin={{ top: 16, right: 8, left: 0, bottom: 0 }} barCategoryGap={1}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis dataKey="day" tickLine={false} axisLine={false} minTickGap={40} fontSize={11} stroke="var(--muted-foreground)" />
              <YAxis tickFormatter={(v: number) => formatCompact(v)} tickLine={false} axisLine={false} width={44} fontSize={11} stroke="var(--muted-foreground)" />
              <Tooltip
                cursor={{ fill: 'var(--accent)' }}
                contentStyle={{ background: 'var(--popover)', border: '1px solid var(--border)', borderRadius: 8, fontSize: 12, color: 'var(--popover-foreground)' }}
                formatter={(v, id) => [formatNumber(Number(v)), label(String(id))]}
              />
              <Legend formatter={(id) => <span className="text-xs text-foreground">{label(String(id))}</span>} iconType="square" iconSize={10} />
              {series.series.map((s, i) => (
                <Bar
                  key={s.distribution_id}
                  dataKey={s.distribution_id}
                  stackId="a"
                  fill={color(s.registry)}
                  stroke="var(--card)"
                  strokeWidth={1}
                  radius={i === series.series.length - 1 ? [2, 2, 0, 0] : 0}
                  isAnimationActive={false}
                />
              ))}
              {releases.map((e) => (
                <ReferenceLine
                  key={`r${e.id}`}
                  x={e.occurred_at.slice(0, 10)}
                  stroke="var(--muted-foreground)"
                  strokeDasharray="3 3"
                  label={{ value: e.version, position: 'top', fontSize: 10, fill: 'var(--muted-foreground)' }}
                />
              ))}
              {annotations.map((e) => (
                <ReferenceLine
                  key={`a${e.id}`}
                  x={e.occurred_at.slice(0, 10)}
                  stroke="var(--series-annotation)"
                  strokeWidth={2}
                  label={{ value: e.title.slice(0, 24), position: 'insideTopLeft', fontSize: 10, fill: 'var(--foreground)' }}
                />
              ))}
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        Dashed lines: releases. Solid violet lines: annotations. Empty days have no data (shown as n/a, never as zero).
      </p>
    </div>
  )
}
