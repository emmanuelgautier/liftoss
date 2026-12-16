# MCP Registry and GitHub MCP Registry

Package: `internal/connectors/mcp`. Hosts: `registry.modelcontextprotocol.io`
(registry `mcp`) and `api.mcp.github.com` (registry `githubmcp`). No
credential.

The [official MCP Registry](https://registry.modelcontextprotocol.io) lists
MCP servers. The [GitHub MCP Registry](https://github.com/mcp) serves the
same entries with the same API (it follows the official registry, so a
server published there appears there too). liftoss tracks whether a
project's server is listed, its latest version and the packages it points
to, so the listing-consistency rules can check the entry against the npm,
PyPI and image listings. Tracking both shows whether GitHub's registry
picked the entry up.

## Identifier

The server name, as published: a reverse-DNS namespace, a slash and a name,
e.g. `io.github.acme/widget-mcp`.

## Endpoints

| Purpose | Endpoint |
|---|---|
| Latest version of a server: description, repository, packages, remotes, status, publication date | `GET https://registry.modelcontextprotocol.io/v0/servers/<name>/versions/latest` |
| The same, on GitHub's registry | `GET https://api.mcp.github.com/v0.1/servers/<name>/versions/latest` |

The name is one URL-encoded path segment. A 404 means the server is not
listed (or was removed).

## Metrics

None. Neither registry publishes usage counts, so the overview shows
"Usage" as unavailable rather than a number. The listing records the
registry status (`active`, `deprecated`, `deleted`), the packages (type,
identifier, version) and the remotes.

## Removed entries

An entry that was found before and is not found on two consecutive
collections raises a `listing.removed` [notification](../notifications.md).
The first miss is only recorded: a directory that answers "not found" by
mistake does not raise the alarm. A server that was never listed raises
nothing.

## Listing rules

How the entry is checked against its packages is documented in
[listing-consistency.md](../listing-consistency.md#mcp-registry).
