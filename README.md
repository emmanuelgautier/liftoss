<div align="center">

# liftoss

**Help your open-source project shine, and help the right people find it.**

Adoption tracking for open-source maintainers. One view across every
registry, a history that never expires, and nothing leaves your server.

[![CI](https://github.com/emmanuelgautier/liftoss/actions/workflows/ci.yml/badge.svg)](https://github.com/emmanuelgautier/liftoss/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/emmanuelgautier/liftoss/badge)](https://scorecard.dev/viewer/?uri=github.com/emmanuelgautier/liftoss)
[![Release](https://img.shields.io/github/v/release/emmanuelgautier/liftoss?sort=semver)](https://github.com/emmanuelgautier/liftoss/releases)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Container](https://img.shields.io/badge/ghcr.io-emmanuelgautier%2Fliftoss-2496ED?logo=docker&logoColor=white)](https://github.com/emmanuelgautier/liftoss/pkgs/container/liftoss)
[![Stars](https://img.shields.io/github/stars/emmanuelgautier/liftoss?style=flat)](https://github.com/emmanuelgautier/liftoss/stargazers)

</div>

---

We love open source. Maintainers give away great work, then fly blind: stars
here, downloads there, half of it forgotten after two weeks. liftoss exists to
change that. It shows you who adopts your project, where, and what to do next
so more people find it.

## Why you'll like it

- **See everything in one place.** GitHub, npm, PyPI, crates.io, Go modules,
  Docker Hub, GHCR, Homebrew, Snapcraft, Chocolatey, NuGet, winget, Scoop and
  the MCP registries, side by side.
- **Keep your history.** Registries forget (GitHub traffic vanishes after 14
  days). liftoss snapshots daily, so your growth story stays yours.
- **Get found.** A ranked checklist of what to fix next: inconsistent
  listings, missing channels, directories worth joining.
- **Show it off.** Privacy-friendly badges and a plain-HTML public page for
  your README, docs or grant application.
- **Stay safe.** Publishing-security advice with ready-to-paste fixes.
- **Stay honest.** Missing data is shown as missing, never invented.
- **Stay yours.** AGPL-3.0, self-hosted, read-only credentials only. No
  hosted service, no tracking of you or your users.

## How it works

```
 GitHub · npm · PyPI · crates.io · Docker · Homebrew · …
                         │  read-only, daily
                         ▼
                 ┌───────────────┐
                 │    worker     │  collects snapshots, runs checks
                 └───────┬───────┘
                         ▼
                 ┌───────────────┐
                 │  PostgreSQL   │  your data, your history
                 └───┬───────┬───┘
                     ▼       ▼
          ┌───────────┐   ┌────────────┐
          │ serve api │   │serve public│
          │ UI · REST │   │ badges ·   │
          │ · MCP     │   │ project    │
          │ (private) │   │ page       │
          └───────────┘   └────────────┘
```

1. **Point it at a repository.** liftoss discovers the matching packages on
   each registry from your manifests, and you verify ownership with a
   `.liftoss.yaml` token or a DNS record.
2. **It collects every day.** Read-only, through a hardened HTTP client, with
   the quality of every number recorded (`complete`, `partial`, `estimated`,
   `unavailable`).
3. **You get answers.** Adoption trends, release propagation across channels,
   listing and security findings, a reach checklist, notifications, CSV/JSON
   export, and a read-only MCP server for your AI tools.
4. **You share what you choose.** Badges and public pages are served by a
   separate, locked-down process that can only see projects you made public.

Dig deeper: [architecture](docs/architecture.md) ·
[adoption index](docs/adoption.md) · [listing consistency](docs/listing-consistency.md) ·
[reach](docs/reach.md) · [security advice](docs/security-advice.md) ·
[telemetry](docs/telemetry.md) · [MCP](docs/mcp.md)

## Try it in two minutes

You need Docker with Compose v2.

```sh
git clone https://github.com/emmanuelgautier/liftoss
cd liftoss
docker compose -f docker-compose.dev.yml --profile oidc up --build
```

Open <http://localhost:8080>, choose to sign in, and enter `admin` with any
password (a throwaway local
[StubIdP](https://github.com/cerberauth/stubidp) provider). More in
[running locally](docs/running-locally.md).

## Deploy it

liftoss is one binary and one container image
(`ghcr.io/emmanuelgautier/liftoss`). In production you run three processes
from the same image and configuration file:

| Process | Role | Exposure |
|---|---|---|
| `liftoss serve api` | web UI, REST API, MCP | internal, authenticated |
| `liftoss serve public` | badges, public pages | internet-facing |
| `liftoss worker` | collectors and scheduled jobs | internal |

With Docker Compose, [`docker-compose.yml`](docker-compose.yml) runs the
published image with PostgreSQL behind a single reverse proxy: set three
variables and put TLS in front. Follow the
[deployment guide](docs/deployment.md).

Without Compose, you need **PostgreSQL 17** and the binary or image:

1. Copy [`config.example.yaml`](config.example.yaml) and fill it in. Every
   key is described in the [configuration reference](docs/configuration.md);
   any key can also be set with `LIFTOSS_*` environment variables.
2. Run `liftoss migrate up`, then create a workspace and an API key with the
   `workspace` and `apikey` commands.
3. Start the three processes.

Sign-in works with API keys or **any OIDC provider** (Keycloak, Zitadel,
Authentik, Auth0, Dex…).

Before you go live, read the [architecture](docs/architecture.md) (trust
zones), [privacy notes](docs/privacy.md), the
[connectors and their permissions](docs/connectors/) and how to
[verify releases](docs/verifying-releases.md).

## Contribute

Contributions are very welcome, whether it's a new registry connector
([guide](docs/connectors/writing-a-connector.md)), a bug report or a doc fix.
See [CONTRIBUTING.md](CONTRIBUTING.md). Found a vulnerability? See
[SECURITY.md](SECURITY.md).

If liftoss helps your project, a ⭐ helps others find it too.

## Data attribution

liftoss can enrich package and repository data with
[ecosyste.ms](https://ecosyste.ms) (dependents counts, normalized metadata,
maintainers), licensed under
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). The web UI
and public pages show this attribution wherever such data is displayed.
Download time series always come from the registries' own APIs.

## License

[GNU Affero General Public License v3.0 only](LICENSE).
