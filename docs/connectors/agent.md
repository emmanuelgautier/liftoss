# AI-agent checks

Package: `internal/connectors/agent`. Hosts: the GitHub API (already allowed)
and `context7.com`. Switch: `collectors.agent.enabled` (default on).

For a project that ships something for AI agents (an MCP server, a skill, a
plugin), liftoss checks what makes it easy to find, read and install. It only
reads public data; it never starts a server and never scrapes a web page.

A project is an **agent project** when it is tracked on an MCP registry or
directory, or when its repository holds a `server.json`, a `SKILL.md` outside
development folders (`.claude/`, `.github/`, `testdata/`…) or a
`.claude-plugin/` manifest. Other projects are not checked.

## What is read

| Fact | Endpoint | Used for |
|---|---|---|
| The repository's file list | `GET /repos/{owner}/{repo}/git/trees/HEAD?recursive=1` | `AGENTS.md`, `CLAUDE.md`, `llms.txt`, `SKILL.md`, `server.json`, plugin and marketplace manifests |
| Curated lists (awesome lists, plugin marketplaces) | `GET /repos/{owner}/{repo}/contents/{path}` of each list | whether the repository is mentioned |
| Context7 | `GET https://context7.com/api/v1/search?query=<name>` | whether Context7 indexes the repository |
| Usage in repositories | `GET /search/code?q=…` (needs `collectors.github.token`) | the numbers below |
| The tools file named in `.liftoss.yaml` | `GET /repos/{owner}/{repo}/contents/{mcp.tools_file}` | the tool-description rules |

The GitHub token needs no scope: it only reads public data.

### Curated lists

The default lists are `punkpeye/awesome-mcp-servers`,
`wong2/awesome-mcp-servers`, `appcypher/awesome-mcp-servers`,
`travisvn/awesome-claude-skills`, `VoltAgent/awesome-agent-skills`,
`hesreallyhim/awesome-claude-code` and the Claude Code official plugin
marketplace. Add others with `collectors.agent.extra_lists`
(`owner/repo[:path][=mcp,skill,plugin]`). A project is checked against the lists
of its kinds. A list that cannot be read says nothing about the project: it is
neither "listed" nor "missing". A match is a whole repository name
(`acme/widget` does not match `acme/widget-cli`).

### Context7

Context7's search is asked for the repository name, then for the owner and
name. An answer that does not contain the repository only means the search
did not return it: the rule says "not found in Context7's search".

## Usage in repositories

With a GitHub token and `collectors.agent.usage_search` on, liftoss counts the
repositories that reference the project in the files agents read:

| Metric | Searches |
|---|---|
| `agent_config_repos` | the project's npm, PyPI or image name in `.mcp.json`, `mcp.json` (also `.cursor/` and `.vscode/`) and `claude_desktop_config.json` |
| `agent_skill_repos` | `name: <skill>` in `SKILL.md` files under `.claude/skills/` |
| `agent_marketplace_repos` | the repository's `owner/name` in `marketplace.json` files |
| `agent_instruction_repos` | the project's name in `AGENTS.md` and `CLAUDE.md` |

These numbers are never exact, and say so:

- GitHub's code search indexes a subset of files and lists the first 100 per
  search. When every search fits in one page the count is the number of
  distinct repositories found (quality `partial`: at least this many). When
  one does not, the count is scaled from the share of distinct repositories in
  the first page (quality `estimated`).
- A repository that matches several searches is counted once only in the
  first case.
- The project's own repository is never counted.
- A metric whose searches did not all succeed is left out, never shown as 0.
- Next to npm numbers, remember that `npx` downloads from agents and CI
  inflate them.

GitHub allows 10 code searches a minute: liftoss spaces them 6.5 seconds
apart, so a project with an MCP server, a skill and a plugin costs about a
minute of the daily collection.

## Rules

See [listing consistency](../listing-consistency.md#agent-discoverability).
