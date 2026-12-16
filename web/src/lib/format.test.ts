// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import { formatCompact, formatNumber } from './format'

describe('format', () => {
  it('formats compact numbers', () => {
    expect(formatCompact(12400)).toBe('12.4K')
    expect(formatCompact(null)).toBe('—')
  })
  it('never invents a number for missing data', () => {
    expect(formatNumber(undefined)).toBe('—')
    expect(formatNumber(0)).toBe('0')
  })
})

describe('formatCompact rounds down', () => {
  it('never inflates', () => {
    expect(formatCompact(29_954)).toBe('29.9K')
    expect(formatCompact(1_000)).toBe('1K')
    expect(formatCompact(154_999)).toBe('154K')
    expect(formatCompact(999)).toBe('999')
    expect(formatCompact(null)).toBe('—')
  })
})
