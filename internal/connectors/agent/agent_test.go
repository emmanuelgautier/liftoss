// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestClassify(t *testing.T) {
	f := Classify([]string{
		"README.md", "AGENTS.md", "docs/llms.txt", "server.json",
		"skills/widget/SKILL.md", "skills/gadget/SKILL.md",
		".claude/skills/dev-only/SKILL.md", "testdata/x/SKILL.md", "website/node_modules/y/llms.txt",
		".claude-plugin/plugin.json",
	}, false)
	if !slices.Equal(f.Kinds, []string{KindMCP, KindSkill, KindPlugin}) {
		t.Fatalf("%v", f.Kinds)
	}
	for _, name := range []string{"AGENTS.md", "llms.txt", "server.json", "SKILL.md", "plugin.json"} {
		if !f.Files[name] {
			t.Errorf("%s not found: %v", name, f.Files)
		}
	}
	if f.Files["CLAUDE.md"] || f.Files["marketplace.json"] {
		t.Errorf("%v", f.Files)
	}
	if !slices.Equal(f.SkillNames, []string{"widget", "gadget"}) {
		t.Errorf("development skills must be ignored: %v", f.SkillNames)
	}
	if got := Classify([]string{"main.go"}, false); len(got.Kinds) != 0 {
		t.Errorf("%v", got.Kinds)
	}
	if got := Classify([]string{"main.go"}, true); !slices.Equal(got.Kinds, []string{KindMCP}) {
		t.Errorf("a tracked MCP listing makes it an MCP project: %v", got.Kinds)
	}
}

func TestMentions(t *testing.T) {
	text := "- [Widget](https://github.com/Acme/Widget) - widgets\n- [x](https://github.com/acme/widget-cli)\n- acme/widget.js\n" +
		`{"source": "acme/gadget"}` + "\n see https://github.com/acme/other.git."
	for repo, want := range map[string]bool{
		"acme/widget": true, "acme/widget-cli": true, "acme/gadget": true, "acme/other": true, "acme/wid": false, "acme/widget.js": true, "cme/widget": false,
	} {
		if got := Mentions(text, repo); got != want {
			t.Errorf("%s: got %v", repo, got)
		}
	}
	if Mentions("acme/widget-cli", "acme/widget") || Mentions("see acme/widgets here", "acme/widget") {
		t.Error("only whole names match")
	}
	if Mentions("nonacme/widget", "acme/widget") {
		t.Error("the owner must start the name")
	}
	if Mentions("anything", "") {
		t.Error("empty repo")
	}
}

const tree = `{"tree":[{"path":"server.json","type":"blob"},{"path":"AGENTS.md","type":"blob"},{"path":"src","type":"tree"}],"truncated":false}`

func probeClient(t *testing.T, routes map[string]connectortest.Route, lists []List) *Client {
	srv, hc := connectortest.New(t, routes)
	gh := github.New(hc, srv.URL, "")
	return New(gh, hc, Config{Lists: lists, Context7URL: srv.URL})
}

func TestProbe(t *testing.T) {
	c := probeClient(t, map[string]connectortest.Route{
		"/repos/acme/widget/git/trees/HEAD?recursive=1": {Body: tree},
		"/repos/lists/mcp/contents/README.md":           {Body: "- [Widget](https://github.com/acme/widget) - widgets"},
		"/repos/lists/other/contents/README.md":         {Body: "nothing here"},
		"/api/v1/search?query=widget":                   {Body: `{"results":[{"id":"/acme/widget-cli"}]}`},
		"/api/v1/search?query=acme+widget":              {Body: `{"results":[{"id":"/Acme/Widget","totalSnippets":120,"trustScore":8.5}]}`},
	}, []List{
		{Name: "mcp list", Repo: "lists/mcp", Path: "README.md", Kinds: []string{KindMCP}},
		{Name: "other list", Repo: "lists/other", Path: "README.md", Kinds: []string{KindMCP}},
		{Name: "skills list", Repo: "lists/skills", Path: "README.md", Kinds: []string{KindSkill}},
	})
	f, ok, err := c.Probe(context.Background(), Input{Repo: "acme/widget"})
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if len(f.Lists) != 2 || !f.Lists[0].Found || f.Lists[1].Found || f.Lists[1].Error != "" {
		t.Fatalf("lists of other kinds are not checked: %+v", f.Lists)
	}
	if f.Context7 == nil || !f.Context7.Indexed || f.Context7.Snippets != 120 || f.Context7.ID != "/Acme/Widget" {
		t.Fatalf("%+v", f.Context7)
	}
	if !f.Files["AGENTS.md"] || !f.Files["server.json"] {
		t.Fatalf("%v", f.Files)
	}
}

func TestProbeUnreadableListIsUnknown(t *testing.T) {
	c := probeClient(t, map[string]connectortest.Route{
		"/repos/acme/widget/git/trees/HEAD?recursive=1": {Body: tree},
		"/repos/lists/broken/contents/README.md":        {Status: 500, Body: `{}`},
	}, []List{{Name: "broken", Repo: "lists/broken", Path: "README.md", Kinds: []string{KindMCP}}})
	f, ok, err := c.Probe(context.Background(), Input{Repo: "acme/widget"})
	if err != nil || !ok {
		t.Fatal(err)
	}
	if f.Lists[0].Found || f.Lists[0].Error == "" {
		t.Fatalf("a list that cannot be read must not read as 'not listed': %+v", f.Lists[0])
	}
	if f.Context7 == nil || f.Context7.Checked || f.Context7.Indexed {
		t.Fatalf("a failed lookup is unknown: %+v", f.Context7)
	}
}

func TestProbeNotAnAgentProject(t *testing.T) {
	c := probeClient(t, map[string]connectortest.Route{
		"/repos/acme/lib/git/trees/HEAD?recursive=1": {Body: `{"tree":[{"path":"main.go","type":"blob"}]}`},
	}, DefaultLists())
	f, ok, err := c.Probe(context.Background(), Input{Repo: "acme/lib"})
	if err != nil || ok || len(f.Lists) != 0 || f.Context7 != nil {
		t.Fatalf("%v %v %+v", ok, err, f)
	}
}

type fakeSearch map[string]github.CodeSearch

func (f fakeSearch) SearchCode(_ context.Context, q string) (github.CodeSearch, error) {
	r, ok := f[q]
	if !ok {
		return github.CodeSearch{}, errors.New("search failed")
	}
	return r, nil
}

func TestQueries(t *testing.T) {
	qs := Queries(Needles{Repo: "acme/widget", NPM: []string{"@acme/widget-mcp"}, PyPI: []string{"widget-mcp"}, Images: []string{"ghcr.io/acme/w"},
		Skills: []string{"widget"}, Kinds: []string{KindMCP, KindSkill, KindPlugin}})
	got := map[string]int{}
	for _, q := range qs {
		got[q.Metric]++
	}
	// Two config needles over three file names; one skill; one marketplace; two instruction files.
	if got[metric.AgentConfigRepos] != 6 || got[metric.AgentSkillRepos] != 1 || got[metric.AgentMarketplaceRepos] != 1 || got[metric.AgentInstructionRepos] != 2 {
		t.Fatalf("%v", got)
	}
	if qs[0].Q != `"@acme/widget-mcp" filename:.mcp.json` {
		t.Fatalf("%q", qs[0].Q)
	}
	if len(Queries(Needles{Repo: "acme/lib"})) != 0 {
		t.Fatal("a project of no kind is not searched")
	}
}

func TestUsageExactAndEstimated(t *testing.T) {
	n := Needles{Repo: "acme/widget", NPM: []string{"widget-mcp"}, Kinds: []string{KindMCP}}
	s := fakeSearch{
		`"widget-mcp" filename:.mcp.json`:                  {Total: 2, Files: 2, Repos: []string{"a/one", "acme/widget"}},
		`"widget-mcp" filename:mcp.json`:                   {Total: 1, Files: 1, Repos: []string{"a/one"}},
		`"widget-mcp" filename:claude_desktop_config.json`: {Total: 0},
		`"widget-mcp" filename:AGENTS.md`:                  {Total: 300, Files: 100, Repos: slicesOf(50)},
		`"widget-mcp" filename:CLAUDE.md`:                  {Total: 0},
	}
	counts, notes, err := usage(context.Background(), s, n)
	if err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", err, notes)
	}
	by := map[string]Count{}
	for _, c := range counts {
		by[c.Metric] = c
	}
	if c := by[metric.AgentConfigRepos]; c.Value != 1 || c.Quality != storage.QualityPartial {
		t.Fatalf("own repository excluded, repositories counted once: %+v", c)
	}
	if c := by[metric.AgentInstructionRepos]; c.Value != 150 || c.Quality != storage.QualityEstimated {
		t.Fatalf("300 files, half distinct in the first page: %+v", c)
	}
}

func slicesOf(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "o/r" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	return out
}

func TestUsageFailureIsNotZero(t *testing.T) {
	n := Needles{Repo: "acme/widget", NPM: []string{"widget-mcp"}, Kinds: []string{KindMCP}}
	s := fakeSearch{`"widget-mcp" filename:.mcp.json`: {Total: 1, Files: 1, Repos: []string{"a/one"}}} // the others fail
	counts, notes, err := usage(context.Background(), s, n)
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 0 || len(notes) == 0 {
		t.Fatalf("a metric with a failed search is left out: %+v %v", counts, notes)
	}
}

func TestUsageNeedsToken(t *testing.T) {
	_, hc := connectortest.New(t, nil)
	c := New(github.New(hc, "", ""), hc, Config{Usage: true})
	if c.UsageEnabled() {
		t.Fatal("usage search must be off without a token")
	}
	counts, _, err := c.Usage(context.Background(), Needles{Repo: "a/b", Kinds: []string{KindMCP}})
	if err != nil || counts != nil {
		t.Fatalf("%v %v", counts, err)
	}
}
