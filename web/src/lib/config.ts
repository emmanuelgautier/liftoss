// SPDX-License-Identifier: AGPL-3.0-only

// Served unauthenticated by `liftoss serve api` at /config.json. Holds
// nothing secret: the OIDC issuer and the public client ID.
export interface AppConfig {
  // resource: optional RFC 8707 resource, so access tokens carry the API audience.
  oidc: { issuer: string; client_id: string; scopes: string[]; resource?: string }
  public_base_url: string
}

export async function loadConfig(): Promise<AppConfig> {
  const res = await fetch('/config.json', { headers: { Accept: 'application/json' } })
  if (!res.ok) throw new Error(`cannot load /config.json (${res.status})`)
  return (await res.json()) as AppConfig
}
