# MCP directories

Besides the [MCP registries](mcp.md), liftoss reads one more directory with
a public API and documents why the others are not tracked.

## Smithery

Package: `internal/connectors/smithery`. Host: `registry.smithery.ai`
(registry `smithery`). No credential.

Identifier: the qualified name, `name` or `namespace/name` (a leading `@` is
accepted and dropped).

| Purpose | Endpoint |
|---|---|
| The entry: description, hosted deployment, the tools Smithery scanned | `GET https://registry.smithery.ai/servers/<qualified name>` |
| The use count and the verified badge | `GET https://registry.smithery.ai/servers?q=namespace:<namespace>&pageSize=50` |

A 404 on the entry means the server is not listed.

Metrics: `uses_total`, Smithery's own use count (a running total of how
often the server was used there). It is **not** a download count: it is
shown as "Uses" with that note and is never added to the installs total. The
count is only in the list endpoint; when it cannot be read (the endpoint is
sometimes unavailable) the overview says so instead of showing a number.

The tools Smithery scanned are stored with the listing and checked by the
[tool-description rules](../listing-consistency.md#tool-descriptions), unless the
repository declares its own `mcp.tools_file`.

## Docker MCP catalog

Images of the Docker MCP catalog live in the `mcp` namespace on Docker Hub
(`mcp/<name>`). They are tracked as a normal [Docker Hub](dockerhub.md)
distribution; liftoss only tags them: the card notes that the pulls count
installs through the catalog.

## Not tracked

| Directory | Why |
|---|---|
| Glama | its API needs a key, and its terms require visible attribution on every page showing its data |
| PulseMCP | the public v0beta API is being shut down; the new one needs a key |
| mcp.so | no public API |
| Cursor directory, Cline marketplace, Gemini CLI extensions, Claude Desktop (`.mcpb`) | submitted by hand, with no API to read the listing back. The listing kit's checklist links to each submission page; their status stays "unknown" |

No directory publishes a ranking that can be read without paging through the
whole directory, so liftoss shows no rank or neighbours.
