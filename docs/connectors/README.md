# Connectors

One page per source: the exact endpoints liftoss calls, the permissions it
needs (never write or publish permissions), rate limits, and what each
number means.

| Registry | Page | Downloads | Daily values | Needs a credential |
|---|---|---|---|---|
| GitHub | [github.md](github.md) | release asset downloads (cumulative) | derived from snapshots; traffic is native | no (optional token raises the rate limit; traffic needs an owner token) |
| npm | [npm.md](npm.md) | yes | native, backfilled | no |
| PyPI | [pypi.md](pypi.md) | yes (pypistats.org) | native, last ~180 days | no |
| crates.io | [crates.md](crates.md) | yes (all-time total) | native, last 90 days | no |
| Docker Hub | [dockerhub.md](dockerhub.md) | pulls (cumulative) | derived from snapshots | no |
| GHCR | [ghcr.md](ghcr.md) | **not exposed by any API** | none | no |
| Go modules | [go.md](go.md) | **none exist** | none | no |
| Homebrew | [homebrew.md](homebrew.md) | installs over 30/90/365 days (homebrew-core only; taps have none) | none (rolling windows) | no |
| Snapcraft | [snapcraft.md](snapcraft.md) | publisher only: daily installed base | native (owner only) | for install metrics: a Snapcraft login limited to `package_metrics` |
| Chocolatey | [chocolatey.md](chocolatey.md) | **API counts are wrong, not used** | none | no |
| NuGet | [nuget.md](nuget.md) | yes (all-time total) | derived from snapshots | no |
| winget | [winget.md](winget.md) | none exist | none | no |
| Scoop | [scoop.md](scoop.md) | none exist | none | no |
| MCP Registry, GitHub MCP Registry | [mcp.md](mcp.md) | none exist | none | no |
| Smithery | [mcp-directories.md](mcp-directories.md) | its own use count (not downloads) | none | no |
| AI-agent checks | [agent.md](agent.md) | repositories referencing the project (estimated) | none | no (a GitHub token enables the code search) |
| ecosyste.ms | [ecosystems.md](ecosystems.md) | not used for downloads | n/a | no |

All requests go through `internal/httpx`: the outbound allowlist is exactly
the hosts listed on these pages (plus `collectors.extra_allowed_hosts`),
resolved addresses must be public, responses are capped at
`collectors.max_response_bytes`, each host has its own rate limit, and
`ETag`/`Last-Modified` are sent back when a server provided them.

## The "installs" total

The cross-registry "installs" number (overview, combined badge) adds, for
each enabled channel:

- GitHub: release asset downloads (all-time running total);
- Docker Hub: pulls (all-time running total);
- npm and PyPI: the sum of stored daily downloads (partial: since the first
  tracked or backfilled day, which the note states);
- crates.io and NuGet: downloads (all-time total);
- Homebrew (homebrew-core only): installs over the last 365 days (partial,
  labelled as such: Homebrew publishes no all-time count).

Running totals count as soon as the first snapshot exists, even before
any daily value can be derived (decided 2026-11-08). Go, GHCR, Homebrew
taps, Snapcraft, Chocolatey, winget and Scoop contribute nothing: there is
no count to add (or, for Chocolatey, none that can be trusted).

## Data quality

Every stored value has a quality:

- `complete`: the source published this exact number.
- `partial`: the value covers less than its label says (a day still in
  progress, a delta spanning several missed days, only the most recent 500
  GitHub releases counted).
- `estimated`: liftoss had to adjust (a cumulative counter went down, so the
  day is stored as 0).
- `unavailable`: there is no number. Shown as "n/a", never as 0.

## Adding a connector

See [writing a connector](writing-a-connector.md): the contract, the checklist
of every place a registry is named, and the conformance tests
(`connectortest.Conform`) that check a connector against it.
