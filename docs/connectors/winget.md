# winget

Package: `internal/connectors/winget`. Reads
[`microsoft/winget-pkgs`](https://github.com/microsoft/winget-pkgs)
through the [GitHub connector](github.md) (`api.github.com`). No other
host, no credential.

## Identifiers

The package identifier, `Publisher.Package` (e.g. `Acme.gadget`). Its
manifests live in `manifests/<first letter, lowercase>/<Publisher>/<Package>/<version>/`.
Discovery builds it from GoReleaser's `winget` section
(`package_identifier`, or `publisher` + `name`); GoReleaser's `repository`
there is only the fork pull requests come from.

## Endpoints (GitHub API)

| Purpose | Endpoint |
|---|---|
| Versions | `GET /repos/microsoft/winget-pkgs/contents/manifests/<l>/<Publisher>/<Package>` (version directories; other directories are sub-packages) |
| Metadata | the version's `<id>.locale.en-US.yaml` (or its first locale manifest) |
| When the version was merged | `GET /repos/microsoft/winget-pkgs/commits?per_page=1&path=<version directory>` |

## Metrics

| Metric | Meaning |
|---|---|
| `versions` | versions in the repository |

winget publishes **no download counts**: shown as "n/a" with that
explanation. A package whose pull request was never merged is "not found",
and discovery keeps it as a low-confidence candidate ("not published
yet?").

Three to four GitHub requests per collection.
