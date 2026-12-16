// SPDX-License-Identifier: AGPL-3.0-only
import createClient, { type Middleware } from 'openapi-fetch'
import type { components, paths } from '@/api/schema.gen'
import { getAccessToken, notifyUnauthorized } from './auth'

export type Schemas = components['schemas']

// The workspace the UI acts in, set by the /w/$workspace layout.
let currentWorkspace: string | null = null
export const setCurrentWorkspace = (slug: string | null) => {
  currentWorkspace = slug
}

const auth: Middleware = {
  onRequest({ request }) {
    const token = getAccessToken()
    if (token) request.headers.set('Authorization', `Bearer ${token}`)
    if (currentWorkspace && !request.headers.has('X-Liftoss-Workspace')) {
      request.headers.set('X-Liftoss-Workspace', currentWorkspace)
    }
    return request
  },
  onResponse({ response }) {
    if (response.status === 401) notifyUnauthorized()
    return response
  },
}

export const api = createClient<paths>({ baseUrl: '' })
api.use(auth)

export class APIError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message)
  }
}

// unwrap turns an openapi-fetch result into data or a thrown APIError, for
// TanStack Query.
export function unwrap<T>(res: { data?: T; error?: unknown; response: Response }): T {
  if (res.error !== undefined || res.data === undefined) {
    const e = res.error as { error?: string; message?: string } | undefined
    if (res.response.ok && res.data === undefined) return undefined as T
    throw new APIError(res.response.status, e?.error ?? 'error', e?.message ?? res.response.statusText)
  }
  return res.data
}

// downloadExport saves a project's daily values as a file. The API takes a
// bearer token, so a plain link cannot work: the file is fetched with it.
export async function downloadExport(project: string, format: 'csv' | 'json', range: { from: string; to: string }) {
  const res = await api.GET('/api/v1/projects/{project}/export', {
    params: { path: { project }, query: { format, ...range } },
    parseAs: 'blob',
  })
  if (res.error !== undefined || res.data === undefined) {
    const e = res.error as { message?: string } | undefined
    throw new APIError(res.response.status, 'error', e?.message ?? res.response.statusText)
  }
  const url = URL.createObjectURL(res.data as Blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `${project}-${range.from}-${range.to}.${format}`
  a.click()
  URL.revokeObjectURL(url)
}
