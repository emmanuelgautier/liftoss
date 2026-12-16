// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

var reachNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func finding(rule, status string, dist *uuid.UUID, resolvedAt *time.Time) storage.Finding {
	return storage.Finding{Rule: rule, Status: status, Severity: "warning", Title: rule + " title",
		DistributionID: dist, ResolvedAt: resolvedAt, Detail: []byte(`{"fix":"do the fix"}`)}
}

func itemByKey(t *testing.T, r Reach, key string) ReachItem {
	t.Helper()
	for _, it := range r.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("no item %q in %v", key, keysOf(r))
	return ReachItem{}
}

func keysOf(r Reach) []string {
	out := []string{}
	for _, it := range r.Items {
		out = append(out, it.Key)
	}
	return out
}

// nonCatalog returns the keys of the items liftoss derives from data, leaving
// out the curated catalog that every project gets.
func nonCatalog(r Reach) []string {
	out := []string{}
	for _, it := range r.Items {
		if it.Source != SourceCatalog {
			out = append(out, it.Key)
		}
	}
	return out
}

// statusCounts counts the non-catalog items by status.
func statusCounts(r Reach) (open, done, dismissed int) {
	for _, it := range r.Items {
		if it.Source == SourceCatalog {
			continue
		}
		switch it.Status {
		case ReachDone:
			done++
		case ReachDismissed:
			dismissed++
		default:
			open++
		}
	}
	return
}

func TestBuildReachEmpty(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow})
	if r.Items == nil || r.Done != 0 || r.Dismissed != 0 || r.Open != len(r.Items) {
		t.Fatalf("nothing is done or dismissed yet: %+v", r)
	}
	if got := nonCatalog(r); len(got) != 0 {
		t.Fatalf("nothing collected yet means nothing derived from data: %v", got)
	}
	if r.Note == "" {
		t.Fatal("a project with nothing tracked must explain itself in note")
	}
}

func TestBuildReachFindingStatuses(t *testing.T) {
	d := uuid.New()
	recent, old := reachNow.AddDate(0, 0, -10), reachNow.AddDate(0, 0, -40)
	r := BuildReach(ReachInput{Now: reachNow, Findings: []storage.Finding{
		finding("github/description-missing", "open", &d, nil),
		finding("github/topics-missing", "dismissed", nil, nil),
		finding("npm/readme-missing", "resolved", &d, &recent),
		finding("pypi/readme-missing", "resolved", &d, &old),
	}})
	open := itemByKey(t, r, "finding:github/description-missing:"+d.String())
	if open.Status != "todo" || open.Kind != "auto" || open.Source != "finding" || open.How != "do the fix" {
		t.Fatalf("open finding: %+v", open)
	}
	if got := itemByKey(t, r, "finding:github/topics-missing:none").Status; got != "dismissed" {
		t.Fatalf("dismissed finding: %s", got)
	}
	if got := itemByKey(t, r, "finding:npm/readme-missing:"+d.String()).Status; got != "done" {
		t.Fatalf("recently resolved finding: %s", got)
	}
	for _, k := range keysOf(r) {
		if strings.Contains(k, "pypi/readme-missing") {
			t.Fatalf("a finding resolved 40 days ago must be omitted, got %s", k)
		}
	}
	if o, d, x := statusCounts(r); o != 1 || d != 1 || x != 1 || r.Open+r.Done+r.Dismissed != len(r.Items) {
		t.Fatalf("counts: open %d done %d dismissed %d, total %+v", o, d, x, r)
	}
}

func TestBuildReachKitUnknownIsTodo(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow, Checklist: []lint.ChecklistItem{
		{Registry: "dockerhub", Field: "categories", Label: "Categories", Status: lint.StatusUnknown},
		{Registry: "dockerhub", Field: "logo", Label: "Logo", Status: lint.StatusDone},
		{Registry: "snapcraft", Field: "contact", Label: "Contact", Status: lint.StatusTodo},
	}})
	if it := itemByKey(t, r, "kit:dockerhub:categories"); it.Status != "todo" || it.Kind != "manual" {
		t.Fatalf("unknown must be a manual todo, never done: %+v", it)
	}
	if got := itemByKey(t, r, "kit:dockerhub:logo").Status; got != "done" {
		t.Fatalf("done kit item: %s", got)
	}
	if got := itemByKey(t, r, "kit:snapcraft:contact").Status; got != "todo" {
		t.Fatalf("todo kit item: %s", got)
	}
}

func TestBuildReachCoverageGaps(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow, Coverage: Coverage{Gaps: []Gap{
		{Registry: "homebrew", Priority: PriorityRecommended, Kind: KindBinary, Reason: "a CLI needs it"},
		{Registry: "scoop", Priority: PriorityOptional, Kind: KindBinary, Reason: "popular on Windows"},
	}}})
	hb, sc := itemByKey(t, r, "coverage:homebrew"), itemByKey(t, r, "coverage:scoop")
	if hb.Impact != "medium" || sc.Impact != "low" || hb.Group != "distribution" || hb.Why != "a CLI needs it" || hb.Status != "todo" {
		t.Fatalf("gaps: %+v %+v", hb, sc)
	}
}

func TestBuildReachOrder(t *testing.T) {
	d := uuid.New()
	in := ReachInput{Now: reachNow,
		Findings: []storage.Finding{
			finding("github/topics-missing", "dismissed", nil, nil),
			finding("github/description-missing", "open", &d, nil),
		},
		Coverage: Coverage{Gaps: []Gap{
			{Registry: "scoop", Priority: PriorityOptional},
			{Registry: "homebrew", Priority: PriorityRecommended},
		}},
		Checklist: []lint.ChecklistItem{{Registry: "dockerhub", Field: "logo", Status: lint.StatusDone}},
	}
	want := []string{
		"finding:github/description-missing:" + d.String(), // open, high
		"coverage:homebrew",                  // open, medium
		"coverage:scoop",                     // open, low
		"kit:dockerhub:logo",                 // done
		"finding:github/topics-missing:none", // dismissed
	}
	first := nonCatalog(BuildReach(in))
	if strings.Join(first, "|") != strings.Join(want, "|") {
		t.Fatalf("order:\n got %v\nwant %v", first, want)
	}
	for i := 0; i < 5; i++ {
		if again := nonCatalog(BuildReach(in)); strings.Join(again, "|") != strings.Join(first, "|") {
			t.Fatalf("order is not deterministic: %v vs %v", first, again)
		}
	}
}

// TestRuleImpactCoversEveryRule fails when a listing rule is added to
// internal/lint without an entry in the checklist's impact table.
func TestRuleImpactCoversEveryRule(t *testing.T) {
	files, err := filepath.Glob("../lint/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("cannot read lint sources: %v", err)
	}
	literal := regexp.MustCompile(`\badd\(\w+,\s*(rl\.Registry\+)?"([a-z-]*/[a-z-]+)"`)
	var missing []string
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range literal.FindAllStringSubmatch(string(b), -1) {
			rule := m[2]
			if m[1] != "" { // "<registry>" + "/suffix"
				rule = "*" + rule
			}
			seen++
			if !hasRuleImpact(rule) {
				missing = append(missing, rule)
			}
		}
	}
	if seen < 40 {
		t.Fatalf("the rule scan found only %d rules: the pattern no longer matches lint's source", seen)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("rules without an entry in reachRules (reach_rules.go): %v", missing)
	}
}

func TestRuleImpactLookup(t *testing.T) {
	g, i, e := ruleImpact("github/description-missing")
	if g != "listing" || i != "high" || e != "minutes" {
		t.Fatalf("exact entry: %s %s %s", g, i, e)
	}
	g, i, _ = ruleImpact("npm/description-drift") // wildcard */description-drift
	if g != "listing" || i == "" {
		t.Fatalf("wildcard entry: %s %s", g, i)
	}
	g, i, e = ruleImpact("nosuch/rule")
	if g != "listing" || i != "low" || e != "hour" {
		t.Fatalf("default entry: %s %s %s", g, i, e)
	}
	if g, _, _ := ruleImpact("agent/skill-missing"); g != "discovery" {
		t.Fatalf("agent rules belong to discovery, got %s", g)
	}
}

func TestBuildReachState(t *testing.T) {
	d := uuid.New()
	r := BuildReach(ReachInput{Now: reachNow,
		Findings: []storage.Finding{finding("github/topics-missing", "open", &d, nil)},
		Coverage: Coverage{Gaps: []Gap{{Registry: "scoop", Priority: PriorityOptional}, {Registry: "homebrew", Priority: PriorityRecommended}}},
		Checklist: []lint.ChecklistItem{
			{Registry: "github", Field: "social_preview", Label: "Social preview", Status: lint.StatusUnknown},
			{Registry: "dockerhub", Field: "full_description", Label: "Overview", Status: lint.StatusTodo},
			{Registry: "dockerhub", Field: "description", Label: "Short description", Status: lint.StatusDone},
		},
		State: []storage.ReachState{
			{ItemKey: "kit:github:social_preview", Status: "done", Note: "uploaded"},
			{ItemKey: "kit:dockerhub:full_description", Status: "done", Note: "pasted"},
			{ItemKey: "kit:dockerhub:description", Status: "dismissed"},
			{ItemKey: "coverage:scoop", Status: "dismissed", Note: "not for Windows"},
			{ItemKey: "coverage:homebrew", Status: "done"},
			{ItemKey: "finding:github/topics-missing:" + d.String(), Status: "dismissed"},
			{ItemKey: "kit:gone:field", Status: "done"}, // orphan: nothing produces it any more
		},
	})
	cases := []struct{ key, status, note string }{
		{"kit:github:social_preview", "done", "uploaded"},           // liftoss cannot see it: the maintainer's word stands
		{"kit:dockerhub:full_description", "todo", "pasted"},        // liftoss can see it is not done: the check wins, the note stays
		{"kit:dockerhub:description", "done", ""},                   // the check passes: dismissing changes nothing
		{"coverage:scoop", "dismissed", "not for Windows"},          // not applicable
		{"coverage:homebrew", "todo", ""},                           // an automatic item cannot be ticked by hand
		{"finding:github/topics-missing:" + d.String(), "todo", ""}, // findings keep their own status
	}
	for _, c := range cases {
		it := itemByKey(t, r, c.key)
		if it.Status != c.status || it.Note != c.note {
			t.Errorf("%s: status %q note %q, want %q %q", c.key, it.Status, it.Note, c.status, c.note)
		}
	}
	if got := nonCatalog(r); len(got) != len(cases) {
		t.Fatalf("an orphan state must not create an item: %v", got)
	}
	if o, d, x := statusCounts(r); d != 2 || x != 1 || o != 3 {
		t.Fatalf("counts: open %d done %d dismissed %d", o, d, x)
	}
}

func TestCatalogValid(t *testing.T) {
	ids := map[string]bool{}
	hosts := map[string]bool{"github.com": true, "docs.github.com": true, "keepachangelog.com": true}
	typeSet := map[string]bool{"library": true, "cli": true, "desktop-app": true, "container": true, "mcp-server": true, "service": true}
	groups := map[string]bool{GroupListing: true, GroupDistribution: true, GroupDiscovery: true, GroupCommunity: true}
	if len(reachCatalog) < 8 {
		t.Fatalf("catalog has %d entries", len(reachCatalog))
	}
	for _, e := range reachCatalog {
		if e.ID == "" || ids[e.ID] {
			t.Errorf("empty or duplicate id %q", e.ID)
		}
		ids[e.ID] = true
		if !groups[e.Group] || (e.Impact != ImpactHigh && e.Impact != ImpactMedium && e.Impact != ImpactLow) ||
			(e.Effort != EffortMinutes && e.Effort != EffortHour && e.Effort != EffortDay) {
			t.Errorf("%s: bad group, impact or effort", e.ID)
		}
		if e.Title == "" || e.Why == "" || e.How == "" {
			t.Errorf("%s: title, why and how are required", e.ID)
		}
		for _, ty := range e.Types {
			if !typeSet[ty] {
				t.Errorf("%s: unknown type %q", e.ID, ty)
			}
		}
		if e.Link != "" {
			u, err := url.Parse(e.Link)
			if err != nil || u.Scheme != "https" || !hosts[u.Host] {
				t.Errorf("%s: link %q must be https on an allowed host", e.ID, e.Link)
			}
		}
	}
}

func hasKey(r Reach, key string) bool {
	for _, it := range r.Items {
		if it.Key == key {
			return true
		}
	}
	return false
}

func TestBuildReachTypes(t *testing.T) {
	declared := BuildReach(ReachInput{Now: reachNow, Types: []string{"container"}})
	if !hasKey(declared, "catalog:tag-hygiene") || hasKey(declared, "catalog:release-binaries") || !hasKey(declared, "catalog:awesome-lists") {
		t.Fatalf("declared container: %v", keysOf(declared))
	}
	if strings.Join(declared.Types, ",") != "container" || strings.Contains(declared.Note, "inferred") {
		t.Fatalf("declared types are reported as declared: %+v", declared)
	}
	cli := BuildReach(ReachInput{Now: reachNow, Types: []string{"cli"}})
	if !hasKey(cli, "catalog:release-binaries") || hasKey(cli, "catalog:tag-hygiene") {
		t.Fatalf("declared cli: %v", keysOf(cli))
	}

	inferred := BuildReach(ReachInput{Now: reachNow, Coverage: Coverage{Kinds: []string{KindContainer}}})
	if !hasKey(inferred, "catalog:tag-hygiene") || strings.Join(inferred.Types, ",") != KindContainer || !strings.Contains(inferred.Note, "inferred") {
		t.Fatalf("inferred container: %+v", inferred)
	}
	if bin := BuildReach(ReachInput{Now: reachNow, Coverage: Coverage{Kinds: []string{KindBinary}}}); !hasKey(bin, "catalog:release-binaries") {
		t.Fatalf("an inferred binary is a program: %v", keysOf(bin))
	}

	unknown := BuildReach(ReachInput{Now: reachNow})
	if hasKey(unknown, "catalog:tag-hygiene") || hasKey(unknown, "catalog:release-binaries") || !hasKey(unknown, "catalog:awesome-lists") {
		t.Fatalf("with no type known only the general entries apply: %v", keysOf(unknown))
	}
}

func TestBuildReachSkipAndCatalogState(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow,
		Skip:      []string{"catalog:launch-post", "kit:dockerhub:logo", "catalog:no-such-entry"},
		Checklist: []lint.ChecklistItem{{Registry: "dockerhub", Field: "logo", Label: "Logo", Status: lint.StatusDone}},
		State: []storage.ReachState{
			{ItemKey: "catalog:changelog", Status: "done", Note: "CHANGELOG.md"},
			{ItemKey: "catalog:good-first-issues", Status: "dismissed", Note: "no contributors wanted"},
		},
	})
	if it := itemByKey(t, r, "catalog:launch-post"); it.Status != "dismissed" || it.Note != SkippedNote || !it.SkippedInManifest() {
		t.Fatalf("skipped item: %+v", it)
	}
	if it := itemByKey(t, r, "kit:dockerhub:logo"); it.Status != "done" || it.SkippedInManifest() {
		t.Fatalf("a skip never hides a check that passes: %+v", it)
	}
	if hasKey(r, "catalog:no-such-entry") {
		t.Fatal("a skip that matches nothing creates nothing")
	}
	if it := itemByKey(t, r, "catalog:changelog"); it.Status != "done" || it.Note != "CHANGELOG.md" || it.Kind != "manual" || it.Source != "catalog" {
		t.Fatalf("catalog item ticked by hand: %+v", it)
	}
	if it := itemByKey(t, r, "catalog:good-first-issues"); it.Status != "dismissed" || it.SkippedInManifest() {
		t.Fatalf("catalog item dismissed by hand: %+v", it)
	}
}

// A kit field liftoss can see is checked automatically: a maintainer can
// neither tick nor untick it. Only a field it cannot see is ticked by hand.
func TestBuildReachKitKind(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow, Checklist: []lint.ChecklistItem{
		{Registry: "github", Field: "social_preview", Label: "Social preview", Status: lint.StatusUnknown},
		{Registry: "github", Field: "topics", Label: "Topics", Status: lint.StatusTodo},
		{Registry: "github", Field: "description", Label: "Description", Status: lint.StatusDone},
	}})
	for key, want := range map[string]string{
		"kit:github:social_preview": ReachManual,
		"kit:github:topics":         ReachAuto,
		"kit:github:description":    ReachAuto,
	} {
		if got := itemByKey(t, r, key).Kind; got != want {
			t.Errorf("%s: kind %q, want %q", key, got, want)
		}
	}
}

// The types shown are the ones the catalog is filtered with, so a user can
// copy them into reach.types.
func TestBuildReachInferredTypesAreManifestTypes(t *testing.T) {
	r := BuildReach(ReachInput{Now: reachNow, Coverage: Coverage{Kinds: []string{KindBinary, KindMCPServer}}})
	if got := strings.Join(r.Types, ","); got != "cli,desktop-app,mcp-server" {
		t.Fatalf("inferred types: %q", got)
	}
}
