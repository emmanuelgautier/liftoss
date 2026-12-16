# npm

Package: `internal/connectors/npm`. Hosts: `registry.npmjs.org`,
`api.npmjs.org`. No credential: everything used is public.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Metadata, versions, maintainers, publish times, attestations presence | `GET https://registry.npmjs.org/{name}` (scoped: `@scope%2Fname`) | [Registry API](https://github.com/npm/registry/blob/main/docs/REGISTRY-API.md) |
| Daily downloads | `GET https://api.npmjs.org/downloads/range/{YYYY-MM-DD}:{YYYY-MM-DD}/{name}` | [Download counts](https://github.com/npm/registry/blob/main/docs/download-counts.md) |
| Downloads per version, last 7 days (security advice) | `GET https://api.npmjs.org/versions/{name}/last-week` | [Download counts](https://github.com/npm/registry/blob/main/docs/download-counts.md#per-version-download-counts) |

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `downloads` | downloads per day, as npm counts them (includes CI and mirrors) | native |
| `versions` | published versions | none |
| `maintainers` | accounts with publish rights | none |

Each collection re-reads the last 30 days (up to yesterday): npm sometimes
fills a day in late, and the native value is overwritten.

For the [security advice](../security-advice.md), the listing records
whether each of the 20 most recent versions has publish attestations
(`dist.attestations` in the packument), the maintainers' names (never their
email addresses) and last week's downloads per version, which the worker
checks against OSV.

## Listing facts

From the packument, for the [listing rules](../listing-consistency.md):
`extra.readme` (the registry kept a README; a package published without one
has a placeholder), and from the latest version `extra.bugs` (the issue
tracker URL, `mailto:` for an email) and `extra.funding` (whether
`funding` is set).

## Backfill

Once per distribution, the worker fetches `worker.backfill_days` of history
(default 365; npm has data since 2015-01-10).

**Limitation:** a range longer than about 18 months is silently
truncated (asking for 2023-01-01 to 2026-11-07 returned 549 days). liftoss
asks for 365-day chunks and only keeps the days inside each requested
chunk. A chunk entirely before the package existed answers 404 and is
skipped. Leading zero days are dropped, so "tracked since" is the first
day with downloads.

## Rate limiting

Client-side: 5 requests per second to the registry, 2 per second to the
downloads API. npm does not document a hard limit for these endpoints.
