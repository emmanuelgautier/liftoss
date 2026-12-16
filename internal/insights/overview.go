// SPDX-License-Identifier: AGPL-3.0-only

// Package insights turns a project's collected data (storage.ProjectView)
// into what people read: the overview (totals and one card per
// distribution), release propagation and badges. The API, the public server
// and the MCP server share it, so a number means the same thing everywhere.
//
// Rule: a value nobody published is nil with quality "unavailable", never
// zero, and every partial number says why in its note.
package insights

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/chocolatey"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ghcr"
	"github.com/emmanuelgautier/liftoss/internal/connectors/gomod"
	"github.com/emmanuelgautier/liftoss/internal/connectors/homebrew"
	"github.com/emmanuelgautier/liftoss/internal/connectors/mcp"
	"github.com/emmanuelgautier/liftoss/internal/connectors/scoop"
	"github.com/emmanuelgautier/liftoss/internal/connectors/smithery"
	"github.com/emmanuelgautier/liftoss/internal/connectors/snapcraft"
	"github.com/emmanuelgautier/liftoss/internal/connectors/winget"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Sources of a MetricValue.
const (
	SourceRegistry   = "registry"
	SourceEcosystems = "ecosystems"
	SourceDerived    = "derived"
)

const noDailyData = "no daily data yet"

// Overview metric keys that are not storage metrics.
const (
	KeyInstalls    = "installs"
	KeyDownloads30 = "downloads_30d"
	KeyViews14     = "views_14d"
	KeyDependents  = "dependents"
)

// MetricValue is one displayed number.
type MetricValue struct {
	Metric  string          `json:"metric"`
	Label   string          `json:"label"`
	Value   *int64          `json:"value"`
	Quality storage.Quality `json:"quality"`
	AsOf    *time.Time      `json:"as_of"`
	Source  string          `json:"source"`
	Note    string          `json:"note"`
}

// Card is one distribution's summary.
type Card struct {
	Distribution    storage.Distribution `json:"distribution"`
	URL             string               `json:"url"`
	Metrics         []MetricValue        `json:"metrics"`
	LatestVersion   string               `json:"latest_version"`
	LatestVersionAt *time.Time           `json:"latest_version_at"`
	Attribution     []string             `json:"attribution"`
	Notes           []string             `json:"notes"`
}

// Overview is a project's dashboard summary.
type Overview struct {
	Project     storage.Project `json:"project"`
	Totals      []MetricValue   `json:"totals"`
	Cards       []Card          `json:"cards"`
	Registries  int             `json:"registries"`
	Attribution []string        `json:"attribution"`
}

// data is everything the computations read, loaded once.
type data struct {
	dists     []storage.Distribution
	snaps     map[uuid.UUID][]storage.Snapshot
	totals    map[uuid.UUID]storage.DailyTotal
	last30    map[uuid.UUID][]storage.DailyPoint
	views14   map[uuid.UUID][]storage.DailyPoint
	active    map[uuid.UUID][]storage.DailyPoint // owner only: active installs, last 30 days
	listings  map[uuid.UUID]storage.Listing
	ownerOnly bool
	now       time.Time
}

func load(ctx context.Context, v storage.ProjectView, now time.Time) (*data, error) {
	d := &data{now: now, ownerOnly: v.IncludesOwnerOnly(), listings: map[uuid.UUID]storage.Listing{}}
	var err error
	if d.dists, err = v.Distributions(ctx); err != nil {
		return nil, err
	}
	if d.snaps, err = v.LatestSnapshots(ctx); err != nil {
		return nil, err
	}
	if d.totals, err = v.DailyTotals(ctx, metric.Downloads); err != nil {
		return nil, err
	}
	to := connectors.Day(now).AddDate(0, 0, -1)
	if d.last30, err = v.DailySeries(ctx, metric.Downloads, to.AddDate(0, 0, -29), to); err != nil {
		return nil, err
	}
	if d.ownerOnly {
		if d.views14, err = v.DailySeries(ctx, metric.Views, to.AddDate(0, 0, -13), to); err != nil {
			return nil, err
		}
		if d.active, err = v.DailySeries(ctx, metric.ActiveInstalls, to.AddDate(0, 0, -29), to); err != nil {
			return nil, err
		}
	}
	ls, err := v.LatestListings(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range ls {
		d.listings[l.DistributionID] = l
	}
	return d, nil
}

func (d *data) snapshot(id uuid.UUID, m, source string) (storage.Snapshot, bool) {
	for _, s := range d.snaps[id] {
		if s.Metric == m && s.Source == source {
			return s, true
		}
	}
	return storage.Snapshot{}, false
}

func ptr(v int64) *int64 { return &v }

func fromSnapshot(s storage.Snapshot, ok bool, key, label, source string) MetricValue {
	if !ok {
		return MetricValue{Metric: key, Label: label, Quality: storage.QualityUnavailable, Source: source, Note: "not collected yet"}
	}
	at := s.FetchedAt
	return MetricValue{Metric: key, Label: label, Value: ptr(s.Value), Quality: s.Quality, AsOf: &at, Source: source}
}

// windowSum sums daily points over a window of n days ending yesterday.
func windowSum(points []storage.DailyPoint, n int, key, label, source string, now time.Time) MetricValue {
	mv := MetricValue{Metric: key, Label: label, Source: source}
	if len(points) == 0 {
		mv.Quality = storage.QualityUnavailable
		mv.Note = noDailyData
		return mv
	}
	var sum int64
	complete := true
	for _, p := range points {
		sum += p.Value
		complete = complete && p.Quality == storage.QualityComplete
	}
	mv.Value = ptr(sum)
	at := connectors.Day(now)
	mv.AsOf = &at
	switch {
	case len(points) < n:
		mv.Quality = storage.QualityPartial
		mv.Note = fmt.Sprintf("%d of %d days available (tracked since %s)", len(points), n, points[0].Day.Format(time.DateOnly))
	case !complete:
		mv.Quality = storage.QualityPartial
		mv.Note = "some days are partial"
	default:
		mv.Quality = storage.QualityComplete
	}
	return mv
}

func (d *data) dependents(id uuid.UUID) (MetricValue, bool) {
	s, ok := d.snapshot(id, metric.DependentPkgs, ecosystems.SourceName)
	mv := fromSnapshot(s, ok, metric.DependentPkgs, "Dependent packages", SourceEcosystems)
	return mv, ok
}

func (d *data) card(dist storage.Distribution) Card {
	id := dist.ID
	c := Card{Distribution: dist, URL: connectors.PackageURL(connectors.Registry(dist.Registry), dist.Identifier),
		Metrics: []MetricValue{}, Attribution: []string{}, Notes: []string{}}
	if l, ok := d.listings[id]; ok {
		c.LatestVersion, c.LatestVersionAt = l.LatestVersion, l.LatestVersionAt
		var extra struct {
			Notes []string `json:"notes"`
		}
		if json.Unmarshal(l.Data, &extra) == nil && extra.Notes != nil {
			c.Notes = extra.Notes
		}
	}
	add := func(mv MetricValue) { c.Metrics = append(c.Metrics, mv) }
	snap := func(m, label string) MetricValue {
		s, ok := d.snapshot(id, m, SourceRegistry)
		return fromSnapshot(s, ok, m, label, SourceRegistry)
	}
	switch connectors.Registry(dist.Registry) {
	case connectors.GitHub:
		add(snap(metric.Stars, "Stars"))
		add(snap(metric.Forks, "Forks"))
		add(snap(metric.DownloadsTotal, "Release downloads"))
		add(windowSum(d.last30[id], 30, KeyDownloads30, "Release downloads (30 days)", SourceDerived, d.now))
		if d.ownerOnly {
			if pts := d.views14[id]; len(pts) > 0 {
				add(windowSum(pts, 14, KeyViews14, "Views (14 days)", SourceRegistry, d.now))
			}
		}
		// Repositories referencing the project in agent configuration:
		// only shown when a search produced a number.
		for _, m := range metric.AgentUsage {
			if s, ok := d.snapshot(id, m, SourceRegistry); ok {
				mv := fromSnapshot(s, ok, m, agentUsageLabels[m], SourceRegistry)
				mv.Note = agentUsageNote(s.Quality)
				add(mv)
			}
		}
	case connectors.NPM, connectors.PyPI:
		add(windowSum(d.last30[id], 30, KeyDownloads30, "Downloads (30 days)", SourceRegistry, d.now))
		add(d.trackedTotal(id, "Downloads (tracked)"))
		add(snap(metric.Versions, "Versions"))
	case connectors.DockerHub:
		add(snap(metric.DownloadsTotal, "Pulls"))
		add(windowSum(d.last30[id], 30, KeyDownloads30, "Pulls (30 days)", SourceDerived, d.now))
		add(snap(metric.Stars, "Stars"))
	case connectors.Go:
		add(MetricValue{Metric: metric.Downloads, Label: "Downloads", Quality: storage.QualityUnavailable,
			Source: SourceRegistry, Note: gomod.NoDownloadsNote})
		add(snap(metric.Versions, "Versions"))
	case connectors.Crates:
		add(snap(metric.DownloadsTotal, "Downloads (all time)"))
		add(windowSum(d.last30[id], 30, KeyDownloads30, "Downloads (30 days)", SourceRegistry, d.now))
		add(snap(metric.Versions, "Versions"))
	case connectors.GHCR:
		add(unavailable(metric.Downloads, "Pulls", ghcr.NoDownloadsNote))
		add(snap(metric.Versions, "Versions"))
	case connectors.Snapcraft:
		pts := d.active[id]
		if len(pts) == 0 {
			add(unavailable(metric.ActiveInstalls, "Active installs", snapcraft.NoInstallsNote))
			break
		}
		// The installed base is a level, not a sum: show the latest day.
		last := pts[len(pts)-1]
		at := last.Day
		add(MetricValue{Metric: metric.ActiveInstalls, Label: "Active installs", Value: ptr(last.Value), Quality: last.Quality,
			AsOf: &at, Source: SourceRegistry, Note: "devices with the snap installed on " + last.Day.Format(time.DateOnly) + " (publisher metrics, owner only)"})
	case connectors.NuGet:
		add(snap(metric.DownloadsTotal, "Downloads (all time)"))
		add(windowSum(d.last30[id], 30, KeyDownloads30, "Downloads (30 days)", SourceDerived, d.now))
		add(snap(metric.Versions, "Versions"))
	case connectors.Chocolatey:
		add(unavailable(metric.Downloads, "Downloads", chocolatey.NoDownloadsNote))
		add(snap(metric.Versions, "Versions"))
	case connectors.Winget:
		add(unavailable(metric.Downloads, "Downloads", winget.NoDownloadsNote))
		add(snap(metric.Versions, "Versions"))
	case connectors.Scoop:
		add(unavailable(metric.Downloads, "Downloads", scoop.NoDownloadsNote))
	case connectors.MCP, connectors.GitHubMCP:
		add(unavailable(metric.Downloads, "Usage", mcp.NoDownloadsNote))
	case connectors.Smithery:
		if mv := snap(metric.Uses, "Uses"); mv.Value != nil {
			mv.Note = smithery.UsesNote
			add(mv)
		} else {
			add(unavailable(metric.Uses, "Uses", "Smithery's use count could not be read"))
		}
	case connectors.Homebrew:
		if homebrew.IsTap(dist.Identifier) {
			add(MetricValue{Metric: KeyDownloads30, Label: "Installs (30 days)", Quality: storage.QualityUnavailable,
				Source: SourceRegistry, Note: homebrew.NoTapAnalyticsNote})
			break
		}
		// Homebrew publishes 30-day installs itself: the window is the
		// source's, so it counts in the 30-day total as is.
		m30 := snap(metric.Installs30d, "Installs (30 days)")
		m30.Metric = KeyDownloads30
		add(m30)
		add(snap(metric.Installs90d, "Installs (90 days)"))
		add(snap(metric.Installs365d, "Installs (365 days)"))
	}
	if ecosystems.Supports(connectors.Registry(dist.Registry)) {
		if mv, ok := d.dependents(id); ok {
			add(mv)
			c.Attribution = append(c.Attribution, ecosystems.Attribution)
		}
	}
	return c
}

// unavailable is a metric the channel does not publish.
func unavailable(key, label, note string) MetricValue {
	return MetricValue{Metric: key, Label: label, Quality: storage.QualityUnavailable, Source: SourceRegistry, Note: note}
}

// trackedTotal is the sum of every stored daily value: all-time is not
// known for npm/PyPI, so it is partial and says since when.
func (d *data) trackedTotal(id uuid.UUID, label string) MetricValue {
	t, ok := d.totals[id]
	mv := MetricValue{Metric: metric.Downloads, Label: label, Source: SourceRegistry}
	if !ok || t.Days == 0 {
		mv.Quality = storage.QualityUnavailable
		mv.Note = noDailyData
		return mv
	}
	mv.Value = ptr(t.Sum)
	mv.Quality = storage.QualityPartial
	mv.Note = "since " + t.Since.Format(time.DateOnly)
	return mv
}

// BuildOverview computes a project's overview.
func BuildOverview(ctx context.Context, v storage.ProjectView, p storage.Project, now time.Time) (Overview, error) {
	d, err := load(ctx, v, now)
	if err != nil {
		return Overview{}, err
	}
	o := Overview{Project: p, Cards: []Card{}, Attribution: []string{}}
	for _, dist := range d.dists {
		if !dist.Enabled {
			continue
		}
		c := d.card(dist)
		if len(c.Attribution) > 0 && len(o.Attribution) == 0 {
			o.Attribution = append(o.Attribution, ecosystems.Attribution)
		}
		o.Cards = append(o.Cards, c)
	}
	sort.SliceStable(o.Cards, func(i, j int) bool {
		return registryRank(o.Cards[i].Distribution.Registry) < registryRank(o.Cards[j].Distribution.Registry)
	})
	o.Totals, o.Registries = d.totalsFor(o.Cards)
	return o, nil
}

func registryRank(r string) int {
	for i, s := range connectors.Supported() {
		if string(s) == r {
			return i
		}
	}
	return len(connectors.Supported())
}

// installs is the cross-registry adoption number used by the overview and
// the combined badge.
type installs struct {
	value      int64
	known      bool
	partial    bool
	registries int
	parts      []string
}

func (d *data) installs() installs {
	var in installs
	seen := map[string]bool{}
	for _, dist := range d.dists {
		if !dist.Enabled {
			continue
		}
		id := dist.ID
		// A channel "has data" once anything was collected for it, even
		// without counts (a Homebrew tap's version, for instance).
		_, listed := d.listings[id]
		if len(d.snaps[id]) > 0 || d.totals[id].Days > 0 || listed {
			seen[dist.Registry] = true
		}
		switch connectors.Registry(dist.Registry) {
		case connectors.GitHub:
			if s, ok := d.snapshot(id, metric.DownloadsTotal, SourceRegistry); ok {
				in.value += s.Value
				in.known = true
				in.partial = in.partial || s.Quality != storage.QualityComplete
				in.parts = append(in.parts, "GitHub release downloads (all time)")
			}
		case connectors.DockerHub:
			if s, ok := d.snapshot(id, metric.DownloadsTotal, SourceRegistry); ok {
				in.value += s.Value
				in.known = true
				in.parts = append(in.parts, "Docker Hub pulls (all time)")
			}
		case connectors.Crates:
			if s, ok := d.snapshot(id, metric.DownloadsTotal, SourceRegistry); ok {
				in.value += s.Value
				in.known = true
				in.parts = append(in.parts, "crates.io downloads (all time)")
			}
		case connectors.NuGet:
			if s, ok := d.snapshot(id, metric.DownloadsTotal, SourceRegistry); ok {
				in.value += s.Value
				in.known = true
				in.parts = append(in.parts, "NuGet downloads (all time)")
			}
		case connectors.Homebrew:
			// Homebrew only publishes rolling windows: the 365-day one is
			// the largest number it knows, and is labelled as such.
			if s, ok := d.snapshot(id, metric.Installs365d, SourceRegistry); ok {
				in.value += s.Value
				in.known = true
				in.partial = true
				in.parts = append(in.parts, "Homebrew installs (last 365 days)")
			}
		case connectors.NPM, connectors.PyPI:
			if t := d.totals[id]; t.Days > 0 {
				in.value += t.Sum
				in.known = true
				in.partial = true
				in.parts = append(in.parts, fmt.Sprintf("%s downloads since %s", dist.Registry, t.Since.Format(time.DateOnly)))
			}
		}
	}
	in.registries = len(seen)
	return in
}

func (d *data) totalsFor(cards []Card) ([]MetricValue, int) {
	in := d.installs()
	inst := MetricValue{Metric: KeyInstalls, Label: "Installs", Source: SourceRegistry, Quality: storage.QualityUnavailable,
		Note: "no channel publishes install or download counts yet"}
	if in.known {
		inst.Value = ptr(in.value)
		inst.Quality = storage.QualityComplete
		if in.partial {
			inst.Quality = storage.QualityPartial
		}
		inst.Note = joinParts(in.parts)
	}
	out := []MetricValue{inst}

	var sum30 int64
	have30, partial30 := false, false
	for _, c := range cards {
		for _, m := range c.Metrics {
			if m.Metric == KeyDownloads30 && m.Value != nil {
				sum30 += *m.Value
				have30 = true
				partial30 = partial30 || m.Quality != storage.QualityComplete
			}
		}
	}
	d30 := MetricValue{Metric: KeyDownloads30, Label: "Downloads (30 days)", Source: SourceRegistry, Quality: storage.QualityUnavailable,
		Note: noDailyData}
	if have30 {
		d30.Value, d30.Note, d30.Quality = ptr(sum30), "", storage.QualityComplete
		if partial30 {
			d30.Quality = storage.QualityPartial
			d30.Note = "some channels have less than 30 days of data"
		}
	}
	out = append(out, d30)

	stars := MetricValue{Metric: metric.Stars, Label: "GitHub stars", Source: SourceRegistry, Quality: storage.QualityUnavailable, Note: "not collected yet"}
	var deps int64
	haveDeps := false
	for _, dist := range d.dists {
		if !dist.Enabled {
			continue
		}
		if dist.Registry == string(connectors.GitHub) {
			if s, ok := d.snapshot(dist.ID, metric.Stars, SourceRegistry); ok {
				stars = fromSnapshot(s, true, metric.Stars, "GitHub stars", SourceRegistry)
			}
		}
		if s, ok := d.snapshot(dist.ID, metric.DependentPkgs, ecosystems.SourceName); ok {
			deps += s.Value
			haveDeps = true
		}
	}
	out = append(out, stars)
	dep := MetricValue{Metric: KeyDependents, Label: "Dependent packages", Source: SourceEcosystems, Quality: storage.QualityUnavailable,
		Note: "ecosyste.ms has no dependents data for these packages"}
	if haveDeps {
		dep.Value, dep.Quality, dep.Note = ptr(deps), storage.QualityComplete, ecosystems.Attribution
	}
	out = append(out, dep)
	return out, in.registries
}

func joinParts(p []string) string {
	s := ""
	for i, x := range p {
		if i > 0 {
			s += " + "
		}
		s += x
	}
	return s
}

// agentUsageLabels names the agent usage metrics.
var agentUsageLabels = map[string]string{
	metric.AgentConfigRepos:      "Repos with an MCP config using it",
	metric.AgentSkillRepos:       "Repos with a copy of the skill",
	metric.AgentMarketplaceRepos: "Plugin marketplaces listing it",
	metric.AgentInstructionRepos: "Repos mentioning it in agent instructions",
}

// agentUsageNote says why these numbers are never exact.
func agentUsageNote(q storage.Quality) string {
	if q == storage.QualityEstimated {
		return "estimated from GitHub code search: only the first 100 files of each search are listed, and a repository can match several searches"
	}
	return "found by GitHub code search, which indexes a subset of files: at least this many repositories"
}
