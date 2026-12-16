// SPDX-License-Identifier: AGPL-3.0-only

package snapcraft

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{"/v2/snaps/info/widget": {File: "testdata/widget.json"}})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	want := time.Date(2026, 8, 30, 9, 30, 1, 643606000, time.UTC)
	if l.LatestVersion != "0.10.0" || l.LatestVersionAt == nil || !l.LatestVersionAt.Equal(want) || l.License != "MIT" {
		t.Fatalf("%+v", l)
	}
	if l.Extra["icon"] != true || l.Extra["screenshots"] != 0 || len(l.Extra["categories"].([]string)) != 1 {
		t.Fatalf("store listing: %v", l.Extra)
	}
	if len(res.Snapshots) != 0 || res.Notes[0] != NoInstallsNote {
		t.Fatal("install counts are publisher-only: nothing recorded, and it is said")
	}
	if srv.Hits()[0].Header.Get("Snap-Device-Series") != "16" {
		t.Fatal("the store API requires Snap-Device-Series")
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	if _, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func credential(t *testing.T) *connectors.Credential {
	t.Helper()
	b, err := os.ReadFile("testdata/auth_vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Credential string }
	_ = json.Unmarshal(b, &v)
	return &connectors.Credential{Kind: CredentialKind, Token: v.Credential}
}

func TestPublisherMetrics(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v2/snaps/info/widget":  {File: "testdata/widget.json"},
		"/dev/api/snaps/metrics": {File: "testdata/metrics.json"},
	})
	c := New(hc, srv.URL).WithDashboard(srv.URL)
	cred := credential(t)

	// Not verified: the credential is not used.
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "widget", HasCredential: true}, cred)
	if err != nil || len(res.Daily[metric.ActiveInstalls]) != 0 || len(srv.Hits()) != 1 {
		t.Fatalf("unverified project: %v %v %d requests", res.Daily, err, len(srv.Hits()))
	}

	res, err = c.Collect(context.Background(), connectors.Target{Identifier: "widget", Verified: true}, cred)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Daily[metric.ActiveInstalls]
	// Channels are summed; a day with no value at all is left out, not 0.
	if len(got) != 2 || got[0].Value != 103 || got[1].Value != 105 {
		t.Fatalf("%+v", got)
	}
	hits := srv.Hits()
	req := hits[len(hits)-1]
	if req.Method != http.MethodPost || !strings.HasPrefix(req.Header.Get("Authorization"), "Macaroon root=") {
		t.Fatalf("%s %q", req.Method, req.Header.Get("Authorization"))
	}
}

func TestPublisherMetricsRejected(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v2/snaps/info/widget":  {File: "testdata/widget.json"},
		"/dev/api/snaps/metrics": {Status: 401, Body: `{"error_list":[{"code":"macaroon-needs-refresh"}]}`},
	})
	res, err := New(hc, srv.URL).WithDashboard(srv.URL).Collect(context.Background(),
		connectors.Target{Identifier: "widget", Verified: true}, credential(t))
	if err != nil {
		t.Fatalf("a rejected credential must not fail the public collection: %v", err)
	}
	if !strings.Contains(strings.Join(res.Notes, " "), "HTTP 401") || res.Listing.LatestVersion != "0.10.0" {
		t.Fatalf("%v", res.Notes)
	}
}

func TestPublisherBreakdowns(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v2/snaps/info/widget":  {File: "testdata/widget.json"},
		"/dev/api/snaps/metrics": {File: "testdata/metrics.json"},
	})
	res, err := New(hc, srv.URL).WithDashboard(srv.URL).Collect(context.Background(),
		connectors.Target{Identifier: "widget", Verified: true}, credential(t))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{} // "dimension/key/day" -> value
	for _, p := range res.Breakdowns[metric.ActiveInstalls] {
		got[p.Dimension+"/"+p.Key+"/"+p.Day.Format(time.DateOnly)] = p.Value
	}
	for k, want := range map[string]int64{
		"country/US/2026-11-04": 60, "country/FR/2026-11-05": 42, "country/DE/2026-11-04": 3,
		"version/0.10.0/2026-11-05": 100, "channel/stable/2026-11-04": 100, "channel/edge/2026-11-04": 3,
	} {
		if got[k] != want {
			t.Errorf("%s = %d, want %d", k, got[k], want)
		}
	}
	// A day without a value is absent, never 0; NO_DATA yields nothing.
	if _, ok := got["country/US/2026-11-06"]; ok {
		t.Error("a null value was stored")
	}
	for k := range got {
		if strings.HasPrefix(k, "os/") {
			t.Errorf("NO_DATA produced %s", k)
		}
	}
	// The split by country adds up to the installed base of the day.
	var sum int64
	for k, v := range got {
		if strings.HasPrefix(k, "country/") && strings.HasSuffix(k, "/2026-11-04") {
			sum += v
		}
	}
	if sum != 103 {
		t.Errorf("countries add up to %d, want 103", sum)
	}
	// Without a verified project nothing owner-only is returned.
	res, _ = New(hc, srv.URL).WithDashboard(srv.URL).Collect(context.Background(), connectors.Target{Identifier: "widget"}, nil)
	if len(res.Breakdowns) != 0 {
		t.Fatal("breakdowns are owner-only")
	}
}

func TestFoldBreakdownKeepsTheLargestAndSumsTheRest(t *testing.T) {
	d1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	pt := func(v int64) []storage.DailyPoint {
		return []storage.DailyPoint{{Day: d1, Value: v, Quality: storage.QualityComplete}}
	}
	pts := foldBreakdown(storage.DimCountry, map[string][]storage.DailyPoint{"US": pt(50), "FR": pt(30), "DE": pt(5), "ES": pt(4), "IT": pt(1)}, 2)
	got := map[string]int64{}
	var total int64
	for _, p := range pts {
		got[p.Key] = p.Value
		total += p.Value
	}
	if len(got) != 3 || got["US"] != 50 || got["FR"] != 30 || got[storage.OtherKey] != 10 || total != 90 {
		t.Fatalf("%v", got)
	}
	if len(foldBreakdown(storage.DimCountry, map[string][]storage.DailyPoint{"US": pt(1)}, 5)) != 1 {
		t.Fatal("no other bucket when nothing is folded")
	}
}

func TestConformance(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v2/snaps/info/widget":  {File: "testdata/widget.json"},
		"/dev/api/snaps/metrics": {File: "testdata/metrics.json"},
	})
	c := New(hc, srv.URL).WithDashboard(srv.URL)
	connectortest.Conform(t, c, connectors.Target{Identifier: "widget", Verified: true, HasCredential: true})
	connectortest.ConformErrors(t, c, "nosuchsnap", "Not A Snap")
}
