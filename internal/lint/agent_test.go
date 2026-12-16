// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

func hint(b bool) *bool { return &b }

func tool(name, desc string, params, described int, ro *bool) mcptools.Tool {
	return mcptools.Tool{Name: name, Description: desc, Params: params, Described: described, ReadOnlyHint: ro, SchemaChars: 100}
}

func toolInput(extra map[string]any) Input {
	return Input{Repo: "acme/widget", Listings: []RegistryListing{
		{Registry: "github", Identifier: "acme/widget", Listing: connectors.Listing{Description: "Widgets", Extra: extra}},
	}}
}

func TestToolRules(t *testing.T) {
	tools := []mcptools.Tool{
		tool("search_widgets", "Search the widget catalog by text and return matching widgets.", 2, 2, hint(true)),
		tool("run", "", 1, 0, nil),
		tool("get", "short", 0, 0, nil),
		tool("search_widgets", "Search again, for a duplicate name in the same list.", 0, 0, hint(true)),
		tool("bad name!", "A tool whose name has characters clients reject outright.", 0, 0, hint(false)),
	}
	got := rules(Listings(toolInput(map[string]any{"mcp_tools": tools})))
	for rule, want := range map[string]string{
		"mcp-tools/duplicate-name":            "search_widgets",
		"mcp-tools/name-invalid":              "bad name!",
		"mcp-tools/description-missing":       "run",
		"mcp-tools/description-short":         "get",
		"mcp-tools/vague-name":                "run",
		"mcp-tools/readonly-hint-missing":     "run",
		"mcp-tools/param-description-missing": "run",
	} {
		f, ok := got[rule]
		if !ok || !strings.Contains(f.Message, want) {
			t.Errorf("%s: %+v", rule, f)
		}
	}
	if got["mcp-tools/duplicate-name"].Severity != SeverityError || got["mcp-tools/description-missing"].Severity != SeverityWarning {
		t.Errorf("severities: %+v", got)
	}
}

func TestToolRulesQuietOnAGoodList(t *testing.T) {
	tools := []mcptools.Tool{
		tool("search_widgets", "Search the widget catalog by text and return matching widgets.", 1, 1, hint(true)),
		tool("delete_widget", "Delete a widget by id. This cannot be undone.", 1, 1, hint(false)),
	}
	for r := range rules(Listings(toolInput(map[string]any{"mcp_tools": tools}))) {
		if strings.HasPrefix(r, "mcp-tools/") {
			t.Errorf("unexpected %s", r)
		}
	}
}

func TestTooManyToolsAndTokens(t *testing.T) {
	var tools []mcptools.Tool
	for i := 0; i < 45; i++ {
		tools = append(tools, tool("tool_"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26)), strings.Repeat("describes it. ", 3), 0, 0, hint(true)))
	}
	f := rules(Listings(toolInput(map[string]any{"mcp_tools": tools})))["mcp-tools/too-many"]
	if f.Severity != SeverityWarning || !strings.Contains(f.Message, "45 tools") || !strings.Contains(f.Message, "estimated") {
		t.Fatalf("%+v", f)
	}
	f = rules(Listings(toolInput(map[string]any{"mcp_tools": tools[:30]})))["mcp-tools/many"]
	if f.Severity != SeverityInfo {
		t.Fatalf("%+v", f)
	}
}

func TestToolsFileError(t *testing.T) {
	f := rules(Listings(toolInput(map[string]any{"mcp_tools_error": "mcp.tools_file docs/tools.json does not exist in the repository"})))["mcp-tools/file-error"]
	if f.Severity != SeverityWarning || f.Registry != "github" {
		t.Fatalf("%+v", f)
	}
}

func TestSmitheryToolsAreUsedWithoutAToolsFile(t *testing.T) {
	tools := []mcptools.Tool{tool("run", "", 0, 0, nil)}
	in := toolInput(nil)
	in.Listings = append(in.Listings, RegistryListing{Registry: "smithery", Identifier: "acme/widget",
		Listing: connectors.Listing{Description: "Widgets", Extra: map[string]any{"tools": tools}}})
	var found bool
	for _, f := range Listings(in) {
		if f.Rule == "mcp-tools/description-missing" {
			found = f.Registry == "smithery"
		}
	}
	if !found {
		t.Fatal("tools scanned by Smithery are checked")
	}
	// A tools file in the repository takes precedence: one report, not two.
	in.Listings[0].Listing.Extra = map[string]any{"mcp_tools": tools}
	n := 0
	for _, f := range Listings(in) {
		if f.Rule == "mcp-tools/description-missing" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d reports", n)
	}
}

func agentExtra(files map[string]bool, lists []map[string]any, c7 map[string]any) map[string]any {
	a := map[string]any{"kinds": []any{"mcp"}, "files": filesAny(files)}
	if lists != nil {
		a["lists"] = lists
	}
	if c7 != nil {
		a["context7"] = c7
	}
	return map[string]any{"agent": a}
}

func filesAny(m map[string]bool) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestAgentRules(t *testing.T) {
	x := agentExtra(map[string]bool{"server.json": true}, []map[string]any{
		{"name": "list A", "found": false}, {"name": "list B", "found": true}, {"name": "list C", "found": false, "error": "could not be read"},
	}, map[string]any{"checked": true, "indexed": false})
	got := rules(Listings(toolInput(x)))
	for _, r := range []string{"agent/instructions-missing", "agent/llms-txt-missing", "agent/skill-missing", "agent/context7-missing", "agent/lists-missing"} {
		if f, ok := got[r]; !ok || f.Severity != SeverityInfo {
			t.Errorf("%s: %+v", r, f)
		}
	}
	f := got["agent/lists-missing"]
	if !strings.Contains(f.Message, "1 of 2") || !strings.Contains(f.Message, "list A") || strings.Contains(f.Message, "list C") {
		t.Fatalf("a list that could not be read is neither missing nor counted: %q", f.Message)
	}
	if !strings.Contains(f.Fix, "github.com/acme/widget") {
		t.Fatalf("%q", f.Fix)
	}
}

func TestAgentRulesQuietWhenEverythingIsThere(t *testing.T) {
	x := agentExtra(map[string]bool{"AGENTS.md": true, "llms.txt": true, "SKILL.md": true}, []map[string]any{{"name": "list A", "found": true}},
		map[string]any{"checked": true, "indexed": true})
	for r := range rules(Listings(toolInput(x))) {
		if strings.HasPrefix(r, "agent/") {
			t.Errorf("unexpected %s", r)
		}
	}
}

func TestAgentRulesSkipUnknowns(t *testing.T) {
	// Context7 not reachable, tree truncated: nothing can be said.
	x := agentExtra(nil, nil, map[string]any{"checked": false})
	x["agent"].(map[string]any)["tree_truncated"] = true
	for r := range rules(Listings(toolInput(x))) {
		if strings.HasPrefix(r, "agent/") {
			t.Errorf("unknown facts must raise nothing: %s", r)
		}
	}
	// Not an agent project: no rule at all.
	for r := range rules(Listings(toolInput(map[string]any{}))) {
		if strings.HasPrefix(r, "agent/") {
			t.Errorf("%s", r)
		}
	}
}
