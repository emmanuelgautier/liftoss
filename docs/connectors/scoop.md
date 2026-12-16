# Scoop

Package: `internal/connectors/scoop`. Reads bucket repositories through
the [GitHub connector](github.md) (`api.github.com`). No other host, no
credential.

## Identifiers

| Form | Example | Where |
|---|---|---|
| `app` | `jq` | the official buckets, in order: `ScoopInstaller/Main`, `ScoopInstaller/Extras` |
| `owner/repo/app` | `acme/scoop-bucket/widget` | any bucket repository on GitHub |

The manifest is `bucket/<app>.json`, or `<app>.json` at the repository
root. Discovery builds `owner/repo/app` from GoReleaser's `scoops`
section.

## Endpoints (GitHub API)

| Purpose | Endpoint |
|---|---|
| Manifest: version, description, homepage, license | `GET /repos/<owner>/<repo>/contents/<path>` |
| When the version changed | `GET /repos/<owner>/<repo>/commits?per_page=1&path=<path>` |

Scoop publishes **no download counts**: shown as "n/a" with that
explanation.
