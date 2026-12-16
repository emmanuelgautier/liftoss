# GitHub

Package: `internal/connectors/github`. Host: `api.github.com` (or
`collectors.github.api_url` for GitHub Enterprise Server).

GitHub is the anchor of every project: its distribution is created with the
project and cannot be removed (only disabled).

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Stars, forks, watchers, open issues, description, topics, homepage, license, default branch | `GET /repos/{owner}/{repo}` | [Repositories](https://docs.github.com/en/rest/repos/repos#get-a-repository) |
| Releases and asset download counts | `GET /repos/{owner}/{repo}/releases?per_page=100&page=N` (up to 5 pages) | [Releases](https://docs.github.com/en/rest/releases/releases#list-releases) |
| Traffic: views and unique visitors (14 days) | `GET /repos/{owner}/{repo}/traffic/views` | [Traffic](https://docs.github.com/en/rest/metrics/traffic#get-page-views) |
| Traffic: clones and unique cloners (14 days) | `GET /repos/{owner}/{repo}/traffic/clones` | [Traffic](https://docs.github.com/en/rest/metrics/traffic#get-repository-clones) |
| Discovery and verification: read a file | `GET /repos/{owner}/{repo}/contents/{path}` with `Accept: application/vnd.github.raw+json` | [Contents](https://docs.github.com/en/rest/repos/contents#get-repository-content) |
| Discovery: list a directory; SECURITY.md and CODEOWNERS (root, `.github/`, `docs/`) | `GET /repos/{owner}/{repo}/contents/{path}` | same |
| AI-agent checks: the repository's file list | `GET /repos/{owner}/{repo}/git/trees/HEAD?recursive=1` | [Trees](https://docs.github.com/en/rest/git/trees#get-a-tree) |
| AI-agent checks: usage in repositories (needs `collectors.github.token`, no scope; 10 searches a minute, so spaced 6.5 s apart) | `GET /search/code?q=…&per_page=100` | [Search code](https://docs.github.com/en/rest/search/search#search-code) |
| Private vulnerability reporting enabled | `GET /repos/{owner}/{repo}/private-vulnerability-reporting` | [Repositories](https://docs.github.com/en/rest/repos/repos#check-if-private-vulnerability-reporting-is-enabled-for-a-repository) |
| Default branch protected | `GET /repos/{owner}/{repo}/branches/{branch}` (`protected`) | [Branches](https://docs.github.com/en/rest/branches/branches#get-a-branch) |
| Artifact attestations of the latest release's assets (up to 5, by digest, checksum files first) | `GET /repos/{owner}/{repo}/attestations/{digest}?per_page=1` | [Attestations](https://docs.github.com/en/rest/repos/repos#list-attestations) |
| Social preview image set, funding links (only with a token: GraphQL refuses anonymous calls) | `POST /graphql` (`/api/graphql` on GitHub Enterprise Server): `repository { usesCustomOpenGraphImage fundingLinks { url } }` | [GraphQL Repository](https://docs.github.com/en/graphql/reference/objects#repository) |

Requests send `X-GitHub-Api-Version: 2022-11-28`.

The security lookups ([security advice](../security-advice.md)) and the
GraphQL query (`extra.custom_social_preview`, `extra.funding_links`, for the
[listing rules](../listing-consistency.md)) need no permission: they read
public data. Each failed lookup leaves its fact
unknown instead of failing the collection.

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `stars` | stargazers | `stars_delta`, derived from daily snapshots |
| `forks`, `watchers`, `open_issues` | as reported | none |
| `downloads_total` | sum of `download_count` over every asset of every published release | `downloads`, derived from daily snapshots |
| `versions` | published (non-draft) releases | none |
| `views`, `unique_visitors`, `clones`, `unique_cloners` | **owner only** traffic | native, from the traffic API |

`watchers` is `subscribers_count`: the API's `watchers_count` is a legacy
alias of the star count.

Release asset downloads count binaries downloaded from GitHub releases
(and are shown as "installs" in totals and badges). If a project has more
than 500 releases, only the 500 most recent are counted and the value is
marked `partial`.

Traffic days come back as UTC timestamps. The current day is still in
progress, so it is marked `partial` and overwritten by the next collection.
GitHub only keeps 14 days of traffic: liftoss's daily collection is what
keeps the history.

## Permissions

- **No token:** public data works, at GitHub's anonymous limit of 60
  requests per hour per IP. Fine for a handful of projects.
- **Instance token** (`collectors.github.token`): a
  [fine-grained personal access token](https://docs.github.com/en/authenticated/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)
  with **no permissions** and "Public repositories (read-only)" access.
  It only raises the rate limit to 5000 requests per hour.
- **Owner token for traffic** (a `github_token` credential attached to the
  project's GitHub distribution in **Settings → Owner credentials**, owner
  role in liftoss; the page links to GitHub's token form pre-filled with
  this permission and the expiry): a fine-grained token
  limited to the one repository with **Administration: Read-only**
  (GitHub requires it for the traffic API) and **Metadata: Read-only**
  (always included). No write permission of any kind. Traffic is only
  collected once the project's ownership is verified. If the token lacks the
  permission, the collection continues and the dashboard notes "traffic
  unavailable".

liftoss never asks for `repo`, `write:*`, `admin:*` or any classic OAuth
scope.

## Rate limiting

Client-side: 1 request per second, burst 10. A 403/429 with `Retry-After`
is retried after the indicated delay (up to 2 minutes), otherwise the job
backs off.

## Verified behaviour (2026-11-07)

- Without a token the limit is 60/hour; traffic answers 401.
- `ETag` is returned on repository and release lists; a `304` does not
  count against the rate limit.
