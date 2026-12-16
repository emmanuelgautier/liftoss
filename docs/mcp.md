# MCP server

liftoss ships a read-only [Model Context Protocol](https://modelcontextprotocol.io)
server, so an AI assistant can answer questions about your projects:

- **over HTTP** at `/mcp` on `liftoss serve api`, with an API key that has the
  `mcp` scope (or an OIDC token); it sees the key's workspace only;
- **over stdio** with `liftoss mcp --server https://liftoss.example.org`,
  using an API key with the `read` scope.

Nothing it returns contains a credential or a verification token, and no tool
writes anything. Numbers keep their data quality: a value that is `partial`,
`estimated` or `unavailable` is reported as such, never filled in.

## Tools

| Tool | Answers |
|---|---|
| `list_projects` | which projects are tracked |
| `get_project_stats` | cross-registry totals and per-registry metrics |
| `compare_periods` | a daily metric between two periods, per registry |
| `metadata_diff` | how each listing differs from the GitHub repository |
| `release_propagation` | how far behind each channel's latest version is |
| `distribution_gaps` | channels the project is probably missing |
| `reach_checklist` | what to do next to be easier to find and adopt |
| `adoption_index` | adoption relative to the project's own history (100 = as usual), per channel, with the formula |
| `milestones` | round-number thresholds reached, and the best week |
| `telemetry_summary` | README and docs views, downloads through liftoss links |
| `security_findings` | one project's security findings |
| `list_alerts` | open security alerts across the whole workspace, most severe first (optional `severity` filter) |
| `suggest_tags` | keywords to use on each registry, only from tags the project already uses |
| `get_listing` | the listing kit: snippets to paste and the checklist of fields set on registry websites |

`suggest_tags` never invents a keyword: it ranks the tags already present in
the project's listings (GitHub topics and the other registries), and lists
per registry what is missing there, within the registry's keyword limit
(crates.io allows 5).

## Resources

| URI | Content |
|---|---|
| `liftoss://projects` | the tracked projects |
| `liftoss://projects/{project}/overview` | the same as `get_project_stats` |
