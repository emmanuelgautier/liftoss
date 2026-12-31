# Running locally

## Everything with Docker Compose

[`docker-compose.dev.yml`](../docker-compose.dev.yml) builds liftoss from your
checkout. It is for development only; to run a real instance, see
[deploying](deployment.md).

```sh
docker compose -f docker-compose.dev.yml --profile oidc up --build
```

This starts:

| Service | URL | Notes |
|---|---|---|
| `postgres` | `localhost:5432` | user/password/db `liftoss` |
| `migrate` | — | runs `liftoss migrate up` once |
| `api` | <http://localhost:8080> | web UI, API, MCP at `/mcp`, API docs at `/docs` (dev mode) |
| `public` | <http://localhost:8081> | badges |
| `worker` | — | collectors |
| `stubidp` (profile `oidc`) | <http://localhost:8484> | local stub OIDC provider ([StubIdP](https://github.com/cerberauth/stubidp)) |
| `bootstrap` (profile `oidc`) | — | creates the `demo` workspace owned by the user `admin` |

Open <http://localhost:8080> and sign in as `admin` with any password. The
provider accepts any username, which becomes the user's subject, so sign in
with another name to try the other roles (see "Finding a user's subject").
It is for development only.

Without `--profile oidc` there is no identity provider: create a workspace and
an API key, then use "Continue with API key" on the login page:

```sh
docker compose -f docker-compose.dev.yml run --rm api workspace create demo
docker compose -f docker-compose.dev.yml run --rm api apikey create demo --scope read --scope write --scope mcp
```

GitHub allows 60 unauthenticated requests per hour. For more, export a
fine-grained token with **no permissions** before starting:

```sh
export GITHUB_TOKEN=github_pat_...
docker compose -f docker-compose.dev.yml --profile oidc up --build
```

### Why `internal_issuer_url`

The browser reaches the provider at `http://localhost:8484`, which is also the
issuer in its tokens. Inside the compose network the API reaches it at
`http://stubidp:8484`. `auth.oidc.internal_issuer_url` tells the API to send
discovery and JWKS requests there, while tokens are still checked against
the public issuer.

### Audience

The stack sets `api.web.oidc_resource` and `auth.oidc.audience` to
`http://localhost:8080`: the web UI requests that resource (RFC 8707) and the
access tokens carry it as audience. With a production provider, use a
dedicated API resource identifier.

### Finding a user's subject

Members are keyed on the `sub` claim. A signed-in user with no workspace sees
their subject on the home page. To add them:

```sh
docker compose -f docker-compose.dev.yml run --rm api workspace member add demo <subject> --role maintainer
```

## Running the binary directly

```sh
docker compose -f docker-compose.dev.yml up -d postgres
pnpm -C web install && pnpm -C web build
go build -o liftoss ./cmd/liftoss

export LIFTOSS_STORAGE__DSN='postgres://liftoss:liftoss@localhost:5432/liftoss?sslmode=disable'
export LIFTOSS_SECRETS__MASTER_KEY=$(./liftoss secrets genkey)
export LIFTOSS_AUTH__METHODS=api_key
./liftoss migrate up
./liftoss serve api &
./liftoss serve public &
./liftoss worker
```

## Web development

```sh
pnpm -C web dev   # http://localhost:5173, proxies /api and /config.json to :8080
```

To sign in from the dev server, the provider must redirect to it:

```sh
LIFTOSS_WEB_ORIGIN=http://localhost:5173 \
  docker compose -f docker-compose.dev.yml --profile oidc up -d
```

## Tests

```sh
go test -race ./...                       # unit tests only
LIFTOSS_TEST_DSN='postgres://liftoss:liftoss@localhost:5432/liftoss?sslmode=disable' go test -race ./...
pnpm -C web test
```
