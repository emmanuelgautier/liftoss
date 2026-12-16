// SPDX-License-Identifier: AGPL-3.0-only

package chocolatey

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func TestCollect(t *testing.T) {
	// The recorded first page links to a second (empty) page on
	// community.chocolatey.org: the link is followed on the configured host.
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v2/FindPackagesById()": {File: "testdata/page1.xml"},
		"/api/v2/FindPackagesById":   {File: "testdata/page2.xml"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "Widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(srv.Hits()) != 2 || !strings.Contains(srv.Hits()[1].URL.RawQuery, "skiptoken") {
		t.Fatalf("pagination: %d requests", len(srv.Hits()))
	}
	for _, s := range res.Snapshots {
		if s.Metric == metric.DownloadsTotal || s.Metric == metric.Downloads {
			t.Fatal("the feed's download counts are wrong: none may be recorded")
		}
		if s.Metric == metric.Versions && s.Value != 17 {
			t.Fatalf("versions: %d", s.Value)
		}
	}
	l := res.Listing
	// The feed flags several versions as "latest": the highest approved wins.
	if l.LatestVersion != "0.10.0" || l.LatestVersionAt == nil || l.LatestVersionAt.Format("2006-01-02") != "2026-08-30" {
		t.Fatalf("%+v", l)
	}
	if len(l.Keywords) != 5 || len(res.Releases) != 17 || res.Notes[0] != NoDownloadsNote {
		t.Fatalf("%v %d %v", l.Keywords, len(res.Releases), res.Notes)
	}
}

func TestRebaseStaysOnHost(t *testing.T) {
	c := New(nil, "https://community.chocolatey.org")
	if got := c.rebase("https://evil.example/api/v2/FindPackagesById?id='x'"); !strings.HasPrefix(got, "https://community.chocolatey.org/api/v2/") {
		t.Fatal(got)
	}
	if got := c.rebase("https://evil.example/elsewhere"); got != "" {
		t.Fatal(got)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{"/api/v2/FindPackagesById()": {Body: `<feed xmlns="http://www.w3.org/2005/Atom"></feed>`}})
	if _, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}
