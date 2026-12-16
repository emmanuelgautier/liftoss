# Running locally

## Everything with Docker Compose

```sh
docker compose --profile dex up --build
```

This starts:

| Service | URL | Notes |
|---|---|---|
| `postgres` | `localhost:5432` | user/password/db `liftoss` |
| `migrate` | — | runs `liftoss migrate up` once |
| `api` | <http://localhost:8080> | web UI, API, MCP at `/mcp`, API docs at `/docs` (dev mode) |
| `public` | <http://localhost:8081> | badges |
| `worker` | — | collectors |
| `dex` (profile `dex`) | <http://localhost:5556/dex> | local OIDC provider ([Dex](https://dexidp.io)) |
| `bootstrap` (profile `dex`) | — | creates the `demo` workspace owned by the Dex user `admin` |

Open <http://localhost:8080> and sign in with `admin@example.com` /
`password`. That user owns the `demo` workspace. The Dex configuration is
[`.docker/dex/config.yaml`](../.docker/dex/config.yaml): add users under
`staticPasswords`, then give them a role (see "Finding a user's subject").

Without `--profile dex` there is no identity provider: create a workspace and
an API key, then use "Continue with API key" on the login page:

```sh
docker compose run --rm api workspace create demo
docker compose run --rm api apikey create demo --scope read --scope write --scope mcp
```

GitHub allows 60 unauthenticated requests per hour. For more, export a
fine-grained token with **no permissions** before starting:

```sh
export GITHUB_TOKEN=github_pat_...
docker compose --profile dex up --build
```

### Why `internal_issuer_url`

The browser reaches Dex at `http://localhost:5556/dex`, which is also the
issuer in its tokens. Inside the compose network the API reaches it at
`http://dex:5556/dex`. `auth.oidc.internal_issuer_url` tells the API to send
discovery and JWKS requests there, while tokens are still checked against
the public issuer.

### Audience

Dex cannot issue access tokens for an API audience: they carry the client ID,
so the stack sets `auth.oidc.audience` to `liftoss-web`. With a production
provider, use a dedicated API resource identifier and, if the provider
supports RFC 8707, set `api.web.oidc_resource` so the web UI requests it.

### Finding a user's subject

Members are keyed on the `sub` claim. A signed-in user with no workspace sees
their subject on the home page. To add them:

```sh
docker compose run --rm api workspace member add demo <subject> --role maintainer
```

## Running the binary directly

```sh
docker compose up -d postgres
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

The Dex configuration already accepts the dev server's callback
(`http://localhost:5173/auth/callback`), so you can sign in from it.

## Tests

```sh
go test -race ./...                       # unit tests only
LIFTOSS_TEST_DSN='postgres://liftoss:liftoss@localhost:5432/liftoss?sslmode=disable' go test -race ./...
pnpm -C web test
```
