// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

// Tool-description rules. They read a tool list that was saved (the
// manifest's mcp.tools_file) or scanned by a directory (Smithery): liftoss
// never starts a server. A model chooses tools from their names and
// descriptions, and every tool costs context on every request, so a clear,
// short, honest list is what gets a server picked.

const (
	// shortDescription is the length under which a description rarely tells a
	// model when to use the tool.
	shortDescription = 20
	// manyTools and tooManyTools are heuristics, not limits of the protocol:
	// clients start to struggle choosing among many tools, and some cap them.
	manyTools    = 25
	tooManyTools = 40
	// heavyTokens is the estimated cost of the list above which it is flagged.
	heavyTokens = 15_000
	// listedNames bounds the tool names quoted in a message.
	listedNames = 5
)

var (
	toolNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	numberedRe = regexp.MustCompile(`^(tool|func|fn|action|command|cmd)[_-]?\d*$`)
)

// vagueNames say nothing about what the tool does.
var vagueNames = map[string]bool{
	"run": true, "execute": true, "exec": true, "do": true, "call": true, "process": true, "handle": true, "action": true,
	"tool": true, "test": true, "helper": true, "util": true, "utils": true, "main": true, "go": true, "data": true,
	"info": true, "misc": true, "other": true, "query": true, "fetch": true, "get": true, "set": true, "update": true, "send": true,
}

func names(tools []mcptools.Tool) string {
	var out []string
	for i, t := range tools {
		if i == listedNames {
			out = append(out, fmt.Sprintf("and %d more", len(tools)-listedNames))
			break
		}
		out = append(out, t.Name)
	}
	return strings.Join(out, ", ")
}

// toolRules checks one tool list. source says where it came from.
func toolRules(rl RegistryListing, tools []mcptools.Tool, source string, add adder) {
	if len(tools) == 0 {
		return
	}
	var noDesc, short, noHint, vague, badName, noParamDesc []mcptools.Tool
	seen := map[string]bool{}
	var dup []mcptools.Tool
	undescribed := 0
	for _, t := range tools {
		switch d := len([]rune(t.Description)); {
		case d == 0:
			noDesc = append(noDesc, t)
		case d < shortDescription:
			short = append(short, t)
		}
		if t.ReadOnlyHint == nil {
			noHint = append(noHint, t)
		}
		lower := strings.ToLower(t.Name)
		if vagueNames[lower] || numberedRe.MatchString(lower) || len(t.Name) <= 2 {
			vague = append(vague, t)
		}
		if !toolNameRe.MatchString(t.Name) {
			badName = append(badName, t)
		}
		if seen[t.Name] {
			dup = append(dup, t)
		}
		seen[t.Name] = true
		if t.Described < t.Params {
			noParamDesc = append(noParamDesc, t)
			undescribed += t.Params - t.Described
		}
	}
	n := len(tools)
	if len(dup) > 0 {
		add(rl, "mcp-tools/duplicate-name", SeverityError, "tools", fmt.Sprintf("%d tools share a name with another (%s): clients cannot call both", len(dup), names(dup)),
			"", "", "give every tool a unique name")
	}
	if len(badName) > 0 {
		add(rl, "mcp-tools/name-invalid", SeverityWarning, "tools", fmt.Sprintf("%d tools have names outside the recommended form (%s)", len(badName), names(badName)),
			"letters, digits, _ . - and at most 128 characters", "", "rename them: some clients reject other names")
	}
	if len(noDesc) > 0 {
		add(rl, "mcp-tools/description-missing", SeverityWarning, "tools",
			fmt.Sprintf("%d of %d tools have no description (%s): a model cannot tell when to use them", len(noDesc), n, names(noDesc)),
			"", "", "describe what each tool does, when to use it and what it returns, in one or two sentences ("+source+")")
	}
	if len(short) > 0 {
		add(rl, "mcp-tools/description-short", SeverityInfo, "tools",
			fmt.Sprintf("%d of %d tool descriptions are under %d characters (%s)", len(short), n, shortDescription, names(short)),
			"", "", "say when to use the tool, not only what it is called")
	}
	if len(vague) > 0 {
		add(rl, "mcp-tools/vague-name", SeverityInfo, "tools",
			fmt.Sprintf("%d tool names say little about what they do (%s)", len(vague), names(vague)),
			"", "", "name tools after the action and the thing, such as search_issues")
	}
	if len(noHint) > 0 {
		add(rl, "mcp-tools/readonly-hint-missing", SeverityInfo, "tools",
			fmt.Sprintf("%d of %d tools do not set readOnlyHint, so clients cannot tell the ones that only read from the ones that change data (%s)", len(noHint), n, names(noHint)),
			"", "", `set annotations.readOnlyHint (and destructiveHint) on every tool: clients can then run read-only tools without asking`)
	}
	if len(noParamDesc) > 0 {
		add(rl, "mcp-tools/param-description-missing", SeverityInfo, "tools",
			fmt.Sprintf("%d parameters of %d tools have no description (%s)", undescribed, len(noParamDesc), names(noParamDesc)),
			"", "", `add a "description" to each input property of the schema`)
	}
	tokens := mcptools.TokenEstimate(tools)
	switch {
	case n > tooManyTools || tokens > heavyTokens:
		add(rl, "mcp-tools/too-many", SeverityWarning, "tools",
			fmt.Sprintf("%d tools, about %d tokens of context on every request (estimated, at four characters a token)", n, tokens),
			fmt.Sprintf("at most %d tools", tooManyTools), fmt.Sprint(n),
			"merge related tools, drop the rarely used ones or split the server by area, so a model can choose among fewer")
	case n > manyTools:
		add(rl, "mcp-tools/many", SeverityInfo, "tools",
			fmt.Sprintf("%d tools, about %d tokens of context on every request (estimated)", n, tokens),
			fmt.Sprintf("at most %d tools", manyTools), fmt.Sprint(n), "consider merging related tools")
	}
}
