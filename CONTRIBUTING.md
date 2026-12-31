# Contributing to liftoss

Thanks for helping! liftoss is AGPL-3.0-only; by contributing you agree that
your contribution is licensed under the same terms.

## Ground rules

- Read [docs/architecture.md](docs/architecture.md) and the
  [conventions](#conventions) below: they hold the rules every change must
  follow (workspace scoping, outbound HTTP client, no secrets in logs,
  read-only scopes only).
- Security issues go through [SECURITY.md](SECURITY.md), never public issues.
- Be kind: see [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## Development setup

Requirements: Go (version in `go.mod`), Node 22+ and pnpm 10, Docker,
golangci-lint v2.

```sh
pnpm -C web install
pnpm -C web build          # the Go binary embeds web/dist
go build ./...
go test -race ./...
golangci-lint run
```

Integration tests (`*_integration_test.go`) need Postgres and only run when
`LIFTOSS_TEST_DSN` is set:

```sh
docker compose -f docker-compose.dev.yml up -d postgres
LIFTOSS_TEST_DSN=postgres://liftoss:liftoss@localhost:5432/liftoss?sslmode=disable go test -race ./...
```

Full local stack: `docker compose -f docker-compose.dev.yml --profile oidc up --build`
(see [docs/running-locally.md](docs/running-locally.md)).

Web dev server with hot reload (proxies the API to `localhost:8080`):

```sh
pnpm -C web dev
```

## Conventions

- Every Go and TS/TSX source file starts with
  `// SPDX-License-Identifier: AGPL-3.0-only`.
- **Tenant isolation is enforced by types.** Request-path queries are
  `storage.Store` methods taking a `storage.WorkspaceScope`; the public
  server only uses `storage.PublicStore`. Never add an unscoped method to
  `Store`, and re-check the role (`sc.Require(role.X)`) in write methods.
- **All outbound HTTP goes through `internal/httpx`** (allowlist, SSRF guard,
  timeouts, rate limits). Never widen the allowlist beyond the hosts a
  connector needs.
- **Connectors are read-only** and ask for the least privilege. Document the
  exact permission in `docs/connectors/`.
- **Never invent numbers.** Missing data is `null` with quality
  `unavailable`; estimated data is labelled as such.
- **No secrets in logs, errors, API responses, MCP output or fixtures.**
  Credentials are decrypted only in the worker, right before use.
- Logging uses `log/slog`: method, path and status only, never headers,
  query strings, bodies or tokens.
- Web: bearer tokens only (no cookies for API auth), tokens never in
  `localStorage`, and the strict CSP stays.
- liftoss collects no telemetry about its own users. Project telemetry is off
  by default and never stores IP addresses, user agents, query strings or raw
  events.
- Tests live next to the code. Integration tests are named
  `*_integration_test.go`. Registry clients are tested against `httptest`
  servers with recorded JSON in `testdata/`: no live network calls.
- GitHub Actions are pinned by commit SHA, and web dependencies are pinned
  exactly.

## Changes to configuration

Config structs live in `internal/config`. After changing them, regenerate the
reference:

```sh
go run ./tools/gendocs > docs/configuration.md
```

CI fails if `docs/configuration.md` is stale.

## Changes to the API

`openapi/openapi.yaml` is the contract. Update it first, then regenerate the
web client types with `pnpm -C web gen:api`.

## Connectors

See [docs/connectors/writing-a-connector.md](docs/connectors/writing-a-connector.md)
for the contract and the full checklist. In short, a new registry is a new
package under `internal/connectors/`, implementing `connectors.Connector`, with:

- tests against `httptest` servers and recorded fixtures in `testdata/`
  (no live network calls in tests), including `connectortest.Conform`,
- a `docs/connectors/<name>.md` page listing every endpoint called, the
  credentials needed (read-only, least privilege) and the data quality of
  each metric.

## Commits and pull requests

We use [Conventional Commits](https://www.conventionalcommits.org/):
`feat:`, `fix:`, `docs:`, `chore:`, `ci:`, `refactor:`, `test:`. They feed
the release changelog. Keep pull requests small and focused, and make sure
`golangci-lint run`, `go test -race ./...` and `pnpm -C web lint typecheck
test build` pass.
