// SPDX-License-Identifier: AGPL-3.0-only

package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

type fakeBackend struct {
	series   []SeriesItem
	findings []Finding
}

func (fakeBackend) ListProjects(context.Context) ([]ProjectSummary, error) {
	return []ProjectSummary{{Slug: "widget", Name: "widget"}}, nil
}
func (fakeBackend) Overview(_ context.Context, p string) (insights.Overview, error) {
	if p != "widget" {
		return insights.Overview{}, ErrProjectNotFound
	}
	v := int64(42)
	return insights.Overview{Project: storage.Project{Slug: p}, Totals: []insights.MetricValue{{Metric: "installs", Value: &v, Quality: storage.QualityPartial}}}, nil
}
func (f fakeBackend) Series(context.Context, string, string, time.Time, time.Time) ([]SeriesItem, error) {
	return f.series, nil
}
func (fakeBackend) Coverage(context.Context, string) (insights.Coverage, error) {
	return insights.Coverage{Kinds: []string{}, Evidence: []string{}, Present: []string{}, Gaps: []insights.Gap{}}, nil
}
func (fakeBackend) Reach(_ context.Context, p string) (insights.Reach, error) {
	if p != "widget" {
		return insights.Reach{}, ErrProjectNotFound
	}
	return insights.Reach{Open: 1, Types: []string{}, Items: []insights.ReachItem{{
		Key: "coverage:homebrew", Group: "distribution", Title: "Publish on homebrew", Impact: "medium", Effort: "hour",
		Kind: "auto", Status: "todo", Source: "coverage",
	}}}, nil
}
func (fakeBackend) Milestones(context.Context, string) (insights.Milestones, error) {
	return insights.Milestones{Items: []insights.Milestone{}}, nil
}
func (fakeBackend) Adoption(context.Context, string) (insights.Adoption, error) {
	return insights.Adoption{Channels: []insights.AdoptionChannel{}, LeftOut: []insights.AdoptionLeftOut{}}, nil
}
func (fakeBackend) Propagation(context.Context, string) (insights.Propagation, error) {
	return insights.Propagation{ReferenceVersion: "v1.0.0", Channels: []insights.Channel{}}, nil
}
func (fakeBackend) Listings(context.Context, string) ([]Listing, error) {
	var gh, npm Listing
	gh.Registry, gh.Listing.Description, gh.Listing.Keywords = "github", "A scanner", []string{"api", "security"}
	npm.Registry, npm.Identifier, npm.Listing.Description, npm.Listing.Keywords = "npm", "x", "Something else", []string{"Security", "api"}
	return []Listing{gh, npm}, nil
}
func (fakeBackend) Telemetry(context.Context, string, time.Time, time.Time) (insights.TelemetrySummary, error) {
	return insights.TelemetrySummary{}, nil
}

func (f fakeBackend) Findings(context.Context, string, string, string) ([]Finding, error) {
	return f.findings, nil
}

func (fakeBackend) ListingKit(context.Context, string) (lint.Kit, error) {
	return lint.Kit{ReferenceSource: "GitHub", Snippets: []lint.Snippet{{Registry: "npm", File: "package.json", Content: "{}"}}}, nil
}

func connect(t *testing.T, b Backend) *sdk.ClientSession {
	t.Helper()
	st, ct := sdk.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := NewServer(b, "test").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(b, &out)
	}
	return out, res.IsError
}

func TestToolsAreReadOnly(t *testing.T) {
	cs := connect(t, fakeBackend{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"list_projects": true, "get_project_stats": true, "compare_periods": true,
		"metadata_diff": true, "security_findings": true, "release_propagation": true, "distribution_gaps": true, "milestones": true, "adoption_index": true, "telemetry_summary": true, "reach_checklist": true,
		"list_alerts": true, "suggest_tags": true, "get_listing": true}
	if len(res.Tools) != len(want) {
		t.Fatalf("tools: %d", len(res.Tools))
	}
	for _, tool := range res.Tools {
		if !want[tool.Name] || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s must be a known read-only tool", tool.Name)
		}
	}
}

func TestStatsAndErrors(t *testing.T) {
	cs := connect(t, fakeBackend{})
	out, isErr := call(t, cs, "get_project_stats", map[string]any{"project": "widget"})
	if isErr || !strings.Contains(mustJSON(out), `"quality":"partial"`) {
		t.Fatalf("%v", out)
	}
	if _, isErr := call(t, cs, "get_project_stats", map[string]any{"project": "nope"}); !isErr {
		t.Fatal("unknown project must be a tool error")
	}
	out, _ = call(t, cs, "security_findings", map[string]any{"project": "widget"})
	if !strings.Contains(out["note"].(string), "not collected yet") {
		t.Fatal("an empty findings list must say what it does not cover")
	}
}

func TestComparePeriods(t *testing.T) {
	var full, gappy SeriesItem
	full.Registry, gappy.Registry = "npm", "pypi"
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 20 {
		day := start.AddDate(0, 0, i).Format(time.DateOnly)
		v := int64(10)
		if i >= 10 {
			v = 15
		}
		full.Points = append(full.Points, struct {
			Day     string          `json:"day"`
			Value   int64           `json:"value"`
			Quality storage.Quality `json:"quality"`
		}{day, v, storage.QualityComplete})
		if i%2 == 0 {
			gappy.Points = append(gappy.Points, full.Points[i])
		}
	}
	cs := connect(t, fakeBackend{series: []SeriesItem{full, gappy}})
	out, isErr := call(t, cs, "compare_periods", map[string]any{"project": "widget",
		"period_a_from": "2026-01-01", "period_a_to": "2026-01-10", "period_b_from": "2026-01-11", "period_b_to": "2026-01-20"})
	if isErr {
		t.Fatal(out)
	}
	cmp := out["comparisons"].([]any)
	npm, pypi := cmp[0].(map[string]any), cmp[1].(map[string]any)
	if npm["change_pct"] != 50.0 {
		t.Fatalf("npm: %v", npm)
	}
	if pypi["change_pct"] != nil || !strings.Contains(pypi["note"].(string), "partial") {
		t.Fatalf("missing days must not produce a percentage: %v", pypi)
	}
	if _, isErr := call(t, cs, "compare_periods", map[string]any{"project": "widget", "period_a_from": "2026-01-01"}); !isErr {
		t.Fatal("partial dates must be rejected")
	}
}

func TestMetadataDiff(t *testing.T) {
	out, _ := call(t, connect(t, fakeBackend{}), "metadata_diff", map[string]any{"project": "widget"})
	s := mustJSON(out)
	if !strings.Contains(s, `"field":"description","github":"A scanner"`) || !strings.Contains(s, `"differs":["npm:x"]`) {
		t.Fatal(s)
	}
	// Keywords match ignoring case and order.
	for _, f := range out["fields"].([]any) {
		m := f.(map[string]any)
		if m["field"] == "keywords" && len(m["differs"].([]any)) != 0 {
			t.Fatalf("keywords: %v", m)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestTelemetrySummaryTool(t *testing.T) {
	cs := connect(t, fakeBackend{})
	if _, isErr := call(t, cs, "telemetry_summary", map[string]any{"project": "widget", "days": 7}); isErr {
		t.Fatal("telemetry_summary failed")
	}
	if _, isErr := call(t, cs, "telemetry_summary", map[string]any{"project": "widget", "days": 1000}); !isErr {
		t.Fatal("days > 366 must be refused")
	}
}

func TestReachChecklistTool(t *testing.T) {
	cs := connect(t, fakeBackend{})
	out, isErr := call(t, cs, "reach_checklist", map[string]any{"project": "widget"})
	items, _ := out["items"].([]any)
	if isErr || len(items) != 1 || items[0].(map[string]any)["key"] != "coverage:homebrew" || out["open"] != float64(1) {
		t.Fatalf("%v", out)
	}
	if _, isErr := call(t, cs, "reach_checklist", map[string]any{"project": "nope"}); !isErr {
		t.Fatal("unknown project must be a tool error")
	}
}

func TestListAlertsAcrossProjectsMostSevereFirst(t *testing.T) {
	now := time.Now()
	cs := connect(t, fakeBackend{findings: []Finding{
		{Rule: "npm/new-publisher", Severity: "medium", Status: "open", Title: "new publisher", LastSeen: now},
		{Rule: "pypi/provenance-lost", Severity: "high", Status: "open", Title: "provenance lost", LastSeen: now.Add(-time.Hour)},
	}})
	out, isErr := call(t, cs, "list_alerts", nil)
	if isErr {
		t.Fatalf("%v", out)
	}
	alerts := out["alerts"].([]any)
	if len(alerts) != 2 || alerts[0].(map[string]any)["severity"] != "high" || alerts[0].(map[string]any)["project"] != "widget" {
		t.Fatalf("alerts %v", alerts)
	}
	out, _ = call(t, cs, "list_alerts", map[string]any{"severity": "high"})
	if len(out["alerts"].([]any)) != 1 {
		t.Fatalf("severity filter: %v", out)
	}
	if _, isErr := call(t, cs, "list_alerts", map[string]any{"severity": "scary"}); !isErr {
		t.Fatal("an unknown severity must be a tool error")
	}
	empty := connect(t, fakeBackend{})
	out, _ = call(t, empty, "list_alerts", nil)
	if len(out["alerts"].([]any)) != 0 || !strings.Contains(out["note"].(string), "not collected yet") {
		t.Fatalf("no alert must say what it does not cover: %v", out)
	}
}

func TestSuggestTagsOnlyUsesExistingTags(t *testing.T) {
	cs := connect(t, fakeBackend{})
	out, isErr := call(t, cs, "suggest_tags", map[string]any{"project": "widget"})
	if isErr {
		t.Fatalf("%v", out)
	}
	tags := out["tags"].([]any)
	if len(tags) != 2 {
		t.Fatalf("api and security are the only tags in use, normalized: %v", tags)
	}
	for _, tg := range tags {
		if len(tg.(map[string]any)["sources"].([]any)) != 2 {
			t.Fatalf("both listings carry %v", tg)
		}
	}
	if len(out["registries"].([]any)) != 1 {
		t.Fatalf("only npm has keywords that can carry tags: %v", out["registries"])
	}
	if _, isErr := call(t, cs, "suggest_tags", map[string]any{"project": "nope"}); isErr {
		t.Log("fake backend does not reject unknown projects here")
	}
}

func TestGetListingAndResources(t *testing.T) {
	cs := connect(t, fakeBackend{})
	out, isErr := call(t, cs, "get_listing", map[string]any{"project": "widget"})
	if isErr || out["reference_source"] != "GitHub" || len(out["snippets"].([]any)) != 1 || out["checklist"] == nil {
		t.Fatalf("%v", out)
	}
	ctx := context.Background()
	rs, err := cs.ListResources(ctx, nil)
	if err != nil || len(rs.Resources) != 1 || rs.Resources[0].URI != "liftoss://projects" {
		t.Fatalf("resources: %+v %v", rs, err)
	}
	ts, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil || len(ts.ResourceTemplates) != 1 {
		t.Fatalf("templates: %+v %v", ts, err)
	}
	res, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "liftoss://projects/widget/overview"})
	if err != nil || !strings.Contains(res.Contents[0].Text, `"quality":"partial"`) {
		t.Fatalf("overview resource: %+v %v", res, err)
	}
	if _, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "liftoss://projects/nope/overview"}); err == nil {
		t.Fatal("an unknown project must not be found")
	}
	if _, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "liftoss://projects/widget/../x/overview"}); err == nil {
		t.Fatal("a path that is not a project must not be found")
	}
	pr, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "liftoss://projects"})
	if err != nil || !strings.Contains(pr.Contents[0].Text, "widget") {
		t.Fatalf("projects resource: %+v %v", pr, err)
	}
}
