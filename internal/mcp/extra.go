// SPDX-License-Identifier: AGPL-3.0-only

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/emmanuelgautier/liftoss/internal/lint"
)

// addExtras registers the tools that look across a workspace or a
// project's listings, and the resources.
func addExtras(s *sdk.Server, t tools, ro *sdk.ToolAnnotations) {
	sdk.AddTool(s, &sdk.Tool{Name: "list_alerts", Annotations: ro,
		Description: "Open security alerts across every project of the workspace (possible account takeovers, provenance regressions, vulnerable versions), " +
			"most severe first, each with its project. Use security_findings for one project, including resolved ones."}, t.listAlerts)
	sdk.AddTool(s, &sdk.Tool{Name: "suggest_tags", Annotations: ro,
		Description: "Keywords for a project's registry listings, taken only from tags the project already uses somewhere (GitHub topics and the other listings): " +
			"the shared set, and per registry what is missing there within its limit. liftoss never invents a keyword."}, t.suggestTags)
	sdk.AddTool(s, &sdk.Tool{Name: "get_listing", Annotations: ro,
		Description: "The listing kit of a project: ready-to-paste snippets for the files that feed each registry (package.json, pyproject.toml, Dockerfile labels…) " +
			"and the checklist of fields that can only be set on registry websites, with whether each one already matches."}, t.getListing)

	json := "application/json"
	s.AddResource(&sdk.Resource{URI: projectsURI, Name: "projects", MIMEType: json,
		Description: "The projects tracked in this workspace."}, t.readProjects)
	s.AddResourceTemplate(&sdk.ResourceTemplate{URITemplate: overviewTemplate, Name: "project-overview", MIMEType: json,
		Description: "Cross-registry totals and per-registry metrics of a project, with data quality notes (same content as get_project_stats)."},
		t.readOverview)
}

// registryGitHub names the GitHub listing, the reference for the others.
const registryGitHub = "github"

const (
	projectsURI      = "liftoss://projects"
	overviewTemplate = "liftoss://projects/{project}/overview"
)

func (t tools) readProjects(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	_, out, err := t.listProjects(ctx, nil, empty{})
	if err != nil {
		return nil, err
	}
	return jsonResource(req.Params.URI, out)
}

func (t tools) readOverview(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	uri := req.Params.URI
	slug, ok := strings.CutPrefix(uri, "liftoss://projects/")
	if !ok {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	slug, ok = strings.CutSuffix(slug, "/overview")
	if !ok || slug == "" || strings.Contains(slug, "/") {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	_, out, err := t.projectStats(ctx, nil, projectInput{Project: slug})
	if errors.Is(err, ErrProjectNotFound) {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	return jsonResource(uri, out)
}

func jsonResource(uri string, v any) (*sdk.ReadResourceResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(b)}}}, nil
}

// --- list_alerts ---------------------------------------------------------------

type alertsInput struct {
	Severity string `json:"severity,omitempty" jsonschema:"only this severity or worse: critical, high, medium, low or info (default: all)"`
}

// Alert is an open security finding with the project it belongs to.
type Alert struct {
	Project string `json:"project"`
	Finding
}

type alertsOutput struct {
	Alerts []Alert `json:"alerts"`
	// Projects counts the projects that were checked.
	Projects int    `json:"projects_checked"`
	Note     string `json:"note,omitempty"`
}

var severityOrder = []string{"critical", "high", "medium", "low", "info"}

func severityRank(s string) int {
	for i, v := range severityOrder {
		if v == s {
			return i
		}
	}
	return len(severityOrder)
}

func (t tools) listAlerts(ctx context.Context, _ *sdk.CallToolRequest, in alertsInput) (*sdk.CallToolResult, alertsOutput, error) {
	worst := len(severityOrder) - 1
	if in.Severity != "" {
		if worst = severityRank(in.Severity); worst >= len(severityOrder) {
			return nil, alertsOutput{}, fmt.Errorf("severity must be one of %s", strings.Join(severityOrder, ", "))
		}
	}
	ps, err := t.b.ListProjects(ctx)
	if err != nil {
		return nil, alertsOutput{}, err
	}
	out := alertsOutput{Alerts: []Alert{}, Projects: len(ps)}
	for _, p := range ps {
		fs, err := t.b.Findings(ctx, p.Slug, "security", "open")
		if err != nil {
			return nil, alertsOutput{}, fmt.Errorf("project %s: %w", p.Slug, err)
		}
		for _, f := range fs {
			if severityRank(f.Severity) <= worst {
				out.Alerts = append(out.Alerts, Alert{Project: p.Slug, Finding: f})
			}
		}
	}
	sort.SliceStable(out.Alerts, func(i, j int) bool {
		a, b := out.Alerts[i], out.Alerts[j]
		if ra, rb := severityRank(a.Severity), severityRank(b.Severity); ra != rb {
			return ra < rb
		}
		return a.LastSeen.After(b.LastSeen)
	})
	if len(out.Alerts) == 0 {
		out.Note = "no open alert. Security checks run after each collection; a distribution not collected yet has not been checked, " +
			"and facts a registry does not publish are never reported."
	}
	return nil, out, nil
}

// --- suggest_tags --------------------------------------------------------------

// githubTopicLimit is how many topics GitHub allows on a repository.
const githubTopicLimit = 20

// Tag is a keyword the project already uses, and where.
type Tag struct {
	Tag string `json:"tag"`
	// Sources are the listings that carry it ("github", "npm:x"…).
	Sources []string `json:"sources"`
}

// RegistryTags is what one listing has and could add.
type RegistryTags struct {
	Registry   string   `json:"registry"`
	Identifier string   `json:"identifier"`
	Current    []string `json:"current"`
	// Add are suggested tags this listing lacks, within its keyword limit.
	Add []string `json:"add"`
	// Limit is the registry's keyword limit (0: none known).
	Limit int `json:"limit"`
}

type tagsOutput struct {
	Project    string         `json:"project"`
	Tags       []Tag          `json:"tags"`
	Registries []RegistryTags `json:"registries"`
	Note       string         `json:"note"`
}

func normTagName(s string) string {
	return strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(strings.TrimSpace(s)))
}

func (t tools) suggestTags(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, tagsOutput, error) {
	ls, err := t.b.Listings(ctx, in.Project)
	if err != nil {
		return nil, tagsOutput{}, err
	}
	out := tagsOutput{Project: in.Project, Tags: []Tag{}, Registries: []RegistryTags{},
		Note: "Only tags already used by one of the project's listings are suggested, most shared first, GitHub topics winning ties. " +
			"Check that each one describes the project; liftoss does not read its README."}

	byTag := map[string]*Tag{}
	var order []string
	for _, l := range ls {
		src := l.Registry
		if l.Registry != registryGitHub {
			src += ":" + l.Identifier
		}
		seen := map[string]bool{}
		for _, k := range l.Listing.Keywords {
			n := normTagName(k)
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			tg := byTag[n]
			if tg == nil {
				tg = &Tag{Tag: n, Sources: []string{}}
				byTag[n] = tg
				order = append(order, n)
			}
			tg.Sources = append(tg.Sources, src)
		}
	}
	github := func(tg *Tag) bool {
		for _, s := range tg.Sources {
			if s == registryGitHub {
				return true
			}
		}
		return false
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := byTag[order[i]], byTag[order[j]]
		if len(a.Sources) != len(b.Sources) {
			return len(a.Sources) > len(b.Sources)
		}
		return github(a) && !github(b)
	})
	for _, n := range order {
		out.Tags = append(out.Tags, *byTag[n])
	}
	if len(out.Tags) == 0 {
		out.Note = "no listing carries a keyword yet: nothing to suggest. Add topics on GitHub first, or tags in .liftoss.yaml."
		return nil, out, nil
	}
	if len(out.Tags) > githubTopicLimit {
		out.Note += fmt.Sprintf(" GitHub allows %d topics: the list is longer, keep the most shared.", githubTopicLimit)
	}

	for _, l := range ls {
		limit, ok := lint.KeywordLimit(l.Registry)
		if !ok {
			continue
		}
		have := map[string]bool{}
		for _, k := range l.Listing.Keywords {
			have[normTagName(k)] = true
		}
		rt := RegistryTags{Registry: l.Registry, Identifier: l.Identifier, Current: append([]string{}, l.Listing.Keywords...), Add: []string{}, Limit: limit}
		room := -1 // no limit
		if limit > 0 {
			room = max(limit-len(l.Listing.Keywords), 0)
		}
		for _, n := range order {
			if room == 0 {
				break
			}
			if have[n] {
				continue
			}
			rt.Add = append(rt.Add, n)
			if room > 0 {
				room--
			}
		}
		out.Registries = append(out.Registries, rt)
	}
	return nil, out, nil
}

// --- get_listing ---------------------------------------------------------------

func (t tools) getListing(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, lint.Kit, error) {
	k, err := t.b.ListingKit(ctx, in.Project)
	if err == nil {
		if k.Snippets == nil {
			k.Snippets = []lint.Snippet{}
		}
		if k.Checklist == nil {
			k.Checklist = []lint.ChecklistItem{}
		}
	}
	return nil, k, err
}
