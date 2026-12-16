// SPDX-License-Identifier: AGPL-3.0-only

package pypi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/pypi/attrs/json":                                                 {File: "testdata/attrs.json"},
		"/api/packages/attrs/overall?mirrors=false":                        {File: "testdata/overall.json"},
		"/integrity/attrs/26.1.0/attrs-26.1.0-py3-none-any.whl/provenance": {File: "testdata/provenance-26.1.0.json"},
	})
	res, err := New(hc, srv.URL, srv.URL, false).Collect(context.Background(), connectors.Target{Identifier: "attrs"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.LatestVersion != "26.1.0" || l.License != "MIT" || l.Description != "Classes Without Boilerplate" ||
		!strings.Contains(l.RepositoryURL, "python-attrs/attrs") || len(l.Keywords) != 3 || l.LatestVersionAt == nil {
		t.Fatalf("listing: %+v", l)
	}
	// 26.1.0 has a PEP 740 attestation; the fixture server answers 404
	// (no provenance) for the four previous versions.
	sec := l.Security
	if l.HasProvenance == nil || !*l.HasProvenance || len(sec.Provenance) != 5 || !sec.Provenance[0].Attested || sec.Provenance[1].Attested {
		t.Fatalf("provenance: %+v", sec)
	}
	if sec.Maintainers != nil {
		t.Fatalf("an organization's members are not public: %v", sec.Maintainers)
	}
	d := res.Daily[metric.Downloads]
	if len(d) != 213 {
		t.Fatalf("daily: %d", len(d))
	}
	for i := 1; i < len(d); i++ {
		if !d[i].Day.After(d[i-1].Day) {
			t.Fatal("daily points must be sorted")
		}
	}
	if d[0].Quality != storage.QualityComplete {
		t.Fatal("older days are complete")
	}
	for _, r := range res.Releases {
		if isPrerelease(r.Version) {
			t.Fatalf("prerelease kept: %s", r.Version)
		}
	}
}

func TestMirrorsSetting(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/packages/my-pkg/overall?mirrors=true": {Body: `{"data":[{"category":"with_mirrors","date":"2026-01-01","downloads":7},{"category":"without_mirrors","date":"2026-01-01","downloads":5}]}`},
	})
	got, err := New(hc, srv.URL, srv.URL, true).Downloads(context.Background(), "My_Pkg")
	if err != nil || len(got) != 1 || got[0].Value != 7 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestNoStatsYetIsANote(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{"/pypi/attrs/json": {File: "testdata/attrs.json"}})
	res, err := New(hc, srv.URL, srv.URL, false).Collect(context.Background(), connectors.Target{Identifier: "attrs"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Daily[metric.Downloads]; ok || len(res.Notes) == 0 {
		t.Fatal("missing stats must be reported, never filled in")
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	_, err := New(hc, srv.URL, srv.URL, false).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestSecurityRoles(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	var p project
	p.Ownership = &struct {
		Organization string `json:"organization"`
		Roles        []struct {
			Role string `json:"role"`
			User string `json:"user"`
		} `json:"roles"`
	}{}
	p.Ownership.Roles = append(p.Ownership.Roles, struct {
		Role string `json:"role"`
		User string `json:"user"`
	}{"Owner", "woodruffw"}, struct {
		Role string `json:"role"`
		User string `json:"user"`
	}{"Owner", "di"})
	s := New(hc, srv.URL, srv.URL, false).security(context.Background(), &p, nil)
	if strings.Join(s.Maintainers, ",") != "di,woodruffw" {
		t.Fatal(s.Maintainers)
	}
}
