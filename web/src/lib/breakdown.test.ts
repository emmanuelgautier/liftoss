// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import { latestBreakdown } from './breakdown'

const pt = (day: string, value: number) => ({ day, value, quality: 'complete' as const })
const s = (key: string, points: ReturnType<typeof pt>[]) => ({
  distribution_id: 'd',
  registry: 'snapcraft',
  identifier: 'widget',
  key,
  points,
})

describe('latestBreakdown', () => {
  it('uses the latest day with a value and sorts by size, other last', () => {
    const r = latestBreakdown([
      s('US', [pt('2026-11-04', 60), pt('2026-11-05', 63)]),
      s('(other)', [pt('2026-11-05', 50)]),
      s('FR', [pt('2026-11-05', 40)]),
      s('DE', [pt('2026-11-04', 9)]), // no value on the latest day: not listed
    ])
    expect(r.day).toBe('2026-11-05')
    expect(r.total).toBe(153)
    expect(r.rows.map((x) => x.key)).toEqual(['US', 'FR', '(other)'])
    expect(r.rows[0]?.share).toBeCloseTo(63 / 153)
  })
  it('is empty without data', () => {
    expect(latestBreakdown([])).toEqual({ day: null, total: 0, rows: [] })
  })
})
