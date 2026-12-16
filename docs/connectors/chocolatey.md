# Chocolatey

Package: `internal/connectors/chocolatey`. Host: `community.chocolatey.org`.
No credential.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Every version of a package: version, publish date, approval and moderation status, summary, tags, project URL | `GET https://community.chocolatey.org/api/v2/FindPackagesById()?id='<id>'` (Atom/OData; paginated with `next` links, followed on the same host only, at most 10 pages) | [Chocolatey API](https://docs.chocolatey.org/en-us/community-repository/api/) |

## Download counts are not used

**Differs from the plan:** the feed's download counts are wrong. On
2026-11-08, for `widget`:

| Source | Total downloads |
|---|---|
| package page (community.chocolatey.org/packages/widget) | 1,442 |
| feed, `DownloadCount` (package total) | 670 on older versions, 0 on the three newest |
| feed, sum of `VersionDownloadCount` | 703 (the newest version: 4, against 62 on the page) |

The feed also flags four versions as `IsLatestVersion`, and the filtered
`Packages()?$filter=Id eq '…' and IsLatestVersion` query sometimes returns
an empty page. The correct numbers are only on the HTML page, which
liftoss does not scrape (same rule as pkg.go.dev). Downloads therefore
show as "n/a" with an explanation, and nothing is added to "installs".

## What is collected

- `versions`: approved, non-prerelease versions.
- Latest version: the highest approved version (not the feed's
  `IsLatestVersion` flag), dated with its `Published` time.
- Whether the latest version has an icon (`IconUrl`), for the
  [listing rules](../listing-consistency.md).
- Versions awaiting moderation are counted and noted ("2 versions awaiting
  moderation"), which explains a channel that looks behind in release
  propagation.

## Rate limiting

Client-side: 1 request per second, burst 3.
