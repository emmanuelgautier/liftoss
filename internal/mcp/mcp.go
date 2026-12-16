// SPDX-License-Identifier: AGPL-3.0-only

// Package mcp is liftoss's Model Context Protocol server. Its tools are
// read-only views of one workspace: projects, stats, period comparisons,
// listing differences, security findings and release propagation.
//
// The tools run over a Backend: StoreBackend reads the database in-process
// (the /mcp endpoint of `serve api`, scoped to the caller's workspace), and
// HTTPBackend calls a liftoss server's REST API with an API key (`liftoss
// mcp` over stdio). Outputs never contain credentials or verification
// tokens.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// ProjectSummary is a project as list_projects returns it.
type ProjectSummary struct {
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	RepoURL           string `json:"repo_url"`
	Visibility        string `json:"visibility"`
	OwnershipVerified bool   `json:"ownership_verified"`
}

// SeriesItem is one distribution's daily values.
type SeriesItem struct {
	DistributionID uuid.UUID `json:"distribution_id"`
	Registry       string    `json:"registry"`
	Identifier     string    `json:"identifier"`
	Points         []struct {
		Day     string          `json:"day"`
		Value   int64           `json:"value"`
		Quality storage.Quality `json:"quality"`
	} `json:"points"`
}

// Listing is a distribution's latest normalized listing.
type Listing struct {
	Registry   string `json:"registry"`
	Identifier string `json:"identifier"`
	Listing    struct {
		Description   string   `json:"description"`
		Keywords      []string `json:"keywords"`
		Homepage      string   `json:"homepage"`
		RepositoryURL string   `json:"repository_url"`
		License       string   `json:"license"`
		LatestVersion string   `json:"latest_version"`
	} `json:"listing"`
}

// Finding is a lint or security finding.
type Finding struct {
	Rule     string    `json:"rule"`
	Category string    `json:"category"`
	Severity string    `json:"severity"`
	Status   string    `json:"status"`
	Title    string    `json:"title"`
	LastSeen time.Time `json:"last_seen_at"`
	// Detail is the rule's output: registry, evidence and, for security
	// findings, the advice (public facts only, never secrets).
	Detail json.RawMessage `json:"detail,omitempty"`
}

// Backend is where the tools read from. Every method is scoped to one
// workspace by construction.
type Backend interface {
	ListProjects(ctx context.Context) ([]ProjectSummary, error)
	Overview(ctx context.Context, project string) (insights.Overview, error)
	Series(ctx context.Context, project, metric string, from, to time.Time) ([]SeriesItem, error)
	Propagation(ctx context.Context, project string) (insights.Propagation, error)
	Coverage(ctx context.Context, project string) (insights.Coverage, error)
	Reach(ctx context.Context, project string) (insights.Reach, error)
	Milestones(ctx context.Context, project string) (insights.Milestones, error)
	Adoption(ctx context.Context, project string) (insights.Adoption, error)
	Listings(ctx context.Context, project string) ([]Listing, error)
	Findings(ctx context.Context, project, category, status string) ([]Finding, error)
	Telemetry(ctx context.Context, project string, from, to time.Time) (insights.TelemetrySummary, error)
	ListingKit(ctx context.Context, project string) (lint.Kit, error)
}

// NewServer builds an MCP server exposing the read-only tools over b.
func NewServer(b Backend, version string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "liftoss", Title: "liftoss", Version: version}, &sdk.ServerOptions{
		Instructions: "Read-only adoption data for the open-source projects of one liftoss workspace. " +
			"Numbers with quality partial/estimated/unavailable must be reported with their note; never fill in missing values.",
	})
	t := tools{b: b}
	ro := &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	sdk.AddTool(s, &sdk.Tool{Name: "list_projects", Annotations: ro,
		Description: "List the projects tracked in this workspace (slug, name, repository, visibility, ownership verification)."}, t.listProjects)
	sdk.AddTool(s, &sdk.Tool{Name: "get_project_stats", Annotations: ro,
		Description: "Cross-registry totals (installs, 30-day downloads, stars, dependents) and per-registry metrics of a project, with data quality notes."}, t.projectStats)
	sdk.AddTool(s, &sdk.Tool{Name: "compare_periods", Annotations: ro,
		Description: "Compare a daily metric (default downloads) between two periods, per registry. By default compares the last N days (default 30) with the N days before."}, t.comparePeriods)
	sdk.AddTool(s, &sdk.Tool{Name: "metadata_diff", Annotations: ro,
		Description: "Compare description, keywords, homepage and license of each registry listing with the GitHub repository."}, t.metadataDiff)
	sdk.AddTool(s, &sdk.Tool{Name: "security_findings", Annotations: ro,
		Description: "Security findings of a project (publishing hygiene, provenance, vulnerable versions)."}, t.securityFindings)
	sdk.AddTool(s, &sdk.Tool{Name: "release_propagation", Annotations: ro,
		Description: "Latest version on each registry compared with the latest GitHub release, and how far behind each channel is."}, t.releasePropagation)
	sdk.AddTool(s, &sdk.Tool{Name: "distribution_gaps", Annotations: ro,
		Description: "Channels the project is probably missing (for example winget or Scoop for an installable program), inferred from what is tracked, with the evidence and a reason for each suggestion."}, t.distributionGaps)
	sdk.AddTool(s, &sdk.Tool{Name: "reach_checklist", Annotations: ro,
		Description: "Checklist of what to do next to make the project easier to find and adopt: listing fixes, missing channels, directories and lists, " +
			"each with why, how, impact and effort (editorial labels, not measurements) and a status. The counts are plain counts: there is no score."}, t.reachChecklist)
	sdk.AddTool(s, &sdk.Tool{Name: "adoption_index", Annotations: ro,
		Description: "Adoption index relative to the project's own history (100 = as usual): per-channel recent downloads, typical level, weight and quality, the channels left out and why, and the formula."}, t.adoption)
	sdk.AddTool(s, &sdk.Tool{Name: "milestones", Annotations: ro,
		Description: "Round-number thresholds reached by installs and stars (and the next one), and the best 7-day window of tracked downloads."}, t.milestones)
	sdk.AddTool(s, &sdk.Tool{Name: "telemetry_summary", Annotations: ro,
		Description: "Privacy-friendly telemetry of a project (README views, documentation page views, downloads through liftoss links): " +
			"daily totals, daily distinct visitors and breakdowns (small buckets merged into other). Empty when telemetry is off."}, t.telemetrySummary)
	addExtras(s, t, ro)
	return s
}

func ptr[T any](v T) *T { return &v }

type tools struct{ b Backend }

type empty struct{}

type projectInput struct {
	Project string `json:"project" jsonschema:"project slug, from list_projects"`
}

type projectsOutput struct {
	Projects []ProjectSummary `json:"projects"`
}

func (t tools) listProjects(ctx context.Context, _ *sdk.CallToolRequest, _ empty) (*sdk.CallToolResult, projectsOutput, error) {
	ps, err := t.b.ListProjects(ctx)
	if ps == nil {
		ps = []ProjectSummary{}
	}
	return nil, projectsOutput{Projects: ps}, err
}

type statsOutput struct {
	Project     string                 `json:"project"`
	Totals      []insights.MetricValue `json:"totals"`
	Registries  []registryStats        `json:"registries"`
	Attribution []string               `json:"attribution"`
}

type registryStats struct {
	Registry      string                 `json:"registry"`
	Identifier    string                 `json:"identifier"`
	URL           string                 `json:"url"`
	LatestVersion string                 `json:"latest_version"`
	Metrics       []insights.MetricValue `json:"metrics"`
	Notes         []string               `json:"notes"`
}

func (t tools) projectStats(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, statsOutput, error) {
	o, err := t.b.Overview(ctx, in.Project)
	if err != nil {
		return nil, statsOutput{}, err
	}
	out := statsOutput{Project: o.Project.Slug, Totals: o.Totals, Registries: []registryStats{}, Attribution: o.Attribution}
	if out.Attribution == nil {
		out.Attribution = []string{}
	}
	for _, c := range o.Cards {
		out.Registries = append(out.Registries, registryStats{Registry: c.Distribution.Registry, Identifier: c.Distribution.Identifier,
			URL: c.URL, LatestVersion: c.LatestVersion, Metrics: c.Metrics, Notes: c.Notes})
	}
	return nil, out, nil
}

type compareInput struct {
	Project string `json:"project" jsonschema:"project slug"`
	Metric  string `json:"metric,omitempty" jsonschema:"downloads (default) or stars_delta; owners also get views, unique_visitors, clones, unique_cloners"`
	Days    int    `json:"days,omitempty" jsonschema:"length of each period in days when no dates are given (default 30, max 365)"`
	AFrom   string `json:"period_a_from,omitempty" jsonschema:"start of the earlier period, YYYY-MM-DD"`
	ATo     string `json:"period_a_to,omitempty" jsonschema:"end of the earlier period, YYYY-MM-DD"`
	BFrom   string `json:"period_b_from,omitempty" jsonschema:"start of the later period, YYYY-MM-DD"`
	BTo     string `json:"period_b_to,omitempty" jsonschema:"end of the later period, YYYY-MM-DD"`
}

type period struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type periodSum struct {
	Value *int64 `json:"value"`
	// DaysWithData out of the period's days; less means the sum is partial.
	DaysWithData int `json:"days_with_data"`
	Days         int `json:"days"`
}

type comparison struct {
	Registry   string    `json:"registry"`
	Identifier string    `json:"identifier"`
	A          periodSum `json:"period_a"`
	B          periodSum `json:"period_b"`
	ChangePct  *float64  `json:"change_pct"`
	Note       string    `json:"note,omitempty"`
}

type compareOutput struct {
	Metric      string       `json:"metric"`
	PeriodA     period       `json:"period_a"`
	PeriodB     period       `json:"period_b"`
	Comparisons []comparison `json:"comparisons"`
}

var compareMetrics = map[string]bool{
	metric.Downloads: true, metric.StarsDelta: true, metric.Views: true, metric.UniqueVisitors: true, metric.Clones: true, metric.UniqueCloners: true,
	metric.ActiveInstalls: true,
}

func (t tools) comparePeriods(ctx context.Context, _ *sdk.CallToolRequest, in compareInput) (*sdk.CallToolResult, compareOutput, error) {
	if in.Metric == "" {
		in.Metric = metric.Downloads
	}
	if !compareMetrics[in.Metric] {
		return nil, compareOutput{}, fmt.Errorf("unknown metric %q", in.Metric)
	}
	a0, a1, b0, b1, err := periods(in, time.Now())
	if err != nil {
		return nil, compareOutput{}, err
	}
	series, err := t.b.Series(ctx, in.Project, in.Metric, a0, b1)
	if err != nil {
		return nil, compareOutput{}, err
	}
	out := compareOutput{Metric: in.Metric, PeriodA: period{a0.Format(time.DateOnly), a1.Format(time.DateOnly)},
		PeriodB: period{b0.Format(time.DateOnly), b1.Format(time.DateOnly)}, Comparisons: []comparison{}}
	for _, s := range series {
		c := comparison{Registry: s.Registry, Identifier: s.Identifier, A: sumIn(s, a0, a1), B: sumIn(s, b0, b1)}
		switch {
		case c.A.Value == nil || c.B.Value == nil:
			c.Note = "no data for one of the periods"
		case c.A.DaysWithData < c.A.Days || c.B.DaysWithData < c.B.Days:
			c.Note = "some days have no data: sums are partial and the change is not computed"
		case *c.A.Value > 0:
			pct := float64(*c.B.Value-*c.A.Value) / float64(*c.A.Value) * 100
			pct = float64(int(pct*10)) / 10
			c.ChangePct = &pct
		default:
			c.Note = "the earlier period is 0: no percentage"
		}
		out.Comparisons = append(out.Comparisons, c)
	}
	return nil, out, nil
}

func periods(in compareInput, now time.Time) (a0, a1, b0, b1 time.Time, err error) {
	parse := func(s string) (time.Time, error) { return time.Parse(time.DateOnly, s) }
	if in.AFrom != "" || in.ATo != "" || in.BFrom != "" || in.BTo != "" {
		if a0, err = parse(in.AFrom); err == nil {
			if a1, err = parse(in.ATo); err == nil {
				if b0, err = parse(in.BFrom); err == nil {
					b1, err = parse(in.BTo)
				}
			}
		}
		if err != nil {
			return a0, a1, b0, b1, fmt.Errorf("give all four dates as YYYY-MM-DD, or none")
		}
		if a1.Before(a0) || b1.Before(b0) || b1.Sub(a0) > 3*366*24*time.Hour {
			return a0, a1, b0, b1, fmt.Errorf("invalid periods (each must end after it starts; at most 3 years overall)")
		}
		return a0, a1, b0, b1, nil
	}
	n := in.Days
	if n <= 0 {
		n = 30
	}
	if n > 365 {
		return a0, a1, b0, b1, fmt.Errorf("days must be at most 365")
	}
	y, m, d := now.UTC().Date()
	b1 = time.Date(y, m, d, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	b0 = b1.AddDate(0, 0, -(n - 1))
	a1 = b0.AddDate(0, 0, -1)
	a0 = a1.AddDate(0, 0, -(n - 1))
	return a0, a1, b0, b1, nil
}

func sumIn(s SeriesItem, from, to time.Time) periodSum {
	ps := periodSum{Days: int(to.Sub(from).Hours()/24) + 1}
	var sum int64
	for _, p := range s.Points {
		d, err := time.Parse(time.DateOnly, p.Day)
		if err != nil || d.Before(from) || d.After(to) {
			continue
		}
		sum += p.Value
		ps.DaysWithData++
	}
	if ps.DaysWithData > 0 {
		ps.Value = &sum
	}
	return ps
}

// Listing fields metadata_diff compares.
const (
	fieldDescription = "description"
	fieldKeywords    = "keywords"
	fieldHomepage    = "homepage"
	fieldLicense     = "license"
)

type fieldDiff struct {
	Field    string            `json:"field"`
	GitHub   string            `json:"github"`
	Values   map[string]string `json:"values"`
	Differs  []string          `json:"differs"`
	Missing  []string          `json:"missing"`
	Advisory string            `json:"advisory,omitempty"`
}

type diffOutput struct {
	Project string      `json:"project"`
	Fields  []fieldDiff `json:"fields"`
	Note    string      `json:"note"`
}

func (t tools) metadataDiff(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, diffOutput, error) {
	ls, err := t.b.Listings(ctx, in.Project)
	if err != nil {
		return nil, diffOutput{}, err
	}
	out := diffOutput{Project: in.Project, Fields: []fieldDiff{},
		Note: "Compares the registry listings with the GitHub repository. Use liftoss lint to check them against .liftoss.yaml."}
	var ref *Listing
	for i := range ls {
		if ls[i].Registry == registryGitHub {
			ref = &ls[i]
		}
	}
	if ref == nil {
		out.Note = "the GitHub repository has not been collected yet"
		return nil, out, nil
	}
	get := map[string]func(Listing) string{
		fieldDescription: func(l Listing) string { return strings.TrimSpace(l.Listing.Description) },
		fieldKeywords:    func(l Listing) string { return normKeywords(l.Listing.Keywords) },
		fieldHomepage:    func(l Listing) string { return strings.TrimRight(l.Listing.Homepage, "/") },
		fieldLicense:     func(l Listing) string { return l.Listing.License },
	}
	for _, field := range []string{fieldDescription, fieldKeywords, fieldHomepage, fieldLicense} {
		f := fieldDiff{Field: field, GitHub: get[field](*ref), Values: map[string]string{}, Differs: []string{}, Missing: []string{}}
		for _, l := range ls {
			if l.Registry == registryGitHub || (l.Registry == "go" && field != fieldLicense) {
				continue // the Go proxy has no listing metadata
			}
			key := l.Registry + ":" + l.Identifier
			v := get[field](l)
			f.Values[key] = v
			switch {
			case v == "":
				f.Missing = append(f.Missing, key)
			case !strings.EqualFold(v, f.GitHub):
				f.Differs = append(f.Differs, key)
			}
		}
		if field == fieldKeywords {
			f.Advisory = "registries differ in keyword rules; GitHub allows 20 lowercase topics"
		}
		out.Fields = append(out.Fields, f)
	}
	return nil, out, nil
}

func normKeywords(k []string) string {
	l := make([]string, 0, len(k))
	for _, s := range k {
		l = append(l, strings.ToLower(strings.TrimSpace(s)))
	}
	sort.Strings(l)
	return strings.Join(l, ",")
}

type findingsInput struct {
	Project string `json:"project" jsonschema:"project slug"`
	Status  string `json:"status,omitempty" jsonschema:"open (default), resolved, dismissed or all"`
}

type findingsOutput struct {
	Findings []Finding `json:"findings"`
	Note     string    `json:"note,omitempty"`
}

func (t tools) securityFindings(ctx context.Context, _ *sdk.CallToolRequest, in findingsInput) (*sdk.CallToolResult, findingsOutput, error) {
	status := in.Status
	switch status {
	case "":
		status = "open"
	case "all":
		status = ""
	case "open", "resolved", "dismissed":
	default:
		return nil, findingsOutput{}, fmt.Errorf("status must be open, resolved, dismissed or all")
	}
	fs, err := t.b.Findings(ctx, in.Project, "security", status)
	if err != nil {
		return nil, findingsOutput{}, err
	}
	out := findingsOutput{Findings: fs}
	if fs == nil {
		out.Findings = []Finding{}
	}
	if len(fs) == 0 {
		out.Note = "no findings with this status. Security checks run after each collection; a distribution not collected yet " +
			"has not been checked, and facts a registry does not publish are never reported."
	}
	return nil, out, nil
}

func (t tools) releasePropagation(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, insights.Propagation, error) {
	p, err := t.b.Propagation(ctx, in.Project)
	return nil, p, err
}

func (t tools) distributionGaps(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, insights.Coverage, error) {
	c, err := t.b.Coverage(ctx, in.Project)
	return nil, c, err
}

func (t tools) reachChecklist(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, insights.Reach, error) {
	r, err := t.b.Reach(ctx, in.Project)
	return nil, r, err
}

func (t tools) adoption(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, insights.Adoption, error) {
	a, err := t.b.Adoption(ctx, in.Project)
	return nil, a, err
}

func (t tools) milestones(ctx context.Context, _ *sdk.CallToolRequest, in projectInput) (*sdk.CallToolResult, insights.Milestones, error) {
	m, err := t.b.Milestones(ctx, in.Project)
	return nil, m, err
}

type telemetryInput struct {
	Project string `json:"project" jsonschema:"project slug"`
	Days    int    `json:"days,omitempty" jsonschema:"number of days ending today (default 30, max 366)"`
}

func (t tools) telemetrySummary(ctx context.Context, _ *sdk.CallToolRequest, in telemetryInput) (*sdk.CallToolResult, insights.TelemetrySummary, error) {
	if in.Days <= 0 {
		in.Days = 30
	}
	if in.Days > 366 {
		return nil, insights.TelemetrySummary{}, fmt.Errorf("days must be at most 366")
	}
	now := time.Now().UTC()
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	s, err := t.b.Telemetry(ctx, in.Project, to.AddDate(0, 0, -(in.Days-1)), to)
	return nil, s, err
}

// decode is a helper for HTTPBackend.
func decode(b []byte, v any) error { return json.Unmarshal(b, v) }
