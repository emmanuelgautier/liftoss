// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors/agent"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

// Agent discoverability rules, on the GitHub listing of a project that
// ships an MCP server, a skill or a plugin (extra.agent, written by the
// agent connector). They are advice (info): none of these files is
// required, they are what makes a project easy for an agent to find, read
// and install.

// agentFacts reads extra.agent back from a stored listing.
func agentFacts(x map[string]any) (agent.Facts, bool) {
	v, ok := x["agent"]
	if !ok {
		return agent.Facts{}, false
	}
	var f agent.Facts
	switch t := v.(type) {
	case agent.Facts:
		f = t
	default:
		b, err := json.Marshal(v)
		if err != nil || json.Unmarshal(b, &f) != nil {
			return agent.Facts{}, false
		}
	}
	return f, len(f.Kinds) > 0
}

func hasKind(f agent.Facts, k string) bool {
	for _, x := range f.Kinds {
		if x == k {
			return true
		}
	}
	return false
}

func agentRules(rl RegistryListing, p project, add adder) {
	x := rl.Listing.Extra
	if msg, _ := x["mcp_tools_error"].(string); msg != "" {
		add(rl, "mcp-tools/file-error", SeverityWarning, "tools", msg, "", "", "save the result of a tools/list request as JSON at mcp.tools_file")
	}
	if tools := mcptools.FromAny(x["mcp_tools"]); len(tools) > 0 {
		toolRules(rl, tools, "mcp.tools_file", add)
	}
	f, ok := agentFacts(x)
	if !ok {
		return
	}
	if !f.TreeTruncated {
		if !f.Files["AGENTS.md"] && !f.Files["CLAUDE.md"] {
			add(rl, "agent/instructions-missing", SeverityInfo, "agent_files",
				"the repository has no AGENTS.md: coding agents that work on it or on projects using it have nothing to read",
				"AGENTS.md", "", "add an AGENTS.md at the root with the build and test commands, the conventions and what not to touch (agents.md)")
		}
		if !f.Files["llms.txt"] {
			add(rl, "agent/llms-txt-missing", SeverityInfo, "agent_files",
				"no llms.txt in the repository: agents have no short index of the documentation",
				"llms.txt", "", "publish an llms.txt (llmstxt.org) with the links an agent needs; liftoss only looks in the repository, a docs site can serve it instead")
		}
		if !f.Files["SKILL.md"] && (hasKind(f, agent.KindMCP) || hasKind(f, agent.KindPlugin)) {
			add(rl, "agent/skill-missing", SeverityInfo, "agent_files",
				"no SKILL.md: agents get the tools of the server but no instructions on how to use them well",
				"SKILL.md", "", "ship a skill (a folder with a SKILL.md) that teaches the workflow the tools are for")
		}
	}
	if c := f.Context7; c != nil && c.Checked && !c.Indexed {
		add(rl, "agent/context7-missing", SeverityInfo, "context7",
			"Context7's search does not return this repository, so agents that use Context7 cannot fetch its documentation",
			"indexed", "not found", "add the repository at context7.com (and a context7.json to tune what is indexed)")
	}
	var missing []agent.ListResult
	read := 0
	for _, l := range f.Lists {
		if l.Error != "" {
			continue
		}
		read++
		if !l.Found {
			missing = append(missing, l)
		}
	}
	if len(missing) > 0 {
		var ns []string
		for _, l := range missing {
			ns = append(ns, l.Name)
		}
		add(rl, "agent/lists-missing", SeverityInfo, "lists",
			fmt.Sprintf("not in %d of %d curated lists: %s", len(missing), read, strings.Join(ns, "; ")),
			"", "", listEntryFix(p, rl.Identifier))
	}
}

// listEntryFix is the text to propose to a curated list.
func listEntryFix(p project, repo string) string {
	desc := p.ref.Description
	if desc == "" {
		desc = "<one-line description>"
	}
	name := repo
	if _, n, ok := strings.Cut(repo, "/"); ok {
		name = n
	}
	return fmt.Sprintf("open a pull request on each list with an entry such as: - [%s](https://github.com/%s) - %s (follow the list's own format and category)", name, repo, desc)
}
