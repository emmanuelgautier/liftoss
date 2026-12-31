# Deploying with Docker Compose

[`docker-compose.yml`](../docker-compose.yml) runs liftoss from the published
image: PostgreSQL 17, a one-shot `migrate`, the `api`, `public` and `worker`
processes, and a reverse proxy that is the single entry point. It works with plain Docker Compose and with platforms that
deploy a Compose file from a Git repository. To run liftoss from source on your
machine, see [running locally](running-locally.md) instead.

## Variables

Set these in your platform, or in a `.env` file next to `docker-compose.yml`
(`chmod 600`, never commit it).

| Variable | Required | Value |
|---|---|---|
| `POSTGRES_PASSWORD` | yes | database password, applied when the database is first created |
| `LIFTOSS_SECRETS__MASTER_KEY` | yes | `openssl rand -base64 32`. Back it up: stored credentials cannot be read without it |
| `LIFTOSS_URL` | yes | public address, without trailing slash, e.g. `https://liftoss.example.com` |
| `LIFTOSS_VERSION` | no | image tag, `latest` by default. Set a release such as `v0.1.1` to stay on it |
| `LIFTOSS_COLLECTORS__GITHUB__TOKEN` | no | fine-grained token with **no permissions**, for a higher rate limit |

The file also passes through the variables for [OIDC](#sign-in-with-oidc),
email notifications (`LIFTOSS_NOTIFICATIONS__SMTP__*`),
[telemetry](telemetry.md) and `LIFTOSS_PUBLIC__TRUSTED_PROXIES`. Every setting
is described in the [configuration reference](configuration.md). To use one
that the file does not list, add it to the service's `environment`.

## Entry point

The `proxy` service ([Caddy](../.docker/proxy/Caddyfile)) listens on port 8080
and splits requests between the two servers:

| Path | Served by | Who it is for |
|---|---|---|
| `/public/*` | `public` | everyone: badges, public pages, telemetry |
| everything else | `api` | you and your team: web UI, API, MCP (authenticated) |

One address means `api` is reachable by whoever reaches the badges. It requires
authentication, but if it should stay private, allow only `/public/*` from the
internet in your TLS proxy and the rest from your network or VPN.

No host port is published, and the proxy does not terminate TLS. Route your TLS
proxy to `proxy:8080`, with `LIFTOSS_URL` as its address. A platform or a proxy
running in Docker joins the stack's network and uses that name. For a proxy
running on the host, publish the port on the loopback interface with a
`docker-compose.override.yml`, which `docker compose` reads automatically:

```yaml
services:
  proxy:
    ports: ["127.0.0.1:8080:8080"]
```

## Start

```sh
docker compose up -d
```

Then create your workspace and, to sign in, an API key. Run these on the host,
or from a terminal inside the `api` container (`/app/liftoss workspace ...`):

```sh
docker compose exec api /app/liftoss workspace create demo
docker compose exec api /app/liftoss apikey create demo --scope read --scope write --scope mcp
```

Open `LIFTOSS_URL` and choose "Continue with API key".

## Sign in with OIDC

Any OIDC provider works (Keycloak, Zitadel, Authentik, Auth0, Dex…). Register
a public client (Authorization Code with PKCE) whose redirect URI is
`<LIFTOSS_URL>/auth/callback`, then set:

| Variable | Value |
|---|---|
| `LIFTOSS_AUTH__METHODS` | `api_key,oidc` |
| `LIFTOSS_AUTH__OIDC__ISSUER_URL` | the provider's issuer URL |
| `LIFTOSS_AUTH__OIDC__AUDIENCE` | audience of the access tokens for the API |
| `LIFTOSS_API__WEB__OIDC_CLIENT_ID` | the client's ID |
| `LIFTOSS_API__WEB__OIDC_RESOURCE` | optional, RFC 8707 resource to request |

For opaque access tokens, also set `LIFTOSS_AUTH__OIDC__INTROSPECTION__ENABLED`,
`..._CLIENT_ID` and `..._CLIENT_SECRET`.

Make yourself owner of a workspace with your `sub` claim (a signed-in user
without a workspace sees it on the home page):

```sh
docker compose exec api /app/liftoss workspace member add demo <subject> --role owner
```

## Upgrades and backups

The stack follows the newest release: each `docker compose up -d`, or redeploy
from your platform, pulls it. `migrate` then applies schema changes before the
new processes start. To choose when you upgrade, set `LIFTOSS_VERSION`.

Back up the database before an upgrade, and keep the master key with your
backups:

```sh
docker compose exec -T postgres pg_dump -U liftoss liftoss > liftoss.sql
```
