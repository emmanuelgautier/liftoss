# NuGet

Package: `internal/connectors/nuget`. Hosts: `azuresearch-usnc.nuget.org`
(search) and `api.nuget.org` (registration). No credential.

The identifier is the package id (`Acme.Widget`). Ids are case-insensitive, so
liftoss keeps them lower-cased.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| All-time downloads, versions, description, tags, project URL, owners, reserved-prefix flag | `GET https://azuresearch-usnc.nuget.org/query?q=packageid:<id>&prerelease=true&semVerLevel=2.0.0&take=1` | [Search](https://learn.microsoft.com/nuget/api/search-query-service-resource) |
| Publication date and license of each version (the last page: the 64 highest versions) | `GET https://api.nuget.org/v3/registration5-gz-semver2/<lower-id>/index.json`, then the page's path when the index does not inline it | [Package metadata](https://learn.microsoft.com/nuget/api/registration-base-url-resource) |

The endpoints come from the [service index](https://api.nuget.org/v3/index.json).
They are written in the connector rather than discovered on every collection;
if nuget.org moves them, the connector is the one place to change. A page URL
found in a response is never followed as is: only its path is used, on the
registration host.

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `downloads_total` | all-time downloads of every version, as published | derived from the difference between snapshots |
| `versions` | versions in the search index (listed ones) | none |

nuget.org publishes **no per-day downloads** and no per-day history, so the
daily values start with the first collection and are the difference between
two daily snapshots of the all-time total. A difference that spans several
days (a missed collection) lands on the later day as `partial`, and a total
that went down is stored as 0 and `estimated`. The total itself is refreshed
by nuget.org with some delay, so single days can be lumpy: read the trend,
not one day. All-time downloads count in the cross-registry "installs" total.

## Listing

Name, description, tags (as keywords), project URL (as homepage), license
(the SPDX expression of the latest version) and the latest version are
compared with the other registries. The latest version is the highest
**listed, stable** version: the search's own "latest" can be a prerelease.
`extra.verified` says whether the id sits under a reserved prefix, and
`extra.icon` whether the package has an icon.

nuget.org does not say which repository a package was built from in these
responses, so `repository_url` is empty (the `repository` element of the
`.nuspec` is not read).

## Security

The package's owners (accounts that can publish) are read from the search
result for the publisher-accounts rule: more than five accounts raises
`publishers/many`, and a new owner raises an alert.

## What nuget.org does not publish

- Downloads per day, per country or per client.
- The date a version was last downloaded.
- Unlisted versions in the search index: they are not counted in `versions`.

## Rate limits

nuget.org documents no limit for these read endpoints. The client keeps to 2
requests per second on the search host and 5 on `api.nuget.org`; a collection
makes two or three requests.
