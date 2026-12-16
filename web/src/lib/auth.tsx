// SPDX-License-Identifier: AGPL-3.0-only
import { InMemoryWebStorage, UserManager, WebStorageStateStore, type User } from 'oidc-client-ts'
import { createContext, use, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import type { AppConfig } from './config'

// Authentication for the web UI.
//
// OIDC Authorization Code + PKCE with a public client. Tokens live only in
// memory (InMemoryWebStorage): never localStorage, never cookies. A page
// reload therefore re-runs the login redirect, which is instant while the
// identity provider's session is alive. Only the transient PKCE verifier and
// state go to sessionStorage, and only between the redirect and the callback.
//
// An API key can be used instead (handy when no OIDC provider is set up); it
// is kept in memory too.

export interface Session {
  kind: 'oidc' | 'api_key'
  token: string
  name: string
}

interface AuthState {
  session: Session | null
  oidcEnabled: boolean
  login: (returnTo?: string) => Promise<void>
  loginWithAPIKey: (key: string) => void
  completeLogin: () => Promise<string>
  logout: () => Promise<void>
}

const AuthContext = createContext<AuthState | null>(null)

// Read by the API client middleware (src/lib/api.ts).
let currentToken: string | null = null
export const getAccessToken = () => currentToken
// Route guards use this rather than router context, which lags one render
// behind a login.
export const isSignedIn = () => currentToken !== null
const setAccessToken = (t: string | null) => {
  currentToken = t
}

let onUnauthorized: (() => void) | null = null
export const notifyUnauthorized = () => onUnauthorized?.()
const setUnauthorizedHandler = (h: (() => void) | null) => {
  onUnauthorized = h
}

function sessionFromUser(user: User | null): Session | null {
  if (!user || user.expired) return null
  const p = user.profile
  return { kind: 'oidc', token: user.access_token, name: (p.email ?? p.preferred_username ?? p.name ?? p.sub) as string }
}

export function AuthProvider({ config, children }: { config: AppConfig; children: ReactNode }) {
  const oidcEnabled = config.oidc.issuer !== '' && config.oidc.client_id !== ''
  const manager = useMemo(() => {
    if (!oidcEnabled) return null
    return new UserManager({
      authority: config.oidc.issuer,
      client_id: config.oidc.client_id,
      redirect_uri: `${window.location.origin}/auth/callback`,
      post_logout_redirect_uri: `${window.location.origin}/login`,
      response_type: 'code',
      scope: config.oidc.scopes.join(' '),
      ...(config.oidc.resource ? { resource: config.oidc.resource } : {}),
      userStore: new WebStorageStateStore({ store: new InMemoryWebStorage() }),
      stateStore: new WebStorageStateStore({ store: window.sessionStorage }),
      // Renewal uses a refresh token when the provider issues one; iframe
      // renewal is blocked by our CSP, and a 401 sends the user to login.
      automaticSilentRenew: true,
      monitorSession: false,
    })
  }, [config, oidcEnabled])

  const [session, setSessionState] = useState<Session | null>(null)
  // The token is published to the API client as soon as it changes, not on
  // the next render, so the first query after login already carries it.
  const setSession = useCallback((s: Session | null) => {
    setAccessToken(s?.token ?? null)
    setSessionState(s)
  }, [])

  useEffect(() => {
    if (!manager) return
    const loaded = (u: User) => setSession(sessionFromUser(u))
    const expired = () => setSession(null)
    manager.events.addUserLoaded(loaded)
    manager.events.addAccessTokenExpired(expired)
    return () => {
      manager.events.removeUserLoaded(loaded)
      manager.events.removeAccessTokenExpired(expired)
    }
  }, [manager, setSession])

  const value = useMemo<AuthState>(
    () => ({
      session,
      oidcEnabled,
      login: async (returnTo = '/') => {
        if (!manager) throw new Error('OIDC is not configured on this server')
        await manager.signinRedirect({ state: { returnTo } })
      },
      loginWithAPIKey: (key: string) => setSession({ kind: 'api_key', token: key.trim(), name: 'API key' }),
      completeLogin: async () => {
        if (!manager) return '/'
        const user = await manager.signinRedirectCallback()
        setSession(sessionFromUser(user))
        const state = user.state as { returnTo?: string } | undefined
        const to = state?.returnTo ?? '/'
        // Only same-origin relative paths: never an open redirect.
        return to.startsWith('/') && !to.startsWith('//') ? to : '/'
      },
      logout: async () => {
        setSession(null)
        if (manager && session?.kind === 'oidc') {
          await manager.removeUser()
          try {
            await manager.signoutRedirect()
            return
          } catch {
            // Provider without end_session_endpoint: local logout is enough.
          }
        }
        window.location.assign('/login')
      },
    }),
    [manager, oidcEnabled, session, setSession],
  )

  useEffect(() => {
    setUnauthorizedHandler(() => setSession(null))
    return () => setUnauthorizedHandler(null)
  }, [setSession])

  return <AuthContext value={value}>{children}</AuthContext>
}

export function useAuth(): AuthState {
  const ctx = use(AuthContext)
  if (!ctx) throw new Error('useAuth outside AuthProvider')
  return ctx
}
