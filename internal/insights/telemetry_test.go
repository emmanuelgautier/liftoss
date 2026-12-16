// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

func d(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func kindOf(s TelemetrySummary, kind string) TelemetryKind {
	for _, k := range s.Kinds {
		if k.Kind == kind {
			return k
		}
	}
	return TelemetryKind{}
}

func TestBuildTelemetryThresholdAndOther(t *testing.T) {
	b := storage.TelemetryBeacon
	rows := []storage.TelemetryRow{
		{Kind: b, Day: d("2026-11-01"), Count: 40},
		{Kind: b, Day: d("2026-11-01"), DimKey: telemetry.DimUnique, Count: 30},
		{Kind: b, Day: d("2026-11-01"), DimKey: telemetry.DimPath, DimValue: "/docs", Count: 25},
		{Kind: b, Day: d("2026-11-01"), DimKey: telemetry.DimPath, DimValue: "/rare", Count: 3},
		{Kind: b, Day: d("2026-11-01"), DimKey: telemetry.DimPath, DimValue: telemetry.OtherValue, Count: 12},
		{Kind: b, Day: d("2026-11-02"), Count: 5},
		{Kind: b, Day: d("2026-11-02"), DimKey: telemetry.DimPath, DimValue: "/docs", Count: 5},
		{Kind: b, Day: d("2026-11-02"), DimKey: telemetry.DimCountry, DimValue: "FR", Count: 5},
	}
	s := BuildTelemetry(rows, d("2026-11-01"), d("2026-11-03"), d("2026-11-03"), 10)
	k := kindOf(s, b)
	if k.Total != 45 || k.Unique != 30 || len(k.Points) != 2 {
		t.Fatalf("%+v", k)
	}
	if k.Points[1].Unique != nil {
		t.Error("a day without distinct-visitor counter must have unique = null, not 0")
	}
	path := k.Breakdowns[0]
	// /docs is 25 on day 1 but 5 (below k) on day 2: only the day-1 bucket shows.
	if path.Dimension != telemetry.DimPath || len(path.Items) != 1 || path.Items[0].Count != 25 || path.Other != 3+12+5 {
		t.Fatalf("%+v", path)
	}
	// FR has 5 hits: hidden entirely.
	for _, br := range k.Breakdowns {
		for _, it := range br.Items {
			if it.Value == "FR" {
				t.Fatal("a bucket below the minimum count must not be shown")
			}
		}
	}
}

func TestBuildTelemetrySpikeAndCamo(t *testing.T) {
	p := storage.TelemetryPixel
	var rows []storage.TelemetryRow
	for i := range 20 {
		rows = append(rows, storage.TelemetryRow{Kind: p, Day: d("2026-10-01").AddDate(0, 0, i), Count: 10})
	}
	rows = append(rows,
		storage.TelemetryRow{Kind: p, Day: d("2026-10-21"), Count: 500},
		storage.TelemetryRow{Kind: p, Day: d("2026-10-21"), DimKey: telemetry.DimSource, DimValue: telemetry.SourceGitHubReadme, Count: 500},
		storage.TelemetryRow{Kind: p, Day: d("2026-10-22"), Count: 12},
	)
	s := BuildTelemetry(rows, d("2026-10-15"), d("2026-10-22"), d("2026-10-22"), 10)
	k := kindOf(s, p)
	var spike, today TelemetryPoint
	for _, pt := range k.Points {
		switch pt.Day {
		case "2026-10-21":
			spike = pt
		case "2026-10-22":
			today = pt
		}
	}
	if !spike.Spike || spike.Quality != storage.QualityEstimated {
		t.Fatalf("spike: %+v", spike)
	}
	if today.Spike || today.Quality != storage.QualityPartial {
		t.Fatalf("today: %+v", today)
	}
	if k.Quality != storage.QualityEstimated || len(k.Notes) != 2 {
		t.Fatalf("%+v", k)
	}
	// The window starts on 2026-10-15: earlier days only feed the median.
	if k.Points[0].Day != "2026-10-15" || k.Total != 6*10+500+12 {
		t.Fatalf("points %v total %d", k.Points[0], k.Total)
	}
}

func TestBuildTelemetryNoSpikeWithoutHistory(t *testing.T) {
	r := storage.TelemetryRedirect
	rows := []storage.TelemetryRow{{Kind: r, Day: d("2026-11-01"), Count: 1}, {Kind: r, Day: d("2026-11-02"), Count: 900}}
	k := kindOf(BuildTelemetry(rows, d("2026-11-01"), d("2026-11-02"), d("2026-11-05"), 10), r)
	if k.Points[1].Spike {
		t.Fatal("a launch day must not be flagged without a week of history")
	}
}
