# Privacy-friendly telemetry

liftoss can count how often a project's README is viewed, how often its
documentation pages are read and how often its binaries or install script
are downloaded, **without tracking people**. It is off by default, on the
instance and on every project. Legal points to review before turning it
on: [privacy.md](privacy.md).

## Turning it on

1. The operator enables the endpoints on `serve public`:
   `public.telemetry.enabled: true` (or `LIFTOSS_PUBLIC__TELEMETRY__ENABLED=true`;
   with Docker Compose, `LIFTOSS_TELEMETRY=true docker compose -f docker-compose.dev.yml up`).
2. A project owner turns telemetry on in the project's **Telemetry** tab.
   The project gets a random public telemetry ID (not its slug): every URL
   below contains it. **New telemetry ID** replaces it; URLs with the old ID
   then stop counting and redirecting.
3. The owner pastes the snippets from the tab where they want to count.

Turning telemetry off stops counting within a minute; the snippets keep
answering (an invisible image, an empty response, a redirect) so nothing
breaks on pages that still embed them.

## Endpoints (`serve public`)

| Endpoint | Snippet | Counted as |
|---|---|---|
| `GET /p/<id>.svg` | `![](…/p/<id>.svg)` in README.md: an invisible 1×1 image | `pixel` |
| `GET /p/<id>.svg?style=badge` | a visible "views" badge with the all-time total | `pixel` |
| `POST /b/<id>` | a `<script>` calling `navigator.sendBeacon` with `{"p": path, "r": referrer host}` (≤ 1 KiB) | `beacon` |
| `GET /b/<id>.gif` | the `<noscript>` fallback image; the path comes from the `Referer` header | `beacon` |
| `POST /m/<id>` | called by the project's MCP server with `{"c": <clientInfo.name>, "p": <protocol version>}` (≤ 1 KiB) | `client` |
| `GET /r/<id>/<tag>/<file>` | download link, 302 to `https://github.com/<owner>/<repo>/releases/download/<tag>/<file>` (`latest` → `releases/latest/download/<file>`) | `redirect` |
| `GET /r/<id>/<name>` | named link (e.g. `install.sh`), 302 to the https URL the owner set | `redirect` |
| `GET /t/<id>` | public page "what this project measures", linked from the pixel's `<title>` and from the badge | not counted |

Download redirects need verified ownership. The target is either built
from the repository and a tag and file name that must match strict
patterns, or looked up in the project's named links: a request can never
choose where it is redirected.

Every telemetry response is `Cache-Control: no-cache, no-store,
must-revalidate` without an `ETag`, so each view reaches the server. Badges
(`/badge/…`) are a different endpoint, cached and never counted.

## What is stored

Only daily counters in `telemetry_daily`: per project, kind and UTC day, a
total plus these dimensions:

| Dimension | Kinds | Notes |
|---|---|---|
| `unique` | all | distinct visitors of the day (see below) |
| `source` | pixel | `github_readme` for hits from GitHub's image proxy |
| `path` | beacon | page path, without query string or fragment, at most 200 characters |
| `referrer_host` | beacon | host name only; navigation within the docs site is not a referrer |
| `asset`, `version` | redirect | file or link name; tag (or `latest`) |
| `client`, `protocol` | client | the AI client's name (`claude-code`, `cursor`…) and the MCP protocol version (a date) |
| `country` | pixel, beacon, redirect | ISO country code, only with a GeoIP database configured |

Never stored: IP addresses, user agents, cookies, query strings, raw
events. At most 500 distinct values per dimension, project, kind and day
are kept (later ones count as `other`), so forged paths or referrers cannot
grow the table without bound.

### Distinct visitors

A visitor is de-duplicated within a UTC day with
`HMAC-SHA256(daily salt, kind ‖ telemetry ID ‖ IP ‖ user agent)`, kept in
memory only. The salt is random, never written anywhere and replaced at
midnight UTC, so the same person cannot be recognized across days, and the
set is empty after a restart (a restart in the middle of a day can count a
visitor twice). The UI shows the sum of daily distinct visitors, not a
number of people.

### Who is not counted, or counted less

- Bots, crawlers, link checkers and monitoring tools (by user agent), and
  requests without a user agent. `curl` and `wget` are counted: they are how
  install scripts and binaries are downloaded.
- `HEAD` requests.
- `DNT: 1` or `Sec-GPC: 1`: the hit counts in the total and in content
  dimensions (path, asset, version), with no referrer, no country and no
  distinct-visitor count.
- GitHub's image proxy (Camo) fetches README images for every reader: its
  IP and user agent are GitHub's. Those hits count in the total and as
  `source=github_readme`, without country or distinct visitors, and the UI
  marks README views as `estimated`. Camo honors `no-store` loosely, so the
  counts are approximate.
- Past `public.telemetry.rate_limit` (per client IP and project; 20 times
  more for Camo), requests are still served but not counted.

## Display

- Breakdown values below `public.telemetry.min_breakdown_count` (default 10)
  hits on a day are merged into "other", never shown.
- A day above 10× the median of the previous 28 days with data (at least 7
  of them, and at least 50 hits) is flagged as a possible inflation:
  quality `estimated` with a warning. Nothing is dropped.
- Today's numbers are `partial`; counters reach the database every
  `public.telemetry.flush_interval` (default 1 minute).
- The same summary is available from `GET /api/v1/projects/<slug>/telemetry`
  and from the MCP tool `telemetry_summary`.

## AI clients of an MCP server (opt-in)

A project's MCP server can tell liftoss which AI clients connect to it:
Claude Code, Cursor, VS Code, Codex… The Telemetry tab gives a TypeScript and
a Python snippet for the server's `initialize` handler. It posts the client's
`clientInfo.name` and the protocol version to `POST /m/<id>`, and the tab
shows a daily count per client.

The same rules as the rest of this page apply (off on the instance and the
project by default, daily counters only, breakdowns hidden below
`public.telemetry.min_breakdown_count`), with these specifics:

- the caller is a server, often running on a user's machine: the address is
  only a rate-limit key in memory. It is not hashed, no distinct-visitor count
  is made and there is no country for this kind;
- the client's **version is not read**: a name is shared by every user of a
  client, a version string can single out a build;
- a name is reduced to a lowercase token of at most 40 characters; a protocol
  that is not a date is dropped; at most 500 distinct names a day are kept,
  the rest count as `other`;
- a request with `DNT: 1` or `Sec-GPC: 1` is counted in the total only;
- the snippets skip the call when `DO_NOT_TRACK=1` or `MCP_TELEMETRY=off` is
  set. **Tell the users of your server it reports the client's name, and
  keep that opt-out.** Whether this needs their consent depends on where they
  are: see [privacy.md](privacy.md).

## Countries (optional)

Set `public.telemetry.geoip_db` to a local MaxMind DB country file, for
example DB-IP Lite Country (CC BY 4.0, monthly updates,
<https://db-ip.com/db/download/ip-to-country-lite>) or MaxMind GeoLite2
Country. liftoss never calls a lookup service. DB-IP's license requires
attribution: `public.telemetry.geoip_attribution` is shown on the policy
page and in the UI; adapt it to the database you use. The file is read at
startup: restart `serve public` after replacing it.

## Behind a reverse proxy

Set `public.trusted_proxies` to the proxy's CIDRs, otherwise every hit
comes from the proxy's address: rate limits then apply to everyone at once
and distinct visitors collapse to one per user agent.

## Content Security Policy of a docs site

Allow the public server in `connect-src` (beacon) and `img-src` (no-JS
fallback), e.g. `connect-src https://badges.example.com; img-src https://badges.example.com`.
