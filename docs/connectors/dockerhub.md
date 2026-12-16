# Docker Hub

Package: `internal/connectors/dockerhub`. Hosts: `hub.docker.com`, and
`registry-1.docker.io` with `auth.docker.io` for signature and label
lookups; image config blobs redirect to Docker's CDN
(`production.cloudfront.docker.com` or `production.cloudflare.docker.com`).
No credential (anonymous pull tokens only).

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Pull count, star count, short and full description, last update | `GET https://hub.docker.com/v2/namespaces/{namespace}/repositories/{repository}` | [Docker Hub API](https://docs.docker.com/reference/api/hub/latest/) |
| Tags (latest release tag, push times, digests, cosign signature tags) | `GET https://hub.docker.com/v2/namespaces/{namespace}/repositories/{repository}/tags?page_size=100&ordering=last_updated` | same |
| Anonymous pull token | `GET https://auth.docker.io/token?service=registry.docker.io&scope=repository:{repo}:pull` | [Token auth](https://distribution.github.io/distribution/spec/auth/token/) |
| Signatures and attestations stored as OCI referrers (when the latest digest has no `.sig` tag) | `GET https://registry-1.docker.io/v2/{repo}/referrers/{digest}` | [OCI distribution spec](https://github.com/opencontainers/distribution-spec/blob/main/spec.md#listing-referrers) |
| OCI labels of the latest release image: its manifest (the first real platform's for a multi-platform index) and image config | `GET https://registry-1.docker.io/v2/{repo}/manifests/{digest}`, `GET …/blobs/{config digest}` | [OCI image spec](https://github.com/opencontainers/image-spec/blob/main/annotations.md) |

Official images use the `library` namespace (`postgres` → `library/postgres`).

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `downloads_total` | `pull_count`: cumulative pulls since the repository was created | `downloads`, derived |
| `stars` | Docker Hub stars | none |
| `versions` | number of tags | none |

Docker Hub only publishes the cumulative pull count, so daily pulls are the
difference between the last snapshots of two consecutive UTC days. The
first day of tracking has no daily value. A gap of several days lands on
the later day as `partial`; a decrease (Docker Hub has corrected counts
before) is stored as 0 and `estimated`.

The latest version is the highest `major.minor.patch` tag among the 100
most recently pushed; floating tags (`latest`, `v1`, `1.2`) are ignored.
Tags named `sha256-<digest>.sig` are legacy cosign signatures. The latest
release tag's image counts as signed when it has such a tag, or when the
registry's referrers API lists a sigstore bundle, cosign signature or
in-toto attestation for its digest (where cosign 3 and BuildKit store
them). A failed lookup leaves the answer unknown. The digests of the 20
most recent release tags are kept to notice a tag re-pointed to another
image ([security advice](../security-advice.md)).

The short description is limited to 100 characters by Docker Hub; a longer
one is noted.

The latest release image's `org.opencontainers.image.source`, `.description`
and `.licenses` labels are kept in `extra.oci_labels` (empty strings when
unset; no key when the image could not be read). The source and license
labels also fill the listing's repository and license, which the listing
rules compare with the project ([listing consistency](../listing-consistency.md)).

## Rate limiting

**Limitation:** the Hub API allows about 180 anonymous
requests per hour. Client-side limit: 180 per hour, burst 10. One
collection makes two requests, plus two to the registry when the latest
image has no legacy signature tag, and two or three more for the labels
(one or two manifests and the config blob). Manifest reads count against
the anonymous pull limit (about 100 per 6 hours per IP): two per Docker
Hub distribution and day. liftoss never pulls layers.

## Docker MCP catalog

Images in the `mcp` namespace (`mcp/<name>`) are the Docker MCP catalog's.
They are collected like any image; the card notes that their pulls count
installs through the catalog, and the listing records `mcp_catalog`.
