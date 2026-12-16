// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import { fillDays } from './telemetry-chart'

describe('fillDays', () => {
  it('keeps days without counters empty, never 0', () => {
    const rows = fillDays(
      [
        { day: '2026-11-01', value: 4, unique: 3, quality: 'complete', spike: false },
        { day: '2026-11-03', value: 900, unique: null, quality: 'estimated', spike: true },
      ],
      '2026-11-01',
      '2026-11-03',
    )
    expect(rows).toEqual([
      { day: '2026-11-01', value: 4, unique: 3, spike: false },
      { day: '2026-11-02' },
      { day: '2026-11-03', value: 900, unique: null, spike: true },
    ])
  })
})
