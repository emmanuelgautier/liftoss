// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors/agent"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/connectors/mcp"
	"github.com/emmanuelgautier/liftoss/internal/connectors/npm"
	"github.com/emmanuelgautier/liftoss/internal/connectors/pypi"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

const (
	agentManifest = "version: 1\nmcp:\n  tools_file: docs/tools.json\n"
	agentTools    = `{"tools":[{"name":"run","inputSchema":{"type":"object"}},{"name":"search_widgets","description":"Search the widget catalog by text and return the matches.","annotations":{"readOnlyHint":true}}]}`
	agentTree     = `{"tree":[{"path":"server.json","type":"blob"},{"path":"src/main.go","type":"blob"}]}`
)

func agentSet(t *testing.T, withMCPEntry bool) (*all.Set, *connectortest.Server) {
	t.Helper()
	routes := map[string]connectortest.Route{
		"/repos/acme/widget":                              {File: "../connectors/github/testdata/repo.json"},
		"/repos/acme/widget/releases?per_page=100&page=1": {File: "../connectors/github/testdata/releases.json"},
		"/repos/acme/widget/contents/.liftoss.yaml":       {Body: agentManifest},
		"/repos/acme/widget/contents/docs/tools.json":     {Body: agentTools},
		"/repos/acme/widget/git/trees/HEAD?recursive=1":   {Body: agentTree},
		"/repos/lists/mcp/contents/README.md":             {Body: "- [Other](https://github.com/acme/other) - not this one"},
		"/api/v1/search?query=widget":                     {Body: `{"results":[]}`},
		"/api/v1/search?query=acme+widget":                {Body: `{"results":[]}`},
		"/is-number":                                      {File: "../connectors/npm/testdata/is-number.json"},
		"/is-number-mcp":                                  {Body: `{"name":"is-number-mcp","repository":{"url":"git+https://github.com/someone/else.git"}}`},
	}
	if withMCPEntry {
		routes["/v0/servers/io.github.acme%2Fwidget-mcp/versions/latest"] = connectortest.Route{File: "../connectors/mcp/testdata/server.json"}
	}
	srv, hc := connectortest.New(t, routes)
	gh := github.New(hc, srv.URL, "")
	return &all.Set{
		HTTP: hc, GitHub: gh, NPM: npm.New(hc, srv.URL, srv.URL), PyPI: pypi.New(hc, srv.URL, srv.URL, false), MCP: mcp.New(hc, srv.URL),
		Agent: agent.New(gh, hc, agent.Config{Context7URL: srv.URL, Lists: []agent.List{{Name: "list", Repo: "lists/mcp", Path: "README.md", Kinds: []string{agent.KindMCP}}}}),
	}, srv
}

func mustSet(s *all.Set, _ *connectortest.Server) *all.Set { return s }

func TestCollectAgentChecks(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	c := &Collector{Store: st, Set: mustSet(agentSet(t, true)), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now}
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	reg, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "mcp", Identifier: "io.github.acme/widget-mcp", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []storage.Distribution{reg, ds[0]} {
		if err := c.Collect(ctx, sc, job(t, id.ID)); err != nil {
			t.Fatal(err)
		}
	}
	ls, _ := st.LatestListings(ctx, sc, p.ID)
	var gh string
	for _, l := range ls {
		if l.DistributionID == ds[0].ID {
			gh = strings.ReplaceAll(string(l.Data), " ", "") // jsonb pads its output
		}
	}
	for _, want := range []string{`"agent"`, `"kinds":["mcp"]`, `"server.json":true`, `"mcp_tools"`, `"read_only_hint":true`} {
		if !strings.Contains(gh, want) {
			t.Fatalf("%s missing from the GitHub listing: %s", want, gh)
		}
	}
	fs, err := st.ListFindings(ctx, sc, p.ID, "lint", "open")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		got[f.Rule] = true
	}
	for _, rule := range []string{"mcp-tools/description-missing", "agent/lists-missing", "agent/instructions-missing"} {
		if !got[rule] {
			t.Errorf("%s not reported: %v", rule, got)
		}
	}
}

func TestLookalikesAreCheckedWeekly(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	set, srv := agentSet(t, true)
	c := &Collector{Store: st, Set: set, Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now}
	if _, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "mcp", Identifier: "io.github.acme/widget-mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	pkg, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "npm", Identifier: "is-number", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Collect(ctx, sc, job(t, pkg.ID)); err != nil {
		t.Fatal(err)
	}
	fs, _ := st.ListFindings(ctx, sc, p.ID, "security", "open")
	var found *storage.Finding
	for i, f := range fs {
		if f.Rule == "lookalikes/found" {
			found = &fs[i]
		}
	}
	if found == nil || !strings.Contains(string(found.Detail), "is-number-mcp") {
		t.Fatalf("the look-alike package must be reported: %+v", fs)
	}
	lookups := func() int {
		n := 0
		for _, r := range srv.Hits() {
			if r.URL.Path == "/is-number-mcp" {
				n++
			}
		}
		return n
	}
	before := lookups()
	// The next collection reuses the result instead of looking again...
	if err := c.Collect(ctx, sc, job(t, pkg.ID)); err != nil {
		t.Fatal(err)
	}
	if lookups() != before {
		t.Fatalf("look-alikes are checked weekly: %d lookups became %d", before, lookups())
	}
	fs, _ = st.ListFindings(ctx, sc, p.ID, "security", "open")
	still := false
	for _, f := range fs {
		still = still || f.Rule == "lookalikes/found"
	}
	if !still {
		t.Fatal("the result is carried over until the next check")
	}
	// ...a week later it looks again.
	c.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if err := c.Collect(ctx, sc, job(t, pkg.ID)); err != nil {
		t.Fatal(err)
	}
	if lookups() != before+1 {
		t.Fatalf("a week later: %d lookups", lookups())
	}
}

func TestDelistingThroughCollection(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	listed := &Collector{Store: st, Set: mustSet(agentSet(t, true)), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now, Notifier: n}
	gone := &Collector{Store: st, Set: mustSet(agentSet(t, false)), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now, Notifier: n}
	d, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "mcp", Identifier: "io.github.acme/widget-mcp", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// Never listed: a 404 is not an alert.
	if err := gone.Collect(ctx, sc, job(t, d.ID)); err != nil {
		t.Fatal(err)
	}
	if err := gone.Collect(ctx, sc, job(t, d.ID)); err != nil || len(got.titles()) != 0 {
		t.Fatalf("%v %v", err, got.titles())
	}
	if err := listed.Collect(ctx, sc, job(t, d.ID)); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := gone.Collect(ctx, sc, job(t, d.ID)); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "no longer listed") {
		t.Fatalf("one announcement after the second miss: %v", titles)
	}
}
