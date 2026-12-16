# ecosyste.ms

Package: `internal/connectors/ecosystems`. Host: `packages.ecosyste.ms`
(`collectors.ecosystems.packages_url`). Disabled with
`collectors.ecosystems.enabled: false`.

[ecosyste.ms](https://ecosyste.ms) is an open dataset about open-source
packages. liftoss uses it for numbers registries do not publish, never for
downloads (native registry APIs are the source of truth there).

**License:** ecosyste.ms data is
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). Values from
it are stored with `source = ecosystems`, and every page showing them (the
dashboard, public project JSON, badges docs, the README) carries the
attribution "Dependents data from ecosyste.ms (CC BY-SA 4.0)".

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Dependents of a package | `GET /api/v1/registries/{registry}/packages/{name}` | [API docs](https://packages.ecosyste.ms/docs) |
| Packages published from a repository (discovery) | `GET /api/v1/packages/lookup?repository_url={url}` | same |

Registry names: `npmjs.org`, `pypi.org`, `crates.io`,
`proxy.golang.org`, `hub.docker.com`.

## Metrics

| Metric | Meaning |
|---|---|
| `dependent_packages` | packages on the same registry that depend on it |
| `dependent_repos` | repositories that depend on it |

A `null` from ecosyste.ms is not stored: it stays "n/a", never 0.

**Limitation:** the lookup returns one entry per spelling of a
Go module path (`github.com/acme/widget` and
`github.com/ACME/widget`); liftoss collapses case-only duplicates,
keeping the lowercase one.

## Rate limiting

The anonymous limit is 5000 requests per hour. liftoss defaults to 1000 per
hour (`collectors.ecosystems.requests_per_hour`). The User-Agent is
`collectors.user_agent`; its default names the software, not a person. Set
a contact URL there if you run a large instance.
