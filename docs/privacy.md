# Privacy

**This page is not legal advice.** It explains what liftoss does with data
so that people running it can do their own review.

## liftoss's own users

liftoss sends **no telemetry about its own users or operators**: no usage
pings, no update checks, no third-party scripts in the web UI. The only
outbound requests are those the connectors make to registries, listed in
[connectors/](connectors/).

The web UI keeps access tokens in memory only (no cookies, no
localStorage). Logs record method, path, status and duration, never
headers, query strings, bodies or tokens.

## Badges and public pages

Badges and the public project JSON (`serve public`) set no cookies and
record nothing about viewers. The client IP is used in memory as a
rate-limit key and discarded.

## Project telemetry

Telemetry endpoints (README pixel, docs beacon, download redirect) are
**off by default**, on the instance (`public.telemetry.enabled`) and for
every project. When a maintainer turns them on:

- no cookies, no localStorage, no fingerprinting, no cross-site identifier;
- the IP is used only in memory, for an optional country lookup in a local
  database and a daily-rotating salted hash for same-day de-duplication,
  then discarded; it is never logged or stored;
- only **daily aggregated counters** are stored, never raw events, user
  agents or query strings;
- breakdowns (pages, referrers, countries) are hidden below a minimum count;
- `DNT` and `Sec-GPC` are respected: the hit is counted, without referrer,
  country or distinct-visitor hash;
- an MCP server can report the name of the AI client that connected (never
  a version, an address or an identifier), with an opt-out the server must
  honour;
- each project gets a public page (`/t/<id>`) saying what it measures.

Details: [telemetry.md](telemetry.md).

## Points for self-hosters to review

- The **EDPB Guidelines 2/2023** on the technical scope of Art. 5(3) of the
  ePrivacy Directive consider that tracking pixels and URL-based tracking
  fall within Art. 5(3) even without cookies. Consent requirements may
  therefore apply to pixels and beacons, depending on where they are
  embedded.
- The French **CNIL** exemption from consent for audience measurement
  covers measurement by a site publisher, on its own site, for its own use.
  A beacon on a project's own documentation site is the closest case. A
  pixel embedded on pages the project does not control is not covered.
- README views on GitHub arrive through GitHub's image proxy (Camo), which
  hides the reader's IP and user agent from liftoss.
- Data from ecosyste.ms is CC BY-SA 4.0 and is attributed where shown.

Have these points reviewed for your jurisdiction before enabling
telemetry on a public instance.
