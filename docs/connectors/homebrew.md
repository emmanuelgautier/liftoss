# Homebrew

Package: `internal/connectors/homebrew`. Host: `formulae.brew.sh`; taps are
read through the GitHub connector (`api.github.com`). No credential.

## Identifiers

| Form | Example | Source |
|---|---|---|
| `name` | `jq`, `firefox` | homebrew-core formula, or homebrew-cask cask (tried in that order) |
| `owner/tap/name` | `acme/tap/widget` | third-party tap: `github.com/<owner>/homebrew-<tap>` |

`homebrew/core/<name>` and `homebrew/cask/<name>` are accepted and stored
as `<name>`.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Formula: version, description, license, install analytics | `GET https://formulae.brew.sh/api/formula/<name>.json` | [API](https://formulae.brew.sh/docs/api/) |
| Cask: version, description, install analytics | `GET https://formulae.brew.sh/api/cask/<name>.json` | same |
| Tap: the formula or cask file | `GET /repos/<owner>/homebrew-<tap>/contents/<path>` on the GitHub API, with `<path>` tried as `Casks/<name>.rb`, `Formula/<name>.rb`, `HomebrewFormula/<name>.rb`, `<name>.rb` | [GitHub](github.md) |
| Tap: when the version changed | `GET /repos/<owner>/homebrew-<tap>/commits?per_page=1&path=<path>` | same |

## Metrics

| Metric | Meaning |
|---|---|
| `installs_30d`, `installs_90d`, `installs_365d` | installs over the last 30/90/365 days, as published by Homebrew's analytics (all variants summed, e.g. `jq` and `jq --HEAD`) |

These are rolling windows computed by Homebrew, not running totals, so no
daily values are derived from them. The 30-day window counts in the
dashboard's "Downloads (30 days)" total; the 365-day window counts in
"installs" (partial, labelled "last 365 days").

**Taps have no analytics.** Homebrew only publishes install analytics for
homebrew-core and homebrew-cask. For a tap, liftoss reads the version,
description, homepage and license literally from the Ruby file (it never
evaluates Ruby: computed values are left empty) and dates the version with
the last commit that changed the file. Its installs show as "n/a" with
that explanation, and its badge shows the version.

Formulae usually have no `version` line; the version is then read from the
`url` (e.g. `…/v1.4.2.tar.gz`). A cask version's build suffix
(`2.0.1,1234`) is dropped.

## Rate limiting

`formulae.brew.sh` is a static site with `ETag`s: client-side limit 2
requests per second. Tap reads count against the GitHub limit.
