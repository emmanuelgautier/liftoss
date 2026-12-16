// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import { canDismiss, canRestore, canTick, fixTab, groupReach, progress, type ReachItem } from './reach'

const item = (key: string, over: Partial<ReachItem> = {}): ReachItem => ({
  key,
  group: 'listing',
  title: key,
  impact: 'medium',
  effort: 'minutes',
  kind: 'auto',
  status: 'todo',
  source: 'finding',
  ...over,
})

describe('groupReach', () => {
  it('orders groups and keeps the input order inside each', () => {
    const groups = groupReach([
      item('a', { group: 'discovery' }),
      item('b', { group: 'listing' }),
      item('c', { group: 'distribution' }),
      item('d', { group: 'listing' }),
    ])
    expect(groups.map((g) => g.group)).toEqual(['listing', 'distribution', 'discovery'])
    expect(groups[0]?.items.map((i) => i.key)).toEqual(['b', 'd'])
  })
  it('omits empty groups and handles an empty list', () => {
    expect(groupReach([])).toEqual([])
  })
})

describe('progress', () => {
  it('leaves dismissed items out of the total', () => {
    expect(progress([item('a', { status: 'done' }), item('b'), item('c', { status: 'dismissed' })])).toEqual({ done: 1, total: 2 })
  })
  it('is zero for an empty list: no invented percentage', () => {
    expect(progress([])).toEqual({ done: 0, total: 0 })
  })
})

describe('fixTab', () => {
  it('points to the page where the item is fixed', () => {
    expect(fixTab(item('x', { source: 'coverage' }))).toBe('distributions')
    expect(fixTab(item('x', { source: 'finding' }))).toBe('listings')
    expect(fixTab(item('x', { source: 'kit' }))).toBe('listings')
    expect(fixTab(item('x', { source: 'catalog' }))).toBeUndefined()
  })
})

describe('what a maintainer can do with an item', () => {
  it('ticks manual items only, and not a dismissed one', () => {
    expect(canTick(item('a', { kind: 'manual' }))).toBe(true)
    expect(canTick(item('a', { kind: 'manual', status: 'done' }))).toBe(true) // to untick it
    expect(canTick(item('a', { kind: 'manual', status: 'dismissed' }))).toBe(false)
    expect(canTick(item('a', { kind: 'auto' }))).toBe(false)
  })
  it('declares only an open item not applicable, and restores only a dismissed one', () => {
    expect(canDismiss(item('a'))).toBe(true)
    expect(canDismiss(item('a', { status: 'done' }))).toBe(false)
    expect(canDismiss(item('a', { status: 'dismissed' }))).toBe(false)
    expect(canRestore(item('a', { status: 'dismissed' }))).toBe(true)
    expect(canRestore(item('a'))).toBe(false)
  })
})
