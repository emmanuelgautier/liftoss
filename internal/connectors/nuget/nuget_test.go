// SPDX-License-Identifier: AGPL-3.0-only

package nuget

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

const (
	searchURI = "/query?prerelease=true&q=packageid%3Aacme.widget&semVerLevel=2.0.0&take=1"
	missURI   = "/query?prerelease=true&q=packageid%3Ano-such-thing&semVerLevel=2.0.0&take=1"
	indexURI  = "/v3/registration5-gz-semver2/acme.widget/index.json"
)

func TestCollectPagedRegistration(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		searchURI: {File: "testdata/search.json"},
		indexURI:  {File: "testdata/registration-paged.json"},
		"/v3/registration5-gz-semver2/acme.widget/page/1.3.0/2.0.0-beta.1.json": {File: "testdata/registration-page-2.json"},
	})
	c := New(hc, srv.URL)
	res := connectortest.Conform(t, c, connectors.Target{Identifier: "Acme.Widget"})
	got := map[string]int64{}
	for _, s := range res.Snapshots {
		got[s.Metric] = s.Value
	}
	if got[metric.DownloadsTotal] != 1234567 || got[metric.Versions] != 5 {
		t.Fatalf("%v", got)
	}
	if len(res.Daily) != 0 {
		t.Errorf("nuget.org publishes no daily downloads: %v", res.Daily)
	}
	l := res.Listing
	// The latest version is the highest listed stable one (1.3.0), not the
	// prerelease the search reports, and the unlisted 1.4.0 does not count.
	if l.Name != "Acme.Widget" || l.LatestVersion != "1.3.0" || l.License != "MIT" || l.LatestVersionAt == nil || l.LatestVersionAt.Year() != 2026 {
		t.Fatalf("%+v", l)
	}
	if l.Homepage != "https://github.com/acme/widget" || len(l.Keywords) != 2 || l.Extra["verified"] != true {
		t.Fatalf("%+v", l)
	}
	if m := l.Security.Maintainers; len(m) != 2 || m[0] != "acme" || m[1] != "zed" {
		t.Fatalf("owners, sorted: %v", m)
	}
	// Releases are stable and listed only, newest first.
	if len(res.Releases) != 1 || res.Releases[0].Version != "1.3.0" ||
		res.Releases[0].URL != "https://www.nuget.org/packages/Acme.Widget/1.3.0" {
		t.Fatalf("%+v", res.Releases)
	}
}

func TestCollectInlineRegistration(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		searchURI: {File: "testdata/search.json"},
		indexURI:  {File: "testdata/registration-inline.json"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme.widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Listing.LatestVersion != "1.3.0" || len(res.Releases) != 2 || res.Releases[0].Version != "1.3.0" || res.Releases[1].Version != "1.2.0" {
		t.Fatalf("%+v %+v", res.Listing, res.Releases)
	}
}

func TestRegistrationIsABonus(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		searchURI: {File: "testdata/search.json"},
		indexURI:  {Status: http.StatusServiceUnavailable, Body: "down"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme.widget"}, nil)
	if err != nil {
		t.Fatalf("a failing registration must not fail the collection: %v", err)
	}
	// Without it the listing keeps what the search says; no invented date.
	if res.Listing.LatestVersion != "2.0.0-beta.1" || res.Listing.LatestVersionAt != nil || len(res.Releases) != 0 {
		t.Fatalf("%+v %+v", res.Listing, res.Releases)
	}
}

func TestErrors(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{missURI: {File: "testdata/search-empty.json"}})
	// The search answers 200 with no hit for a package nuget.org does not have.
	connectortest.ConformErrors(t, New(hc, srv.URL), "no-such-thing", "../etc")
}

func TestAnotherPackageIsNotTheOneAsked(t *testing.T) {
	// A search hit for a different id (prefix matching) is not a match.
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/query?prerelease=true&q=packageid%3Aacme.wid&semVerLevel=2.0.0&take=1": {File: "testdata/search.json"},
	})
	_, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme.wid"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestPageURLFromAResponseIsNotFollowed(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		searchURI: {File: "testdata/search.json"},
		indexURI:  {Body: `{"items":[{"@id":"https://evil.example/v3/registration5-gz-semver2/acme.widget/page/1/2.json","count":1}]}`},
		"/v3/registration5-gz-semver2/acme.widget/page/1/2.json": {File: "testdata/registration-page-2.json"},
	})
	if _, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme.widget"}, nil); err != nil {
		t.Fatal(err)
	}
	// Only the path of the page was used, on the registration host.
	found := false
	for _, r := range srv.Hits() {
		found = found || strings.HasSuffix(r.URL.Path, "/page/1/2.json")
	}
	if !found {
		t.Fatal("the page was not fetched from the configured registration host")
	}
}
