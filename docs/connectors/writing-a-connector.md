# Writing a connector

A connector reads one registry. Adding one is a pull request to this
repository: connectors are reviewed like core code because each sits behind
the outbound allowlist and handles untrusted responses. Out-of-tree plugins
(Go plugins, WASM) are not planned for that reason.

Read [the connector index](README.md) first for what already exists, and look
at a small connector next to yours: [`scoop`](scoop.md) (metadata and versions
through the GitHub connector), [`crates`](crates.md) (a JSON API with
downloads) or [`npm`](npm.md) (daily history and backfill).

## The contract

```go
type Connector interface {
    Registry() Registry
    Capabilities() Capabilities
    Collect(ctx context.Context, t Target, cred *Credential) (Result, error)
}

// Only when the source publishes daily history older than today.
type Backfiller interface {
    Backfill(ctx context.Context, t Target, from, to time.Time) (map[string][]storage.DailyPoint, error)
}
```

`Collect` returns a `Result`: `Snapshots` (point-in-time values),
`Daily` (values the registry itself publishes per day), a normalized
`Listing`, `Releases` and `Notes`. The rules below are checked by
`connectortest.Conform`; the first two are the ones that matter most.

1. **Never invent a number.** A value the registry does not publish is
   missing (a `Note` saying why, or a snapshot with quality `unavailable`),
   never `0`. A registry with no download count says so in a note: the UI
   shows "n/a" with that sentence.
2. **Say how much a number can be trusted.** Every value has a quality:
   `complete` (the registry published exactly this), `partial` (it covers less
   than its label says), `estimated` (liftoss adjusted it) or `unavailable`.
   See [data quality](README.md#data-quality).
3. **Native beats derived.** If the registry publishes a value per day, return
   it in `Daily`. If it publishes a running total, return it as the
   `downloads_total` snapshot: liftoss derives the daily values from the
   difference between snapshots.
4. **`Capabilities` tells the truth.** `Downloads`, `DailyDownloads`,
   `Stars`, `Metadata`, `Versions`, `Backfill` (implement `Backfiller`) and
   `OwnerOnly` must match what `Collect` returns.
5. **Metric names are canonical.** Use the constants in `internal/metric`;
   add a new one there (with its meaning) rather than a string in the
   connector.
6. **Errors have meaning.** A package the registry does not have is
   `connectors.ErrNotFound` (use `connectors.GetJSON`, which maps 404 and 410).
   An identifier that is not valid for the registry is
   `connectors.ErrInvalidIdentifier`, returned **before** any request.
7. **Read-only and least privilege.** Never ask for, accept or use a write or
   publish permission. If an owner-only metric needs a credential, document
   the exact permission; the connector only receives it for a verified
   project and must never echo it in a note, a listing or an error.
8. **Only `httpx`.** Every request goes through the shared
   `*httpx.Client` passed to `New`. Export `Hosts()` with exactly the hosts you
   need; never widen the allowlist beyond them. A connector that only reads
   files from GitHub (winget, Scoop) uses the GitHub client and adds no host.
9. **Respect the registry.** Set the per-host limit in
   `internal/connectors/all` below the registry's documented or observed limit
   (crates.io, for example, asks for at most one request per second). Do not
   scrape a site that has no API.

## Checklist

1. **Package** `internal/connectors/<name>`: a `Client`, `New(...)`, `Hosts()`,
   `Registry()`, `Capabilities()` and `Collect`. Start with a header comment
   that names the page in `docs/connectors/`. Begin the file with
   `// SPDX-License-Identifier: AGPL-3.0-only`.
2. **Identifier rule** in `connectors.NormalizeIdentifier` (a regular expression
   and its canonical form) and the registry page in `connectors.PackageURL`;
   add the constant and put it in `connectors.Supported()`.
3. **Database**: a migration that extends the `distributions.registry` CHECK
   (see `0014_mcp_directories.up.sql`), with its `.down.sql`.
4. **Contracts**: the `Registry` enum in `openapi/openapi.yaml` (then
   `pnpm -C web gen:api`) and the registry enum in
   `schema/liftoss/v1.schema.json`; the display label in
   `web/src/lib/format.ts` and `labels` in
   `internal/connectors/connector.go`; the registry list in the message of
   `internal/api/projects.go`.
5. **Registration** in `internal/connectors/all`: the field in `Set`, its
   `Hosts()` in `New`, the per-host limit and the case in `Get`.
6. **Tests** (no live network, ever): serve recorded responses from
   `testdata/` with `connectortest.New`, then run the contract checks:

   ```go
   func TestConformance(t *testing.T) {
       srv, hc := connectortest.New(t, map[string]connectortest.Route{
           "/api/v1/things/widget": {File: "testdata/widget.json"},
       })
       c := New(hc, srv.URL)
       connectortest.Conform(t, c, connectors.Target{Identifier: "widget"})
       connectortest.ConformErrors(t, c, "no-such-thing", "../etc")
       // For a connector that takes a credential:
       // connectortest.ConformCredential(t, c, target, "my_credential_kind")
   }
   ```

   Also assert the values you care about (a recorded response is the spec),
   and the case that matters most for a registry: what happens when the
   number is missing.
7. **Page** `docs/connectors/<name>.md`: the identifier forms, every endpoint
   called with its purpose, the credential and its exact permission (if
   any), rate limits, what each number means and its quality, and what the
   registry does not publish. Add a row to the table in [README.md](README.md).
8. **Discovery** (optional): if repositories show signs of the registry
   (a manifest, a release-tool section), teach `internal/discover` to
   propose it, with `supported: true`.

`go test ./internal/connectors/all/` fails with the registry and the place
when step 2, 3 or 4 is incomplete (the database check runs with
`LIFTOSS_TEST_DSN`).

## Before you open the pull request

```sh
golangci-lint run
go test -race ./...
LIFTOSS_TEST_DSN=… go test -race ./...   # see CONTRIBUTING.md for a throwaway Postgres
pnpm -C web typecheck lint test
```

and use Conventional Commits (`feat: <name> connector`).
