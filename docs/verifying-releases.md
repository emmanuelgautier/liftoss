# Verifying releases

Releases are built by GoReleaser in GitHub Actions
(`.github/workflows/release.yml`) and signed with cosign keyless signing
(Sigstore): the signing identity is the release workflow of
`github.com/emmanuelgautier/liftoss`, there is no long-lived key.

## Binaries

Each release has `checksums.txt` and its Sigstore bundle
`checksums.txt.sigstore.json`, plus an SPDX SBOM per archive (syft).

```sh
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/emmanuelgautier/liftoss/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

## Container images

```sh
cosign verify ghcr.io/emmanuelgautier/liftoss:<tag> \
  --certificate-identity-regexp '^https://github.com/emmanuelgautier/liftoss/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Images are based on `gcr.io/distroless/static-debian13:nonroot` and run as
a non-root user.
