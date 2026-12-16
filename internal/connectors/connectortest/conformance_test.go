// SPDX-License-Identifier: AGPL-3.0-only

package connectortest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// recorder collects the failures Conform reports.
type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(f string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(f, a...))
}
func (r *recorder) Fatalf(f string, a ...any) { r.Errorf(f, a...) }

type fakeConnector struct {
	reg  connectors.Registry
	caps connectors.Capabilities
	res  connectors.Result
}

func (f fakeConnector) Registry() connectors.Registry         { return f.reg }
func (f fakeConnector) Capabilities() connectors.Capabilities { return f.caps }
func (f fakeConnector) Collect(context.Context, connectors.Target, *connectors.Credential) (connectors.Result, error) {
	return f.res, nil
}

func TestConformAcceptsAWellBehavedConnector(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	r := &recorder{TB: t}
	Conform(r, fakeConnector{
		reg:  connectors.NPM,
		caps: connectors.Capabilities{Downloads: true, DailyDownloads: true, Metadata: true, Versions: true},
		res: connectors.Result{
			Snapshots: []storage.Snapshot{{Metric: metric.Versions, Value: 3, Quality: storage.QualityComplete}},
			Daily:     map[string][]storage.DailyPoint{metric.Downloads: {{Day: day, Value: 5, Quality: storage.QualityComplete}}},
			Listing:   &connectors.Listing{Name: "x"},
			Releases:  []connectors.Release{{Version: "1.0.0", PublishedAt: day}},
		},
	}, connectors.Target{Identifier: "x"})
	if len(r.errs) != 0 {
		t.Fatalf("unexpected failures: %v", r.errs)
	}
}

func TestConformCatchesContractBreaks(t *testing.T) {
	noon := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	r := &recorder{TB: t}
	Conform(r, fakeConnector{
		reg:  "madeup",
		caps: connectors.Capabilities{Metadata: true, Backfill: true},
		res: connectors.Result{
			Snapshots: []storage.Snapshot{
				{Metric: "invented_metric", Value: 1, Quality: storage.QualityComplete},
				{Metric: metric.DownloadsTotal, Value: -1, Quality: "great"},
				{Metric: metric.Views, Value: 1, Quality: storage.QualityComplete},
			},
			Daily: map[string][]storage.DailyPoint{metric.Downloads: {
				{Day: noon, Value: 1, Quality: storage.QualityComplete},
				{Day: noon, Value: 1, Quality: storage.QualityComplete},
			}},
			Releases: []connectors.Release{{Version: ""}},
		},
	}, connectors.Target{Identifier: "x"})
	got := strings.Join(r.errs, "\n")
	for _, want := range []string{
		"not in connectors.Supported()", "Capabilities.Backfill", "invented_metric", `quality "great"`, "is negative",
		"owner-only metric views", "Capabilities.Downloads is false", "DailyDownloads is false", "not midnight UTC", "appears twice",
		"Capabilities.Versions is false", "no Listing", "needs a version and a date",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Conform did not report %q; got:\n%s", want, got)
		}
	}
}
