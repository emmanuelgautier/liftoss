# OSV

Package: `internal/connectors/osv`. Host: `api.osv.dev`. No credential.
Config: `collectors.osv.enabled` (default on).

Not a registry connector: after collecting an npm, PyPI, crates.io or Go
distribution, the worker asks OSV which known vulnerabilities affect the
latest version and, for npm, the versions downloaded last week (the 200
most downloaded). Results feed the
[security advice](../security-advice.md).

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Vulnerability IDs per version (one batch) | `POST https://api.osv.dev/v1/querybatch` | [Query batch](https://google.github.io/osv.dev/post-v1-querybatch/) |
| Details of the latest version's vulnerabilities (up to 25) | `GET https://api.osv.dev/v1/vulns/{id}` | [Get vuln](https://google.github.io/osv.dev/get-v1-vulns/) |

Ecosystem names: `npm`, `PyPI`, `crates.io`, `Go`. Go versions keep their
`v` prefix. Images are not checked (no OSV ecosystem; scanning image
contents is out of scope).

## Severity

The advisory's own rating (`database_specific.severity`, set by GitHub
advisories: `MODERATE` is shown as medium), else the rating of its CVSS
v3 base score (computed from the vector), else `unknown`. An unknown
severity counts as medium for the finding.

## Data and license

OSV data is CC BY 4.0 and the advisories link back to their sources. Only
the package name and version numbers are sent.

## Rate limiting

OSV publishes no hard limit. Client-side limit: 5 requests per second,
burst 10. One collection makes one batch request plus one per
vulnerability of the latest version.
