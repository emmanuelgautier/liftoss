// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import { releaseMarkers } from './daily-chart'

const ev = (id: number, version: string, occurred_at: string, kind: 'release' | 'annotation' = 'release') => ({
  id, project_id: 'p', distribution_id: null, kind, occurred_at, title: version, version, url: '', created_by: 'collector',
})

describe('releaseMarkers', () => {
  it('keeps one marker per version, at its earliest date', () => {
    const got = releaseMarkers([
      ev(1, 'v0.10.0', '2026-08-30T09:30:00Z'),
      ev(2, 'v0.10.0', '2026-08-30T09:06:00Z'),
      ev(3, '0.10.0', '2026-08-31T00:00:00Z'),
      ev(4, 'v0.9.0', '2026-04-14T22:43:00Z'),
      ev(5, '', '2026-05-01T00:00:00Z', 'annotation'),
    ])
    expect(got.map((e) => e.id).sort()).toEqual([2, 4])
  })
})
