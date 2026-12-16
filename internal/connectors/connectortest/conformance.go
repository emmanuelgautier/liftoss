// SPDX-License-Identifier: AGPL-3.0-only

package connectortest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// knownSnapshotMetrics are the metric names a connector may snapshot.
var knownSnapshotMetrics = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range []string{
		metric.Stars, metric.Forks, metric.Watchers, metric.OpenIssues, metric.DownloadsTotal, metric.Versions, metric.DependentPkgs,
		metric.DependentRepos, metric.Maintainers, metric.Downloads30dHint, metric.Installs30d, metric.Installs90d, metric.Installs365d, metric.Uses,
	} {
		m[n] = true
	}
	for _, n := range metric.AgentUsage {
		m[n] = true
	}
	return m
}()

// knownDailyMetrics are the metric names a connector may report per day.
var knownDailyMetrics = map[string]bool{
	metric.Downloads: true, metric.StarsDelta: true, metric.Views: true, metric.UniqueVisitors: true,
	metric.Clones: true, metric.UniqueCloners: true, metric.ActiveInstalls: true,
}

var validQuality = map[storage.Quality]bool{
	storage.QualityComplete: true, storage.QualityPartial: true, storage.QualityEstimated: true, storage.QualityUnavailable: true,
}

// Conform runs a connector against a fake registry (see New) and fails the
// test when the result breaks the connector contract:
//
//   - the registry is one liftoss supports;
//   - what Capabilities claims matches what Collect returns (no download
//     count from a connector that says it has none; Backfill only with a
//     Backfiller);
//   - metric names are the canonical ones (internal/metric), every value has
//     a valid quality, and no value is negative;
//   - daily points are on UTC days, unique per day, and owner-only metrics
//     only appear for a verified target;
//   - releases have a version and a date.
//
// It returns the Result so a test can add its own assertions. The target
// must exist on the fake registry.
func Conform(t testing.TB, c connectors.Connector, target connectors.Target) connectors.Result {
	t.Helper()
	caps := c.Capabilities()
	if !connectors.IsSupported(string(c.Registry())) {
		t.Errorf("registry %q is not in connectors.Supported()", c.Registry())
	}
	_, isBackfiller := c.(connectors.Backfiller)
	if caps.Backfill != isBackfiller {
		t.Errorf("Capabilities.Backfill = %v but implementing connectors.Backfiller = %v", caps.Backfill, isBackfiller)
	}

	res, err := c.Collect(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("Collect(%q): %v", target.Identifier, err)
	}

	hasDownloads := false
	for _, s := range res.Snapshots {
		if !knownSnapshotMetrics[s.Metric] {
			t.Errorf("snapshot metric %q is not a name in internal/metric", s.Metric)
		}
		if !validQuality[s.Quality] {
			t.Errorf("snapshot %s has quality %q", s.Metric, s.Quality)
		}
		// An empty source is "registry" and a zero fetch time is now: both
		// are filled in when the snapshot is stored.
		if s.Source != "" && s.Source != "registry" && s.Source != "ecosystems" {
			t.Errorf("snapshot %s has source %q: want registry or ecosystems", s.Metric, s.Source)
		}
		if s.Value < 0 {
			t.Errorf("snapshot %s is negative (%d): a missing number is quality unavailable, not -1", s.Metric, s.Value)
		}
		switch s.Metric {
		case metric.DownloadsTotal, metric.Installs30d, metric.Installs90d, metric.Installs365d:
			hasDownloads = true
		case metric.Stars:
			if !caps.Stars {
				t.Errorf("returns stars but Capabilities.Stars is false")
			}
		}
		if metric.OwnerOnly(s.Metric) && !target.Verified {
			t.Errorf("owner-only metric %s collected for an unverified target", s.Metric)
		}
	}
	for m, pts := range res.Daily {
		if !knownDailyMetrics[m] {
			t.Errorf("daily metric %q is not a name in internal/metric", m)
		}
		if metric.OwnerOnly(m) && !target.Verified && len(pts) > 0 {
			t.Errorf("owner-only daily metric %s collected for an unverified target", m)
		}
		if m == metric.Downloads {
			hasDownloads = hasDownloads || len(pts) > 0
			if len(pts) > 0 && !caps.DailyDownloads {
				t.Errorf("returns daily downloads but Capabilities.DailyDownloads is false")
			}
		}
		seen := map[string]bool{}
		for _, p := range pts {
			day := p.Day.Format("2006-01-02")
			if !p.Day.Equal(connectors.Day(p.Day)) {
				t.Errorf("daily %s: %s is not midnight UTC", m, p.Day)
			}
			if seen[day] {
				t.Errorf("daily %s: day %s appears twice", m, day)
			}
			seen[day] = true
			if !validQuality[p.Quality] {
				t.Errorf("daily %s %s has quality %q", m, day, p.Quality)
			}
			if p.Value < 0 {
				t.Errorf("daily %s %s is negative (%d)", m, day, p.Value)
			}
		}
	}
	if hasDownloads && !caps.Downloads {
		t.Errorf("returns a download count but Capabilities.Downloads is false")
	}
	if len(res.Releases) > 0 && !caps.Versions {
		t.Errorf("returns releases but Capabilities.Versions is false")
	}
	if caps.Metadata && res.Listing == nil {
		t.Errorf("Capabilities.Metadata is true but Collect returned no Listing")
	}
	for _, r := range res.Releases {
		if r.Version == "" || r.PublishedAt.IsZero() {
			t.Errorf("release %+v needs a version and a date", r)
		}
	}
	for _, n := range res.Notes {
		if strings.TrimSpace(n) == "" {
			t.Errorf("empty note")
		}
	}
	return res
}

// ConformErrors checks the error contract: an identifier the registry does
// not have is connectors.ErrNotFound (retrying cannot help), and one that is
// not valid for the registry is connectors.ErrInvalidIdentifier, without a
// request being made.
func ConformErrors(t testing.TB, c connectors.Connector, missing, invalid string) {
	t.Helper()
	if _, err := c.Collect(context.Background(), connectors.Target{Identifier: missing}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Errorf("Collect(%q) on a registry without it: want ErrNotFound, got %v", missing, err)
	}
	if _, err := c.Collect(context.Background(), connectors.Target{Identifier: invalid}, nil); !errors.Is(err, connectors.ErrInvalidIdentifier) {
		t.Errorf("Collect(%q): want ErrInvalidIdentifier, got %v", invalid, err)
	}
}

// ConformCredential checks that a credential never ends up in a Result: it
// collects with a canary token and fails if the token appears anywhere in
// the serialized result (listing, notes, extra data…). Use it for connectors
// that accept a credential.
func ConformCredential(t testing.TB, c connectors.Connector, target connectors.Target, kind string) {
	t.Helper()
	const canary = "lft-canary-9f3c1e7a52d84b06"
	res, err := c.Collect(context.Background(), target, &connectors.Credential{Kind: kind, Token: canary})
	if err != nil {
		t.Fatalf("Collect with a credential: %v", err)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), canary) {
		t.Errorf("the credential token appears in the collection result")
	}
}
