// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from './api'

export type Role = 'owner' | 'maintainer' | 'viewer'

const rank: Record<Role, number> = { viewer: 0, maintainer: 1, owner: 2 }

// useRole returns the caller's role in the current workspace. The API
// enforces roles; the UI only hides what would be refused.
export function useRole(workspace: string) {
  const q = useQuery({
    queryKey: ['workspace', workspace],
    queryFn: async () => unwrap(await api.GET('/api/v1/workspace')),
  })
  const role = (q.data?.role ?? 'viewer') as Role
  return {
    role,
    publicBaseURL: q.data?.public_base_url ?? '',
    can: (min: Role) => q.data !== undefined && rank[role] >= rank[min],
  }
}

export function useProject(workspace: string, project: string) {
  return useQuery({
    queryKey: ['project', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}', { params: { path: { project } } })),
  })
}
