# Go modules

Package: `internal/connectors/gomod`. Host: `proxy.golang.org`. No
credential.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| All versions | `GET https://proxy.golang.org/{module}/@v/list` | [GOPROXY protocol](https://go.dev/ref/mod#goproxy-protocol) |
| Latest version and its time | `GET https://proxy.golang.org/{module}/@latest` | same |
| Module zip of the latest version (root package doc comment, license file) | `GET https://proxy.golang.org/{module}/@v/{version}.zip` | same |

Module paths are case-encoded for the proxy: each uppercase letter becomes
`!` plus the lowercase letter (`BurntSushi` → `!burnt!sushi`).

## No download counts

The Go ecosystem publishes **no download counts**. The module proxy does
not expose them, and pkg.go.dev has no API (liftoss never scrapes it). The
dashboard shows Go downloads as "n/a" with that explanation, and totals
and badges leave Go out of "installs".

Adoption signals for a Go project come from elsewhere:

- GitHub stars and release asset downloads (binaries);
- ecosyste.ms dependents (packages and repositories that import the module);
- Docker pulls when the project ships an image.

## Metrics

| Metric | Meaning |
|---|---|
| `versions` | versions listed by the proxy |
| `dependent_packages`, `dependent_repos` | from ecosyste.ms (see [ecosystems.md](ecosystems.md)) |

## Listing facts

Go has no listing metadata, but pkg.go.dev shows two things the module
controls; liftoss reads them from the module zip (never from pkg.go.dev):

- `extra.root_package`, `extra.doc_comment`, `extra.synopsis`: whether the
  module root holds a package, whether it has a doc comment, and the
  comment's first sentence (pkg.go.dev's synopsis);
- `extra.license_file`: a license file at the module root (pkg.go.dev hides
  the documentation of modules without a redistributable license).

The zip is bounded by `collectors.max_response_bytes` (16 MiB by default).
When it cannot be read, the facts are left out (unknown) and a note says
so; the collection does not fail.

## Rate limiting

Client-side: 5 requests per second. The proxy is a CDN and sends `ETag`.
