// SPDX-License-Identifier: AGPL-3.0-only

package crates

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v1/crates/serde_yaml":           {File: "testdata/crate.json"},
		"/api/v1/crates/serde_yaml/downloads": {File: "testdata/downloads.json"},
		"/api/v1/crates/serde_yaml/owners":    {File: "testdata/owners.json"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "serde_yaml"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, s := range res.Snapshots {
		got[s.Metric] = s.Value
	}
	if got[metric.DownloadsTotal] != 463874111 || got[metric.Versions] != 86 {
		t.Fatalf("%v", got)
	}
	l := res.Listing
	if l.LatestVersion != "0.9.34+deprecated" || l.License != "MIT OR Apache-2.0" || l.LatestVersionAt == nil {
		t.Fatalf("%+v", l)
	}
	d := res.Daily[metric.Downloads]
	var sum int64
	for i, p := range d {
		sum += p.Value
		if i > 0 && !p.Day.After(d[i-1].Day) {
			t.Fatal("daily points must be sorted")
		}
	}
	// Per-version downloads plus "extra_downloads" (older versions).
	if len(d) != 90 || sum != 99990716 {
		t.Fatalf("%d days, sum %d", len(d), sum)
	}
	if len(res.Releases) == 0 {
		t.Fatal("releases")
	}
	if m := l.Security.Maintainers; len(m) != 3 || m[0] != "alice" || m[2] != "zed" {
		t.Fatalf("owners, sorted: %v", m)
	}
}

func TestBackfillWindow(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{"/api/v1/crates/serde_yaml/downloads": {File: "testdata/downloads.json"}})
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	got, err := New(hc, srv.URL).Backfill(context.Background(), connectors.Target{Identifier: "serde_yaml"}, from, from.AddDate(0, 0, 2))
	if err != nil || len(got[metric.Downloads]) != 3 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	if _, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestConformance(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/api/v1/crates/serde_yaml":           {File: "testdata/crate.json"},
		"/api/v1/crates/serde_yaml/downloads": {File: "testdata/downloads.json"},
		"/api/v1/crates/serde_yaml/owners":    {File: "testdata/owners.json"},
	})
	c := New(hc, srv.URL)
	connectortest.Conform(t, c, connectors.Target{Identifier: "serde_yaml"})
	connectortest.ConformErrors(t, c, "nosuchcrate", "../etc")
}
