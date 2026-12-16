// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// fakeView is an in-memory storage.ProjectView.
type fakeView struct {
	dists    []storage.Distribution
	snaps    map[uuid.UUID][]storage.Snapshot
	daily    map[string]map[uuid.UUID][]storage.DailyPoint
	listings []storage.Listing
	owner    bool
}

func (f *fakeView) Distributions(context.Context) ([]storage.Distribution, error) {
	return f.dists, nil
}
func (f *fakeView) LatestSnapshots(context.Context) (map[uuid.UUID][]storage.Snapshot, error) {
	return f.snaps, nil
}
func (f *fakeView) DailyTotals(_ context.Context, m string) (map[uuid.UUID]storage.DailyTotal, error) {
	out := map[uuid.UUID]storage.DailyTotal{}
	for id, pts := range f.daily[m] {
		t := storage.DailyTotal{Since: pts[0].Day, Days: len(pts), Complete: true}
		for _, p := range pts {
			t.Sum += p.Value
		}
		out[id] = t
	}
	return out, nil
}
func (f *fakeView) DailySeries(_ context.Context, m string, from, to time.Time) (map[uuid.UUID][]storage.DailyPoint, error) {
	out := map[uuid.UUID][]storage.DailyPoint{}
	for id, pts := range f.daily[m] {
		for _, p := range pts {
			if !p.Day.Before(from) && !p.Day.After(to) {
				out[id] = append(out[id], p)
			}
		}
	}
	return out, nil
}
func (f *fakeView) LatestListings(context.Context) ([]storage.Listing, error) { return f.listings, nil }
func (f *fakeView) IncludesOwnerOnly() bool                                   { return f.owner }

var now = time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

func days(from time.Time, n int, v int64) []storage.DailyPoint {
	var out []storage.DailyPoint
	for i := range n {
		out = append(out, storage.DailyPoint{Day: from.AddDate(0, 0, i), Value: v, Quality: storage.QualityComplete})
	}
	return out
}

func at(t time.Time) *time.Time { return &t }

func widgetView() (*fakeView, map[string]uuid.UUID) {
	ids := map[string]uuid.UUID{"github": uuid.New(), "dockerhub": uuid.New(), "go": uuid.New(), "npm": uuid.New()}
	snap := func(m string, v int64, src string) storage.Snapshot {
		return storage.Snapshot{Metric: m, Value: v, FetchedAt: now, Quality: storage.QualityComplete, Source: src}
	}
	notes, _ := json.Marshal(map[string]any{"notes": []string{"The Go module proxy publishes no download counts"}})
	return &fakeView{
		dists: []storage.Distribution{
			{ID: ids["go"], Registry: "go", Identifier: "github.com/acme/widget", Enabled: true},
			{ID: ids["github"], Registry: "github", Identifier: "acme/widget", Enabled: true},
			{ID: ids["dockerhub"], Registry: "dockerhub", Identifier: "acme/widget", Enabled: true},
			{ID: ids["npm"], Registry: "npm", Identifier: "widget", Enabled: false},
		},
		snaps: map[uuid.UUID][]storage.Snapshot{
			ids["github"]:    {snap(metric.Stars, 292, "registry"), snap(metric.DownloadsTotal, 13653, "registry")},
			ids["dockerhub"]: {snap(metric.DownloadsTotal, 16301, "registry"), snap(metric.DependentPkgs, 4, ecosystems.SourceName)},
			ids["go"]:        {snap(metric.Versions, 36, "registry"), snap(metric.DependentPkgs, 2, ecosystems.SourceName)},
			ids["npm"]:       {snap(metric.Versions, 1, "registry")},
		},
		daily: map[string]map[uuid.UUID][]storage.DailyPoint{
			metric.Downloads: {ids["dockerhub"]: days(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), 6, 10)},
			metric.Views:     {ids["github"]: days(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), 6, 5)},
		},
		listings: []storage.Listing{
			{DistributionID: ids["github"], LatestVersion: "v0.10.0", LatestVersionAt: at(time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)), Data: []byte(`{}`)},
			{DistributionID: ids["dockerhub"], LatestVersion: "v0.10.0", LatestVersionAt: at(time.Date(2026, 8, 30, 9, 30, 0, 0, time.UTC)), Data: []byte(`{}`)},
			{DistributionID: ids["go"], LatestVersion: "v0.9.0", Data: notes},
		},
		owner: true,
	}, ids
}

func metricOf(t *testing.T, mvs []MetricValue, key string) MetricValue {
	t.Helper()
	for _, m := range mvs {
		if m.Metric == key {
			return m
		}
	}
	t.Fatalf("no %s in %+v", key, mvs)
	return MetricValue{}
}

func TestOverview(t *testing.T) {
	v, _ := widgetView()
	o, err := BuildOverview(context.Background(), v, storage.Project{Slug: "widget"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Cards) != 3 || o.Cards[0].Distribution.Registry != "github" {
		t.Fatalf("disabled distributions are hidden and GitHub comes first: %+v", o.Cards)
	}
	if o.Registries != 3 {
		t.Fatalf("registries: %d", o.Registries)
	}
	inst := metricOf(t, o.Totals, KeyInstalls)
	if inst.Value == nil || *inst.Value != 13653+16301 || inst.Quality != storage.QualityComplete {
		t.Fatalf("installs: %+v", inst)
	}
	d30 := metricOf(t, o.Totals, KeyDownloads30)
	if d30.Value == nil || *d30.Value != 60 || d30.Quality != storage.QualityPartial {
		t.Fatalf("30 days with 6 days of data must be partial: %+v", d30)
	}
	if dep := metricOf(t, o.Totals, KeyDependents); *dep.Value != 6 {
		t.Fatalf("dependents: %+v", dep)
	}
	if len(o.Attribution) != 1 || o.Attribution[0] != ecosystems.Attribution {
		t.Fatal("ecosyste.ms data needs attribution")
	}
	var goCard Card
	for _, c := range o.Cards {
		if c.Distribution.Registry == "go" {
			goCard = c
		}
	}
	dl := metricOf(t, goCard.Metrics, metric.Downloads)
	if dl.Value != nil || dl.Quality != storage.QualityUnavailable || !strings.Contains(dl.Note, "no download counts") {
		t.Fatalf("Go downloads must be honestly unavailable: %+v", dl)
	}
	if len(goCard.Notes) != 1 {
		t.Fatal("listing notes reach the card")
	}
	if v := metricOf(t, o.Cards[0].Metrics, KeyViews14); v.Value == nil || *v.Value != 30 {
		t.Fatalf("owner sees traffic: %+v", v)
	}
}

func TestOverviewHidesTrafficPublicly(t *testing.T) {
	v, _ := widgetView()
	v.owner = false
	o, _ := BuildOverview(context.Background(), v, storage.Project{}, now)
	for _, m := range o.Cards[0].Metrics {
		if m.Metric == KeyViews14 {
			t.Fatal("traffic is owner-only")
		}
	}
}

func TestNothingCollectedYet(t *testing.T) {
	v := &fakeView{dists: []storage.Distribution{{ID: uuid.New(), Registry: "npm", Identifier: "x", Enabled: true}}}
	o, err := BuildOverview(context.Background(), v, storage.Project{}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range append(o.Totals, o.Cards[0].Metrics...) {
		if m.Value != nil || m.Quality != storage.QualityUnavailable {
			t.Fatalf("missing data must be nil + unavailable, never 0: %+v", m)
		}
	}
	b, _ := CombinedBadge(context.Background(), v, now)
	if b.Message != "n/a · 0 registries" {
		t.Fatal(b.Message)
	}
}

func TestPropagation(t *testing.T) {
	v, ids := widgetView()
	p, err := BuildPropagation(context.Background(), v, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.ReferenceVersion != "v0.10.0" || len(p.Channels) != 2 {
		t.Fatalf("%+v", p)
	}
	for _, c := range p.Channels {
		switch c.DistributionID {
		case ids["dockerhub"]:
			if c.Status != StatusUpToDate || c.Lag != "published 30 minutes after the GitHub release" {
				t.Errorf("docker: %+v", c)
			}
		case ids["go"]:
			if c.Status != StatusBehind || !strings.HasPrefix(c.Lag, "v0.10.0 missing for 69 days") {
				t.Errorf("go: %+v", c)
			}
		}
	}
}

func TestBadges(t *testing.T) {
	v, _ := widgetView()
	b, err := CombinedBadge(context.Background(), v, now)
	if err != nil || b.Message != "29.9k · 3 registries" { // rounded down: never inflate
		t.Fatalf("%+v %v", b, err)
	}
	r, ok, _ := RegistryBadge(context.Background(), v, "dockerhub", now)
	if !ok || r.Message != "16.3k" || r.Label != "docker pulls" {
		t.Fatalf("%+v", r)
	}
	if _, ok, _ := RegistryBadge(context.Background(), v, "pypi", now); ok {
		t.Fatal("no pypi distribution")
	}
}

func TestCompact(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1k", 12400: "12.4k", 12499: "12.4k", 154000: "154k", 3_200_000: "3.2M", 2_000_000_000: "2B"} {
		if got := Compact(n); got != want {
			t.Errorf("%d: %s want %s", n, got, want)
		}
	}
}

func TestGHCRAndHomebrew(t *testing.T) {
	core, tap, gh := uuid.New(), uuid.New(), uuid.New()
	snap := func(m string, v int64) storage.Snapshot {
		return storage.Snapshot{Metric: m, Value: v, FetchedAt: now, Quality: storage.QualityComplete, Source: "registry"}
	}
	v := &fakeView{
		dists: []storage.Distribution{
			{ID: core, Registry: "homebrew", Identifier: "jq", Enabled: true},
			{ID: tap, Registry: "homebrew", Identifier: "acme/tap/widget", Enabled: true},
			{ID: gh, Registry: "ghcr", Identifier: "acme/widget", Enabled: true},
		},
		snaps: map[uuid.UUID][]storage.Snapshot{
			core: {snap(metric.Installs30d, 62582), snap(metric.Installs90d, 179927), snap(metric.Installs365d, 821432)},
			gh:   {snap(metric.Versions, 46)},
		},
		listings: []storage.Listing{
			{DistributionID: tap, LatestVersion: "0.10.0", Data: []byte(`{}`)},
			{DistributionID: gh, LatestVersion: "v0.10.0", Data: []byte(`{}`)},
		},
	}
	o, err := BuildOverview(context.Background(), v, storage.Project{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if d := metricOf(t, o.Totals, KeyDownloads30); d.Value == nil || *d.Value != 62582 {
		t.Fatalf("Homebrew's own 30-day installs count in the 30-day total: %+v", d)
	}
	if in := metricOf(t, o.Totals, KeyInstalls); in.Value == nil || *in.Value != 821432 || in.Quality != storage.QualityPartial ||
		!strings.Contains(in.Note, "last 365 days") {
		t.Fatalf("installs: %+v", in)
	}
	for _, c := range o.Cards {
		switch c.Distribution.ID {
		case tap:
			if m := metricOf(t, c.Metrics, KeyDownloads30); m.Value != nil || !strings.Contains(m.Note, "taps have none") {
				t.Fatalf("tap: %+v", m)
			}
		case gh:
			if m := metricOf(t, c.Metrics, metric.Downloads); m.Value != nil || m.Quality != storage.QualityUnavailable {
				t.Fatalf("ghcr: %+v", m)
			}
		}
	}
	b, _, _ := RegistryBadge(context.Background(), v, "ghcr", now)
	if b.Label != "ghcr" || b.Message != "v0.10.0" {
		t.Fatalf("ghcr badge shows the version: %+v", b)
	}
	b, _, _ = RegistryBadge(context.Background(), v, "homebrew", now)
	if b.Message != "62.5k" {
		t.Fatalf("the first homebrew distribution (core) has installs: %+v", b)
	}
}

func TestChannelWithOnlyAVersionCounts(t *testing.T) {
	tap := uuid.New()
	v := &fakeView{
		dists:    []storage.Distribution{{ID: tap, Registry: "homebrew", Identifier: "o/tap/x", Enabled: true}},
		listings: []storage.Listing{{DistributionID: tap, LatestVersion: "1.0.0", Data: []byte(`{}`)}},
	}
	o, _ := BuildOverview(context.Background(), v, storage.Project{}, now)
	if o.Registries != 1 {
		t.Fatalf("a tap with only a version still counts as a channel with data: %d", o.Registries)
	}
}

func TestCratesAndVersionOnlyChannels(t *testing.T) {
	cr, choco, snapID := uuid.New(), uuid.New(), uuid.New()
	v := &fakeView{
		dists: []storage.Distribution{
			{ID: cr, Registry: "crates", Identifier: "x", Enabled: true},
			{ID: choco, Registry: "chocolatey", Identifier: "x", Enabled: true},
			{ID: snapID, Registry: "snapcraft", Identifier: "x", Enabled: true},
		},
		snaps: map[uuid.UUID][]storage.Snapshot{
			cr:    {{Metric: metric.DownloadsTotal, Value: 1500, FetchedAt: now, Quality: storage.QualityComplete, Source: "registry"}},
			choco: {{Metric: metric.Versions, Value: 17, FetchedAt: now, Quality: storage.QualityComplete, Source: "registry"}},
		},
		daily: map[string]map[uuid.UUID][]storage.DailyPoint{
			metric.Downloads: {cr: days(time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC), 30, 10)},
		},
		listings: []storage.Listing{{DistributionID: snapID, LatestVersion: "0.10.0", Data: []byte(`{}`)}},
	}
	o, _ := BuildOverview(context.Background(), v, storage.Project{}, now)
	if in := metricOf(t, o.Totals, KeyInstalls); in.Value == nil || *in.Value != 1500 || !strings.Contains(in.Note, "crates.io") {
		t.Fatalf("installs: %+v", in)
	}
	if d := metricOf(t, o.Totals, KeyDownloads30); d.Value == nil || *d.Value != 300 || d.Quality != storage.QualityComplete {
		t.Fatalf("30 days: %+v", d)
	}
	if o.Registries != 3 {
		t.Fatalf("registries: %d", o.Registries)
	}
	for _, c := range o.Cards {
		if c.Distribution.Registry == "chocolatey" {
			if m := metricOf(t, c.Metrics, metric.Downloads); m.Value != nil || !strings.Contains(m.Note, "disagree") {
				t.Fatalf("chocolatey downloads must stay unavailable: %+v", m)
			}
		}
	}
	b, _, _ := RegistryBadge(context.Background(), v, "crates", now)
	if b.Message != "1.5k" {
		t.Fatalf("%+v", b)
	}
	if b, _, _ := RegistryBadge(context.Background(), v, "snapcraft", now); b.Message != "0.10.0" {
		t.Fatalf("%+v", b)
	}
}

func TestSnapActiveInstallsAreOwnerOnly(t *testing.T) {
	id := uuid.New()
	v := &fakeView{
		dists: []storage.Distribution{{ID: id, Registry: "snapcraft", Identifier: "widget", Enabled: true}},
		daily: map[string]map[uuid.UUID][]storage.DailyPoint{
			metric.ActiveInstalls: {id: days(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC), 3, 140)},
		},
		owner: true,
	}
	o, _ := BuildOverview(context.Background(), v, storage.Project{}, now)
	m := metricOf(t, o.Cards[0].Metrics, metric.ActiveInstalls)
	if m.Value == nil || *m.Value != 140 || !strings.Contains(m.Note, "2026-11-06") {
		t.Fatalf("owner: %+v", m)
	}
	if in := metricOf(t, o.Totals, KeyInstalls); in.Value != nil {
		t.Fatal("an installed base is not added to install counts")
	}
	v.owner = false
	o, _ = BuildOverview(context.Background(), v, storage.Project{}, now)
	if m := metricOf(t, o.Cards[0].Metrics, metric.ActiveInstalls); m.Value != nil {
		t.Fatalf("public view must not show publisher metrics: %+v", m)
	}
}
