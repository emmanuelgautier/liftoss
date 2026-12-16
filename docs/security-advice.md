# Security advice

liftoss checks, for every distribution of a project, whether what is
published can be trusted, and raises an **alert** when something looks like
an account takeover. Everything comes from public data, read with read-only
access; nothing is ever written to a registry.

Checks run in the worker after every collection
(`internal/security`, rules over stored listings) and appear in the
project's **Security** tab, through the API
(`GET /api/v1/projects/{project}/findings?category=security`) and the MCP
`security_findings` tool. Each finding comes with a fix, often a
ready-to-paste snippet (`internal/security/advice`).

**Unknown is not "no".** When a registry does not publish a fact, or a
lookup fails, the fact stays unknown and produces no finding. The Security
tab shows it as "not available" or a dash.

## Rules

| Rule | Checks | Severity |
|---|---|---|
| `provenance/npm-missing` | the latest npm version has no provenance attestation | medium |
| `provenance/pypi-missing` | the latest PyPI version has no PEP 740 attestation | medium |
| `provenance/image-unsigned` | the latest Docker Hub or GHCR image has no cosign signature or sigstore attestation | medium |
| `provenance/release-unattested` | none of the checked assets of the latest GitHub release has an artifact attestation | low (info when the release ships signature files) |
| `provenance/regression` 🔔 | the latest version or image has no provenance while an earlier one had it | high |
| `osv/vulnerable-latest` | OSV lists vulnerabilities affecting the latest version (npm, PyPI, crates.io, Go) | the highest of them |
| `osv/vulnerable-downloads` | share of last week's npm downloads on versions with known vulnerabilities | info < 5 % ≤ low < 20 % ≤ medium < 50 % ≤ high |
| `scorecard/<check>` | an OpenSSF Scorecard check scores below 5/10 | one step below Scorecard's risk level |
| `baseline/security-policy` | no SECURITY.md (root, `.github/` or `docs/`) | low |
| `baseline/private-vulnerability-reporting` | private vulnerability reporting disabled | low |
| `baseline/branch-protection` | the default branch is not protected | low |
| `baseline/codeowners` | no CODEOWNERS file | info |
| `maintainers/added` 🔔 | an account that can publish appeared on npm, PyPI or crates.io | high |
| `publishers/many` | more than 5 accounts can publish a package on npm, PyPI or crates.io (liftoss cannot see whether 2FA is enforced on them) | low |
| `lookalikes/found` | a package with a name close to yours exists on npm or PyPI and is not yours (an MCP project only): medium when it declares no repository, low otherwise. Never an alert | medium |
| `docker/tag-repointed` 🔔 | a Docker Hub release tag now points to a different image | high |

🔔 = alert: shown at the top of the Security tab and sent to the workspace's [notification channels](notifications.md).

The checks that compare states (regression, new maintainer, re-pointed
tag) look at the listings stored in the last 30 days. A finding stays
open while the change is in that window, unless it is dismissed.

Scorecard's `Branch-Protection` and `Security-Policy` checks are not
reported when liftoss knows the corresponding baseline fact, to avoid
duplicates. `Contributors` is never reported: a maintainer cannot fix it.

## Data sources

| Fact | Source |
|---|---|
| npm provenance (20 latest versions), maintainers, downloads per version | [npm connector](connectors/npm.md) |
| PyPI PEP 740 attestations (5 latest versions), roles | [PyPI connector](connectors/pypi.md) |
| Image signatures, tag digests | [Docker Hub](connectors/dockerhub.md) (tags, OCI referrers), [GHCR](connectors/ghcr.md) (signature and referrers tags) |
| SECURITY.md, CODEOWNERS, private vulnerability reporting, branch protection, release attestations | [GitHub connector](connectors/github.md) |
| Known vulnerabilities | [OSV](connectors/osv.md) |
| Look-alike names | the npm and PyPI package pages of up to 40 candidate names ([below](#look-alike-names)) |
| Scorecard | [OpenSSF Scorecard](connectors/scorecard.md) |

Both OSV and Scorecard can be turned off (`collectors.osv.enabled`,
`collectors.scorecard.enabled`); their hosts then leave the outbound
allowlist.

## Look-alike names

For an npm or PyPI package of a project tracked on an MCP registry or
directory, liftoss makes up to 40 names an attacker would register to catch a
mistyped install (a dropped, doubled or swapped letter, another separator, a
look-alike character such as `l`/`1`, a common affix such as `-mcp` or
`-server`) and looks each one up. A name that exists is a finding unless it
declares a repository owned by the project's GitHub owner. The lookup is
weekly (between two lookups the result is kept) and costs up to 40 requests.
A close name is often an unrelated project: the finding asks for a look at its
code and repository, and is dismissed when it is harmless. Turn the check off
with `collectors.agent.enabled: false`.

## Findings lifecycle

Same as listing findings: a finding seen again stays open (a resolved one
reopens), a dismissed one stays dismissed, and one no longer produced is
resolved automatically. The fingerprint ignores the version, so a problem
that persists across releases stays one finding.

## Not covered

- Scanning image contents or end-of-life runtimes.
- Typosquatting beyond npm and PyPI package names, and for projects that are not MCP servers.
- One-click remediation pull requests (would need write access).
- Verifying signatures cryptographically: liftoss checks that a signature
  or attestation exists, not who signed it. Use `cosign verify` or
  `gh attestation verify` for that.
