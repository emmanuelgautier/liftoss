# Listing consistency

liftoss checks that a project says the same thing on every registry it
publishes to (description, keywords, links, license) and that each listing
fits its registry's rules. The same checks run in three places:

- **the worker**, after every collection; results are the project's
  **Listings** tab and lint findings (resolved automatically once fixed);
- **`liftoss lint`**, on a checkout;
- **the GitHub Action**, in CI.

## The reference

Listings are compared with the `listing` section of `.liftoss.yaml` at the
repository root ([schema](../schema/liftoss/v1.schema.json)):

```yaml
version: 1
listing:
  one_liner: Scan your APIs for security vulnerabilities and weaknesses.   # ≤ 100 characters
  tags: [api-security, dast, owasp, openapi]                              # ≤ 20, lowercase
  homepage: https://acme.example/widget/
  license: MIT                                                            # SPDX expression
```

Without a `listing` section, the GitHub repository (description, topics,
website, license) is the reference.

## Rules

| Rule | Severity | Checks |
|---|---|---|
| `<registry>/description-missing` | warning | the registry has no short description |
| `<registry>/description-drift` | warning | it differs from the reference (case, spacing and a final period ignored) |
| `dockerhub/description-length`, `snapcraft/description-length`, `homebrew/description-length` | error | over 100, 79 and 80 characters |
| `npm|pypi|crates|ghcr/repository-missing` | warning | the package does not link to its source repository |
| `npm|pypi|crates|ghcr/repository-mismatch` | error | it links to another repository |
| `<registry>/license-mismatch` | error | the license differs from the reference |
| `npm|pypi|crates/keywords-missing` | info | reference tags missing from keywords (crates.io: up to its 5) |
| `<registry>/homepage-mismatch` | info | the homepage differs (the repository itself is accepted) |
| `pypi/classifiers-python` | warning | no `Programming Language :: Python ::` classifier |
| `pypi/license-missing` | warning | no license expression or license classifier |
| `dockerhub/full-description-missing` | warning | the Docker Hub overview is empty |
| `github/description-missing`, `github/topics-missing` | warning | no repository description or topics |
| `github/topics-count`, `github/topics-format` | error | more than 20 topics, or not lowercase letters, digits, hyphens |
| `github/description-drift`, `github/topics-missing-tags`, `github/homepage-mismatch` | warning / info | only with a `listing` section |
| `github/social-preview-missing` | info | no social preview image (needs a GitHub token to be checked) |
| `npm/readme-missing`, `pypi/readme-missing` | warning | the package page has no README |
| `pypi/readme-content-type` | info | the README has no content type, so PyPI renders it as reStructuredText |
| `npm/bugs-missing` | info | `bugs` (issue tracker) is not set |
| `npm/funding-missing` | info | the repository has funding links (`FUNDING.yml`) but `package.json` has no `funding` |
| `dockerhub/oci-labels`, `ghcr/oci-labels` | info | the latest release image lacks `org.opencontainers.image.source`, `.description` or `.licenses` (GHCR: source is `ghcr/repository-*`) |
| `dockerhub/repository-mismatch`, `dockerhub/license-mismatch` | error | the image's source or license label disagrees with the project |
| `go/doc-comment` | info | the root package has no doc comment, so pkg.go.dev shows no synopsis |
| `go/license-missing` | warning | no license file at the module root (pkg.go.dev then hides the documentation) |
| `snapcraft/icon-missing` | warning | the store listing has no icon |
| `snapcraft/screenshots-missing`, `snapcraft/categories-missing` | info | no screenshots, no store category |
| `chocolatey/icon-missing` | info | the package has no `iconUrl` |
| `mcp/ownership-missing` | warning | a tracked package of the server entry does not carry the marker that names the server (npm `mcpName`, PyPI README `mcp-name:` line, image label `io.modelcontextprotocol.server.name`): the registry cannot verify it |
| `mcp/ownership-mismatch` | error | the marker names another server |
| `mcp/package-version-drift` | warning | the entry points to an npm or PyPI version that is no longer the package's latest |
| `mcp/version-lag` | info | the entry's version differs from the latest GitHub release |
| `mcp/status` | warning | the registry marks the entry deprecated or deleted |
| `mcp/repository-*`, `mcp/description-*` | as for other registries | the entry's repository and description against the reference |
| `mcp-tools/*` | error to info | the server's tool list, see [tool descriptions](#tool-descriptions) |
| `agent/*` | info | files and listings that make an AI-agent project easy to find, see [agent discoverability](#agent-discoverability) |

Rules never fetch anything themselves: they run on stored (or just
fetched) listings. A fact the connector could not collect (no GitHub
token, an image that could not be read) is unknown and raises nothing.
Go modules have no listing metadata; their rules read the module zip
([go.md](connectors/go.md)).
Lint findings map onto the findings scale as error → high, warning →
medium, info → info. A dismissed finding stays dismissed.

## MCP Registry

The [official MCP Registry](connectors/mcp.md) verifies that a package
belongs to a server entry by reading a marker the package carries: `mcpName`
in the npm `package.json`, an `mcp-name: <server name>` line in the PyPI
README, or the `io.modelcontextprotocol.server.name` image label. The
`mcp/*` rules compare the entry with the project's tracked npm, PyPI, GHCR
and Docker Hub distributions, so they only fire for packages that are
tracked. Nothing here runs the server or reads its tools.

The `mcp/*` rules apply to the official and the GitHub MCP Registry
alike (the rule is named `mcp/…` for both; the finding carries the registry).

## Tool descriptions

A model picks a tool from its name and description, and every tool costs
context on every request. These rules read a tool list that was **saved or
scanned, never by running the server**: either the result of a `tools/list`
request saved as JSON and named in `.liftoss.yaml`,

```yaml
version: 1
mcp:
  tools_file: docs/tools.json   # {"tools": [...]}, the JSON-RPC response around it, or a bare array
```

or, without it, the tools [Smithery](connectors/mcp-directories.md) scanned.
`liftoss lint` reads the file from the checkout.

| Rule | Severity | Checks |
|---|---|---|
| `mcp-tools/file-error` | warning | the tools file is missing or is not a tool list |
| `mcp-tools/duplicate-name` | error | two tools share a name |
| `mcp-tools/name-invalid` | warning | a name outside letters, digits, `_ . -` or over 128 characters |
| `mcp-tools/description-missing` | warning | tools with no description |
| `mcp-tools/description-short` | info | descriptions under 20 characters |
| `mcp-tools/vague-name` | info | names such as `run`, `get`, `tool1` |
| `mcp-tools/readonly-hint-missing` | info | tools without `annotations.readOnlyHint` |
| `mcp-tools/param-description-missing` | info | input properties without a description |
| `mcp-tools/many`, `mcp-tools/too-many` | info, warning | more than 25, or 40, tools, or an estimated cost above 15,000 tokens |

The thresholds are heuristics, not limits of the protocol. The token cost is
an estimate (name, description and input schema at four characters a token),
and says so in the message.

## Agent discoverability

For a project that ships an MCP server, a skill or a plugin
([how it is detected](connectors/agent.md)), advice on what lets an agent
find, read and install it. None is required:

| Rule | Checks |
|---|---|
| `agent/instructions-missing` | no `AGENTS.md` or `CLAUDE.md` at the repository root |
| `agent/llms-txt-missing` | no `llms.txt` in the repository (a docs site can serve it instead) |
| `agent/skill-missing` | an MCP server or plugin with no `SKILL.md` |
| `agent/context7-missing` | Context7's search does not return the repository |
| `agent/lists-missing` | the repository is in none of some curated lists; the fix proposes an entry to submit |

Facts that could not be read (a tree GitHub truncated, an unreachable
Context7 or list) raise nothing.

## The `mcp` section of `.liftoss.yaml`

Everything the generated `server.json` and install section need beyond the
tracked packages:

```yaml
mcp:
  tools_file: docs/tools.json
  args: ["--stdio"]                  # after the package name
  environment:
    - name: WIDGET_API_KEY
      description: API key from the dashboard
      required: true
      secret: true
  packages:                          # packages no tracked registry covers
    - type: nuget
      identifier: Acme.Widget.Mcp
    - type: mcpb
      identifier: https://github.com/acme/widget/releases/download/v1.0.0/widget.mcpb
      file_sha256: <64 hex characters>
```

## Listing kit: snippets and a checklist

liftoss never writes to a registry. Instead it renders the reference as
text to paste:

- **snippets** for the files that feed each registry: `package.json`,
  `pyproject.toml`, `Cargo.toml` (first 5 tags), Dockerfile OCI `LABEL`s
  (Docker Hub and GHCR), `doc.go`, the Homebrew formula's `desc`,
  `homepage` and `license`, `snapcraft.yaml`, the `.nuspec` metadata, the
  winget locale manifest and the Scoop manifest;
- for an MCP server (an `mcp` distribution, or `liftoss generate mcp`): the
  `server.json` to publish to the MCP Registry, built from the npm, PyPI and
  image distributions of the project (plus the arguments, environment
  variables and NuGet or `.mcpb` packages of the `mcp` section), and a README
  **install section** with install badges and a command for Claude Code,
  Cursor, VS Code, Codex, Gemini CLI and a generic `mcpServers` config. The
  badges link through `cursor.com` and `insiders.vscode.dev` because GitHub
  removes links with other schemes from a README. Client syntax changes
  between releases: check it before publishing;
- a **checklist** of the fields only a registry's website can set, with a
  link to the page and their status (done, to do, or unknown when not
  collected): GitHub's description, website, topics and social preview;
  Docker Hub's short description and overview; the Snap Store icon,
  screenshots and categories; for an MCP server, the directories that take
  submissions by hand (Cursor directory, Cline marketplace, Gemini CLI
  extensions, Claude Desktop bundles), whose status liftoss cannot read.

The kit is at the bottom of the **Listings** tab
(`GET /api/v1/projects/{project}/listings/kit`), and offline with:

```sh
liftoss generate                   # registries declared in .liftoss.yaml, plus GitHub
liftoss generate npm dockerhub     # only these
liftoss generate --format json
```

`liftoss generate` reads only `.liftoss.yaml` (its `listing` section is
required) and fetches nothing, so the checklist's statuses are unknown
there.

## `liftoss lint`

```sh
liftoss lint                       # schema + live listings, fails on errors
liftoss lint --fail-on warning
liftoss lint --offline             # only validate .liftoss.yaml
liftoss lint --format json         # or github (workflow annotations)
```

It lints the GitHub repository, the distributions declared in
`.liftoss.yaml`, and those discovered with at least 90% confidence (minus
`ignore`). Exit codes: 0 ok, 1 a finding at `--fail-on` or above, 2 no
manifest. Set `LIFTOSS_COLLECTORS__GITHUB__TOKEN` (or `GITHUB_TOKEN`) to
avoid GitHub's anonymous rate limit.

## GitHub Action

The action lives in this repository (`action.yml`):

```yaml
on: [pull_request]
permissions:
  contents: read
jobs:
  listings:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@<sha> # v7
      - uses: emmanuelgautier/liftoss@<sha> # v0.x.y
        with:
          fail-on: warning
```

It downloads the `liftoss` release for the runner (Linux or macOS, x86_64
or arm64), verifies the cosign signature of `checksums.txt` (keyless, the
release workflow's identity; see [verifying-releases.md](verifying-releases.md))
and the archive's checksum, then runs `liftoss lint --format github`.
Inputs: `path`, `fail-on`, `version` (`latest` or `vX.Y.Z`), `offline`,
`verify-signature`, `github-token` (the default read-only workflow token is
enough). It needs a published release: until the first one, run
`liftoss lint` from a source build.
