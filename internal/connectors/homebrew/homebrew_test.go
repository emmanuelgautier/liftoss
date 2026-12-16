// SPDX-License-Identifier: AGPL-3.0-only

package homebrew

import (
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func client(t *testing.T, routes map[string]connectortest.Route) *Client {
	srv, hc := connectortest.New(t, routes)
	return New(hc, srv.URL, github.New(hc, srv.URL, ""))
}

func snaps(res connectors.Result) map[string]int64 {
	m := map[string]int64{}
	for _, s := range res.Snapshots {
		m[s.Metric] = s.Value
	}
	return m
}

func TestCoreFormula(t *testing.T) {
	c := client(t, map[string]connectortest.Route{"/api/formula/jq.json": {File: "testdata/formula_jq.json"}})
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "homebrew/core/jq"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := snaps(res)
	// Variants ("jq --HEAD") are installs of the same formula: summed.
	if got[metric.Installs30d] != 62536+46 || got[metric.Installs90d] != 179469+458 || got[metric.Installs365d] != 817794+3638 {
		t.Fatalf("%v", got)
	}
	if res.Listing.LatestVersion != "1.8.2" || res.Listing.License != "MIT" || res.Listing.Extra["kind"] != "formula" {
		t.Fatalf("%+v", res.Listing)
	}
}

func TestCoreCaskFallback(t *testing.T) {
	c := client(t, map[string]connectortest.Route{"/api/cask/firefox.json": {File: "testdata/cask_firefox.json"}})
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "firefox"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snaps(res)[metric.Installs30d] != 12734 || res.Listing.LatestVersion != "159.0.1" || res.Listing.Extra["kind"] != "cask" {
		t.Fatalf("%+v %v", res.Listing, snaps(res))
	}
}

func TestTap(t *testing.T) {
	c := client(t, map[string]connectortest.Route{
		"/repos/acme/homebrew-tap/contents/Casks/widget.rb":                  {File: "testdata/tap_widget.rb"},
		"/repos/acme/homebrew-tap/commits?per_page=1&path=Casks%2Fwidget.rb": {File: "testdata/commits.json"},
	})
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "acme/tap/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.LatestVersion != "0.10.0" || l.LatestVersionAt == nil || l.LatestVersionAt.Format("2006-01-02") != "2026-08-30" ||
		l.Description != "Scan your APIs for security vulnerabilities and weaknesses." || l.Extra["kind"] != "cask" {
		t.Fatalf("%+v", l)
	}
	if len(res.Snapshots) != 0 || res.Notes[0] != NoTapAnalyticsNote {
		t.Fatal("taps have no analytics: nothing may be recorded, and it must be said")
	}
	if len(res.Releases) != 1 {
		t.Fatalf("%+v", res.Releases)
	}
}

func TestNotFound(t *testing.T) {
	c := client(t, nil)
	for _, id := range []string{"nope", "o/tap/nope"} {
		if _, err := c.Collect(context.Background(), connectors.Target{Identifier: id}, nil); !errors.Is(err, connectors.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestParseRuby(t *testing.T) {
	r := parseRuby(`class Foo < Formula
  desc "A tool"
  homepage "https://foo.dev"
  url "https://github.com/o/foo/archive/refs/tags/v1.4.2.tar.gz"
  license "Apache-2.0"
end`)
	if r.version != "1.4.2" || r.desc != "A tool" || r.license != "Apache-2.0" {
		t.Fatalf("%+v", r)
	}
	if r := parseRuby(`cask "x" do
  version "2.0.1,1234"
end`); r.version != "2.0.1" {
		t.Fatalf("cask build suffix: %+v", r)
	}
	if r := parseRuby(`  version "#{foo}"`); r.version != "" {
		t.Fatal("computed versions are not guessed")
	}
}
