# Discovery

Paste a repository's URL (or run `liftoss discover <url-or-path>`) and liftoss
proposes the channels the project is published on. It only **proposes**: a
maintainer accepts candidates before anything is tracked. Each candidate has
a confidence, the file it came from and a reason.

## What it reads

| File | Proposes |
|---|---|
| `package.json` | npm package (unless `private`, or a workspace root) |
| `pyproject.toml`, `setup.cfg`, `setup.py` | PyPI project |
| `Cargo.toml` | crates.io crate (unless `publish = false`) |
| `go.mod` | Go module |
| `snapcraft.yaml`, `snap/snapcraft.yaml` | Snap |
| `server.json` | MCP Registry server |
| `Dockerfile`, workflows, `.goreleaser.yaml` | Docker Hub, GHCR and Quay images; Homebrew, Scoop, Chocolatey, winget and AUR from GoReleaser |
| `chocolatey/*.nuspec`, `choco/*.nuspec` | Chocolatey package (the `id`) |
| `*.nuspec` at the root | NuGet package (the `id`, lower-cased) |
| `winget/*.yaml`, `.winget/*.yaml` | winget package (`PackageIdentifier`) |
| `bucket/<app>.json`, `<repo>.json` | Scoop app, as `owner/repo/app` |
| `Chart.yaml`, `chart/`, `charts/*/`, `helm/*/` | Helm chart; no connector yet, so it is only listed |
| `.liftoss.yaml` | everything the maintainer declares (confidence 1) |

It also asks ecosyste.ms which packages claim the repository, and checks each
candidate on its registry: a package that exists but points to another
repository is not mistaken for the project's.

A repository that is a catalogue (a Scoop bucket with more than five
manifests, a directory with more than five charts) is not scanned in full:
liftoss says so and you list the entries you publish in `.liftoss.yaml`.

Candidates for a registry without a connector are marked `supported: false`
and cannot be tracked yet; [writing a connector](connectors/writing-a-connector.md)
adds one.
