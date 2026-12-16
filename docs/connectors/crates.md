# crates.io

Package: `internal/connectors/crates`. Host: `crates.io`. No credential.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Total downloads, versions (with dates, licenses, yanked), description, keywords, links | `GET https://crates.io/api/v1/crates/<name>` | [crates.io API](https://crates.io/data-access) |
| Daily downloads, last 90 days | `GET https://crates.io/api/v1/crates/<name>/downloads` | same |
| Accounts and teams that can publish (logins only), for the security rules | `GET https://crates.io/api/v1/crates/<name>/owners` | same |

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `downloads_total` | all-time downloads, as published | none (the daily values are native) |
| `downloads` | per day: the sum over versions in `version_downloads` plus `meta.extra_downloads` (older versions crates.io groups together) | native, last 90 days, backfilled |
| `versions` | published, non-yanked versions | none |
| `dependent_packages`, `dependent_repos` | from [ecosyste.ms](ecosystems.md) | none |

The current UTC day is still being counted and is marked `partial`; the
next collection overwrites it. crates.io keeps 90 days of daily data, so
the backfill covers those 90 days.

All-time downloads count in the cross-registry "installs" total.

## Crawler policy

crates.io requires at most **1 request per second** and a User-Agent that
identifies the client, ideally with contact information. The client-side
limit is 1 request per second with no burst, and the default
`collectors.user_agent` (`liftoss (+https://github.com/emmanuelgautier/liftoss)`)
matches the policy's recommended form. Operators of large instances should
set their own contact URL.
