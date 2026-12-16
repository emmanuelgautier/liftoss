// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from 'vitest'
import type { Schemas } from '@/lib/api'
import { defaultName, githubTokenURL, snapCommand } from './credentials-card'

const dist = (registry: string, identifier: string) => ({ registry, identifier }) as Schemas['Distribution']

describe('credential helpers', () => {
  it('names credentials after their channel', () => {
    expect(defaultName(dist('snapcraft', 'widget'))).toBe('Snapcraft metrics · widget')
    expect(defaultName(dist('github', 'acme/widget'))).toBe('GitHub traffic · acme/widget')
  })

  it('exports a metrics-only Snapcraft login to a file', () => {
    expect(snapCommand('widget', '2027-11-08')).toBe(
      'snapcraft export-login --snaps widget --acls package_metrics --expires 2027-11-08 widget-metrics.login',
    )
  })

  it('pre-fills a GitHub token with only Administration read', () => {
    const u = new URL(githubTokenURL('acme/widget', '2099-01-01'))
    expect(u.pathname).toBe('/settings/personal-access-tokens/new')
    expect(u.searchParams.get('target_name')).toBe('acme')
    expect(u.searchParams.get('administration')).toBe('read')
    expect(u.searchParams.get('expires_in')).toBe('366') // GitHub's maximum
    expect((u.searchParams.get('name') ?? '').length).toBeLessThanOrEqual(40)
    const perms = [...u.searchParams.keys()].filter((k) => !['name', 'description', 'target_name', 'expires_in'].includes(k))
    expect(perms).toEqual(['administration'])
  })
})
