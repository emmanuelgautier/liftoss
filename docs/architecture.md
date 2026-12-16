# Architecture

liftoss is one Go module and one binary, `liftoss` (`cmd/liftoss`). Its
long-lived subcommands run as **separate processes**, sharing a Postgres 17
database:

- **`liftoss serve api`**: the authenticated REST API (`openapi/openapi.yaml`),
  the embedded web UI and the MCP server (`/mcp`). Internal, low volume.
- **`liftoss serve public`**: badges, public project data and a public project page, and, when
  turned on, the telemetry pixel, docs beacon and download redirect
  ([telemetry.md](telemetry.md)). Internet-facing,
  untrusted, potentially high volume.
- **`liftoss worker`**: scheduler and job runner for collectors, backfills
  and checks.

```mermaid
flowchart LR
    Browser["Web UI (SPA)"] -->|"OIDC token / API key"| API["serve api"]
    MCPClient["MCP client"] -->|"bearer"| API
    World["READMEs, docs sites"] --> PUB["serve public"]
    API -->|"api pool, WorkspaceScope"| PG[("Postgres 17")]
    PUB -->|"public pool, PublicScope"| PG
    W["worker"] -->|"worker pool, jobs table"| PG
    W -->|"internal/httpx (allowlist)"| Reg["GitHub, npm, PyPI, Docker Hub, Go proxy, ecosyste.ms"]
    API -->|"discovery, JWKS"| IdP["OIDC provider"]
```

## Why separate processes

- **Separate failure domains.** The internet-facing server keeps serving
  badges when the API is redeployed or a dashboard query is slow, and vice
  versa.
- **Separate connection pools** (`storage.api_pool`, `storage.public_pool`,
  `storage.worker_pool`): a burst of badge requests cannot starve the API of
  connections, and a backfill cannot starve either.
- **Separate exposure.** Only `serve public` needs to be on the internet. It
  has no authentication code at all: it can only read projects marked public,
  through `storage.PublicStore`, and its only write is adding daily
  telemetry counters.
- **Separate scaling.** Badge traffic scales with README views, API traffic
  with maintainers.

## Tenant isolation

Workspaces are the tenant boundary. Isolation is enforced in three layers:

1. **Types.** Every request-path query is a `storage.Store` method taking a
   `storage.WorkspaceScope`. Its fields are unexported; it is built once per
   request by `internal/authn` after resolving the caller's membership, or by
   the worker from a claimed job's `workspace_id`. Forgetting to scope a query
   is a compile error. The public server only gets `storage.PublicScope`,
   handed out by `PublicStore.ResolvePublicProject` for projects whose
   visibility is `public`, and `storage.TelemetryScope`, handed out by
   `PublicStore.ResolveTelemetry` for a project whose telemetry is on, which
   only allows adding counters to that project.
2. **Roles.** `Store` write methods call `sc.Require(role.X)` themselves, so
   a handler that forgot a check still cannot let a viewer write.
3. **Schema.** Child tables reference `(id, workspace_id)` pairs with
   composite foreign keys, so a row can never point at another workspace's
   project or distribution.

The only unscoped query types are, by design, `storage.Identity` (credential
→ workspace resolution), `storage.JobQueue` (claiming jobs across
workspaces) and `storage.Operator` (operator CLI).

## Authentication

`serve api` accepts bearer tokens only (no cookies, so no CSRF surface):

| Token | Verified by |
|---|---|
| starts with `lft_` | SHA-256 lookup in `api_keys` (scopes `read`, `write`, `mcp`) |
| JWS with an asymmetric alg | the OIDC provider's JWKS (`internal/oidc`) |
| anything else, introspection enabled | RFC 7662 introspection |

The OIDC verifier checks `iss` exactly, `aud`, `exp`/`nbf`, optional
`typ: at+jwt` and required scopes. It is provider-agnostic (Keycloak,
Zitadel, Authentik, Auth0, Dex…). An identity is its verified
`(issuer, subject)`; the workspace comes from `workspace_members`. A user in
several workspaces selects one with `X-Liftoss-Workspace`, which only
chooses among their memberships.

API keys belong to one workspace. `read` acts as viewer, `write` as
maintainer, `mcp` only opens the MCP server. Keys never act as owner, and
only signed-in members can create them.

## Outbound requests

`internal/httpx` is the only outbound client. Each connector declares the
hosts it needs; the allowlist is checked on the first request and on every
redirect. Connections to private, loopback, link-local and other special
addresses are refused at dial time (after DNS resolution, so DNS rebinding
does not help). It also enforces timeouts, a response size cap, per-host rate
limits, retries with exponential backoff and full jitter (honouring
`Retry-After`) and conditional requests (ETag / Last-Modified).

## Data model

| Table | Holds |
|---|---|
| `workspaces`, `workspace_members`, `api_keys` | tenants, OIDC members and their roles, hashed API keys |
| `projects` | one GitHub repository; visibility; ownership verification; telemetry switch (off by default) and public telemetry ID |
| `distributions` | one channel of a project: registry + identifier, where it was discovered, collection schedule |
| `credentials` | envelope-encrypted read-only credentials (owner-only data such as GitHub traffic) |
| `snapshots` | every fetched value: metric, raw value (cumulative counters stay cumulative), `fetched_at`, quality, source |
| `daily_metrics` | daily values, `native` (published per day by npm, pypistats, GitHub traffic) or `derived` (deltas between snapshots of a cumulative counter); native wins |
| `listing_snapshots` | normalized listing metadata per distribution, stored only when it changes; latest version |
| `events` | release markers (collectors) and manual annotations |
| `findings` | lint and security findings |
| `jobs` | the worker's queue |
| `telemetry_daily` | telemetry as pre-aggregated daily counters only (total, distinct visitors, breakdowns); never raw events |
| `telemetry_links` | named download links of a project (the redirect allowlist besides release assets) |
| `audit_log` | who changed what; never secrets |

Differences from the initial sketch, and why:

- `daily_metrics.source` (`native` / `derived`): npm and pypistats publish
  real per-day numbers while Docker Hub and GitHub release assets only expose
  running totals. Keeping both kinds in one table, labelled, lets the
  dashboard and backfill treat them uniformly while never letting a computed
  value overwrite a published one.
- No separate versions table: release propagation needs only the latest
  version per channel (`listing_snapshots.latest_version`) and release
  markers (`events`).

## Data quality

Every metric carries a quality flag:

- `complete`: the source published exactly this.
- `partial`: true but incomplete (e.g. npm downloads summed since the start of
  backfill; a daily delta that spans several days of missed collection).
- `estimated`: computed with an assumption (e.g. a negative delta of a
  cumulative counter, clamped to 0).
- `unavailable`: the source has no such number (e.g. Go module downloads).
  The value is `null`; liftoss never fills it in.

## Secrets

Credentials are sealed with envelope encryption (`internal/secrets`): a
fresh AES-256-GCM data key per secret, wrapped by the master key
(`secrets.master_key`). The associated data binds a ciphertext to its
workspace and kind. The API stores and lists credentials but never returns
them; only the worker decrypts, right before a request. A KMS or Vault
backend is another `secrets.Keyring` implementation.

## Web UI

A Vite + React SPA (`web/`) embedded in the binary. It logs in with OIDC
Authorization Code + PKCE as a public client and keeps tokens in memory only.
`serve api` serves it with a strict CSP: scripts and styles from the same
origin, `connect-src` limited to the API and the OIDC issuer.
