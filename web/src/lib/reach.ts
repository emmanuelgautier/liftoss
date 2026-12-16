// SPDX-License-Identifier: AGPL-3.0-only
import type { Schemas } from '@/lib/api'

export type ReachItem = Schemas['ReachItem']
export type ReachGroup = ReachItem['group']

export const groupOrder: ReachGroup[] = ['listing', 'distribution', 'discovery', 'community']

export const groupLabel: Record<string, string> = {
  listing: 'Fix what registries show',
  distribution: 'Be where users look',
  discovery: 'Be found by agents and directories',
  community: 'Launch, docs and contribution',
}

// groupReach splits the list into its groups, in display order. The order
// of the items inside a group is the server's ranking and is kept.
export function groupReach(items: ReachItem[]): { group: ReachGroup; items: ReachItem[] }[] {
  const rank = (g: string) => {
    const i = groupOrder.indexOf(g as ReachGroup)
    return i < 0 ? groupOrder.length : i
  }
  const byGroup = new Map<ReachGroup, ReachItem[]>()
  for (const it of items) byGroup.set(it.group, [...(byGroup.get(it.group) ?? []), it])
  return [...byGroup.entries()].sort((a, b) => rank(a[0]) - rank(b[0])).map(([group, list]) => ({ group, items: list }))
}

// progress counts the items that still matter: a dismissed item is not
// applicable and is left out of the total. There is no percentage.
export function progress(items: ReachItem[]): { done: number; total: number } {
  const live = items.filter((i) => i.status !== 'dismissed')
  return { done: live.filter((i) => i.status === 'done').length, total: live.length }
}

// fixTab names the project page where an item is fixed, when there is one.
export function fixTab(item: ReachItem): 'distributions' | 'listings' | undefined {
  switch (item.source) {
    case 'coverage':
      return 'distributions'
    case 'finding':
    case 'kit':
      return 'listings'
    default:
      return undefined
  }
}

// canTick: a manual item has a checkbox (to tick it, or to untick it again).
export const canTick = (item: ReachItem): boolean => item.kind === 'manual' && item.status !== 'dismissed'

// canDismiss: an open item can be declared not applicable. A done item has
// nothing left to dismiss.
export const canDismiss = (item: ReachItem): boolean => item.status === 'todo'

// canRestore: a dismissed item can be brought back.
export const canRestore = (item: ReachItem): boolean => item.status === 'dismissed'
