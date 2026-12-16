# Security policy

## Reporting a vulnerability

**Please do not open a public issue for security problems.**

Report vulnerabilities privately through GitHub's
[private vulnerability reporting](https://github.com/emmanuelgautier/liftoss/security/advisories/new)
("Security" tab → "Report a vulnerability").

Please include:

- the affected version or commit,
- the component (`serve api`, `serve public`, `worker`, CLI, web UI),
- reproduction steps or a proof of concept,
- the impact you expect.

We aim to acknowledge reports within 3 working days and to agree on a
disclosure timeline with you. We credit reporters in the advisory unless you
prefer otherwise.

## Supported versions

liftoss is pre-1.0. Only the latest release receives security fixes.

## Scope

In scope: everything in this repository, including the default
`docker-compose.yml` and the release artifacts (binaries, container images,
signatures, SBOMs).

Particularly interesting areas:

- tenant (workspace) isolation in the API and MCP server,
- the internet-facing `serve public` endpoints (badges, telemetry, redirects):
  open redirects, count inflation, SSRF, cache poisoning,
- credential storage (envelope encryption, secrets in logs or responses),
- the outbound HTTP client allowlist (SSRF protection).

## Verifying releases

Release checksums and container images are signed with cosign keyless
signing (Sigstore). See [docs/verifying-releases.md](docs/verifying-releases.md).
