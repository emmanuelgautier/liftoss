// SPDX-License-Identifier: AGPL-3.0-only

package npm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/is-number":                    {File: "testdata/is-number.json"},
		"/versions/is-number/last-week": {File: "testdata/versions-last-week.json"},
	})
	// Any range request returns the recorded October range.
	c := New(hc, srv.URL, srv.URL)
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "is-number"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Listing.LatestVersion != "7.0.0" || res.Listing.License != "MIT" ||
		!strings.Contains(res.Listing.RepositoryURL, "jonschlinkert/is-number") || len(res.Listing.Keywords) == 0 {
		t.Fatalf("listing: %+v", res.Listing)
	}
	if res.Listing.HasProvenance == nil || *res.Listing.HasProvenance {
		t.Fatal("is-number@7.0.0 has no attestations")
	}
	sec := res.Listing.Security
	if sec == nil || len(sec.Provenance) != 15 || sec.Provenance[0].Version != "7.0.0" || sec.Provenance[0].Attested {
		t.Fatalf("provenance: %+v", sec)
	}
	if strings.Join(sec.Maintainers, ",") != "doowb,jonschlinkert,realityking" {
		t.Fatalf("maintainers: %v", sec.Maintainers)
	}
	if sec.VersionDownloads["7.0.0"] == 0 || sec.DownloadsPeriod != "last-week" {
		t.Fatalf("version downloads: %v", sec.VersionDownloads)
	}
	if len(res.Releases) != 15 {
		t.Fatalf("releases: %d", len(res.Releases))
	}
	for _, s := range res.Snapshots {
		if s.Metric == metric.Versions && s.Value != 15 {
			t.Fatalf("versions: %d", s.Value)
		}
	}
}

func TestDownloadsChunksAndFiltersDays(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/downloads/range/2026-10-01:2026-10-30/is-number": {File: "testdata/range.json"},
	})
	c := New(hc, srv.URL, srv.URL)
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	points, err := c.Downloads(context.Background(), "is-number", from, from.AddDate(0, 0, 29))
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, p := range points {
		sum += p.Value
	}
	if len(points) != 30 || sum != 727331503 {
		t.Fatalf("got %d points, sum %d", len(points), sum)
	}

	// A three-year backfill is split into 365-day requests; ranges the API
	// answers with 404 (before the package existed) are skipped, not errors.
	srv2, hc2 := connectortest.New(t, nil)
	c2 := New(hc2, srv2.URL, srv2.URL)
	start := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := c2.Downloads(context.Background(), "x", start, start.AddDate(3, 0, 0)); err != nil {
		t.Fatal(err)
	}
	hits := srv2.Hits()
	if len(hits) != 4 {
		t.Fatalf("want 4 chunked requests, got %d", len(hits))
	}
	if !strings.HasSuffix(hits[0].URL.Path, "/2023-01-01:2023-12-31/x") {
		t.Fatalf("first chunk: %s", hits[0].URL.Path)
	}
}

func TestScopedNameEscaping(t *testing.T) {
	if got := escape("@tanstack/react-query"); got != "@tanstack%2Freact-query" {
		t.Fatal(got)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	_, err := New(hc, srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestTrimLeadingZeros(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/downloads/range/2026-10-01:2026-10-03/new": {Body: `{"downloads":[{"day":"2026-10-01","downloads":0},{"day":"2026-10-02","downloads":5},{"day":"2026-10-03","downloads":0}]}`},
	})
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	got, err := New(hc, srv.URL, srv.URL).Backfill(context.Background(), connectors.Target{Identifier: "new"}, from, from.AddDate(0, 0, 2))
	if err != nil {
		t.Fatal(err)
	}
	if d := got[metric.Downloads]; len(d) != 2 || d[0].Value != 5 {
		t.Fatalf("%+v", d)
	}
}

func TestSecurityProvenance(t *testing.T) {
	p := packument{Versions: map[string]pkgVersion{}}
	signed := p.Versions["2.0.0"]
	signed.Dist.Attestations = json.RawMessage(`{"url":"https://registry.npmjs.org/-/npm/v1/attestations/x@2.0.0"}`)
	p.Versions["2.0.0"] = signed
	p.Versions["1.0.0"] = p.Versions["3.0.0"]
	rel := []connectors.Release{{Version: "2.0.0"}, {Version: "1.0.0"}}
	s := p.security(rel)
	if !s.Provenance[0].Attested || s.Provenance[1].Attested {
		t.Fatalf("%+v", s.Provenance)
	}
}

func TestListingFacts(t *testing.T) {
	p := packument{Name: "x", DistTags: map[string]string{"latest": "1.0.0"}, Readme: "ERROR: No README data found!",
		Versions: map[string]pkgVersion{"1.0.0": {Bugs: json.RawMessage(`{"url":"https://github.com/o/x/issues"}`), Funding: json.RawMessage(`[]`)}}}
	l := p.listing()
	if l.Extra["readme"] != false || l.Extra["bugs"] != "https://github.com/o/x/issues" || l.Extra["funding"] != false {
		t.Fatalf("%v", l.Extra)
	}
	p.Readme = "# x"
	p.Versions["1.0.0"] = pkgVersion{Bugs: json.RawMessage(`"https://example.com/bugs"`), Funding: json.RawMessage(`{"type":"github","url":"https://github.com/sponsors/o"}`)}
	l = p.listing()
	if l.Extra["readme"] != true || l.Extra["bugs"] != "https://example.com/bugs" || l.Extra["funding"] != true {
		t.Fatalf("%v", l.Extra)
	}
}

func TestConformance(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/is-number":                    {File: "testdata/is-number.json"},
		"/versions/is-number/last-week": {File: "testdata/versions-last-week.json"},
	})
	c := New(hc, srv.URL, srv.URL)
	connectortest.Conform(t, c, connectors.Target{Identifier: "is-number"})
	connectortest.ConformErrors(t, c, "no-such-package", "Not A Package!")
}
