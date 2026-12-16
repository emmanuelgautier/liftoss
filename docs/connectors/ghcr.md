# GitHub Container Registry (GHCR)

Package: `internal/connectors/ghcr`. Hosts: `ghcr.io`, and
`pkg-containers.githubusercontent.com` (where GHCR redirects blob
downloads). No credential: public images are read with anonymous pull
tokens.

## Endpoints

GHCR implements the [OCI distribution API](https://github.com/opencontainers/distribution-spec/blob/main/spec.md).

| Purpose | Endpoint |
|---|---|
| Anonymous pull token | `GET https://ghcr.io/token?service=ghcr.io&scope=repository:<owner>/<image>:pull` |
| Tags | `GET https://ghcr.io/v2/<owner>/<image>/tags/list?n=1000` (paginated with `last` and the `Link` header) |
| Latest image index or manifest, and its digest | `GET https://ghcr.io/v2/<owner>/<image>/manifests/<tag>` (`Docker-Content-Digest` header) |
| Build time of the latest image | `GET https://ghcr.io/v2/<owner>/<image>/blobs/<config digest>`, redirected to `pkg-containers.githubusercontent.com` (the bearer token is not forwarded there) |

One collection makes five requests: token, tags, index, platform manifest,
config.

## No download counts

GitHub shows a download count on a package's page, but **no API exposes
it**: neither the OCI API nor the REST packages API. The dashboard shows
GHCR pulls as "n/a" with that explanation, and the badge for GHCR shows
the latest version instead.

## Metrics and listing

| Field | Meaning |
|---|---|
| `versions` | tags, excluding signature, attestation and referrers tags (`sha256-…`) |
| latest version | highest `major.minor.patch` tag; floating tags (`latest`, `v1`, `1.2`) ignored |
| latest version time | `created` of the image config (first non-attestation platform) |
| description, source, license | OCI labels `org.opencontainers.image.description`, `.source`, `.licenses`, when set |

For the [security advice](../security-advice.md) the listing also records
(`security.latest_signed` is true when either tag exists; GHCR has no OCI
referrers API, so the fallback tag is where referrers live):

- `cosign_signature_tags`: number of `sha256-<digest>.sig` tags (legacy cosign signatures);
- `latest_digest`: digest of the latest tag;
- `latest_cosign_sig_tag` / `latest_referrers_tag`: whether that digest has
  a `.sig` tag, or an OCI referrers fallback tag (`sha256-<digest>`), where
  newer cosign and BuildKit store signatures and attestations.

A private or missing image answers 401/403/404 to anonymous pulls; all
three are reported as "not found".

## Rate limiting

Client-side: 2 requests per second per host.
