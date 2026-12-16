// SPDX-License-Identifier: AGPL-3.0-only
import type { Schemas } from './api'

type Series = Schemas['Breakdowns']['series']

export interface BreakdownRow {
  key: string
  value: number
  // Share of the day's total, 0 to 1.
  share: number
}

// latestBreakdown is the split of the most recent day that has any value:
// one row per key, largest first, with its share of that day's total. A key
// with no value that day is not listed (never shown as 0).
export function latestBreakdown(series: Series): { day: string | null; total: number; rows: BreakdownRow[] } {
  let day: string | null = null
  for (const s of series) for (const p of s.points) if (day === null || p.day > day) day = p.day
  if (day === null) return { day: null, total: 0, rows: [] }
  const byKey = new Map<string, number>()
  for (const s of series) {
    const p = s.points.find((x) => x.day === day)
    if (p) byKey.set(s.key, (byKey.get(s.key) ?? 0) + p.value)
  }
  const total = [...byKey.values()].reduce((a, b) => a + b, 0)
  const rows = [...byKey.entries()]
    .map(([key, value]) => ({ key, value, share: total > 0 ? value / total : 0 }))
    // "(other)" always comes last, whatever its size.
    .sort((a, b) => Number(a.key === '(other)') - Number(b.key === '(other)') || b.value - a.value || a.key.localeCompare(b.key))
  return { day, total, rows }
}
