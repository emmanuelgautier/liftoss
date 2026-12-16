// SPDX-License-Identifier: AGPL-3.0-only

package ecosystems

import (
	"context"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func TestEnrich(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v1/registries/npmjs.org/packages/is-number": {File: "testdata/package.json"},
	})
	snaps, err := New(hc, srv.URL).Enrich(context.Background(), connectors.NPM, "is-number")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, s := range snaps {
		if s.Source != SourceName {
			t.Fatal("ecosyste.ms values must be marked as such (attribution)")
		}
		got[s.Metric] = s.Value
	}
	if got[metric.DependentPkgs] != 2612 || got[metric.DependentRepos] != 6502 {
		t.Fatal(got)
	}
}

func TestEnrichLeavesOutMissingValues(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v1/registries/pypi.org/packages/x": {Body: `{"name":"x","dependent_packages_count":null}`},
	})
	snaps, err := New(hc, srv.URL).Enrich(context.Background(), connectors.PyPI, "x")
	if err != nil || len(snaps) != 0 {
		t.Fatalf("null must not become 0: %v %v", snaps, err)
	}
}

func TestLookupDedupesCase(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v1/packages/lookup?repository_url=https%3A%2F%2Fgithub.com%2Facme%2Fwidget": {File: "testdata/lookup.json"},
	})
	pkgs, err := New(hc, srv.URL).Lookup(context.Background(), "https://github.com/acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0].Name != "github.com/acme/widget" || FromName(pkgs[0].Registry.Name) != "go" {
		t.Fatalf("%+v", pkgs)
	}
}
