// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func adoptionView(daily map[string][]storage.DailyPoint) *fakeView {
	v := &fakeView{daily: map[string]map[uuid.UUID][]storage.DailyPoint{metric.Downloads: {}}}
	for reg, pts := range daily {
		id := uuid.New()
		v.dists = append(v.dists, storage.Distribution{ID: id, Registry: reg, Identifier: "acme/widget", Enabled: true})
		v.daily[metric.Downloads][id] = pts
	}
	return v
}

// series is n days ending yesterday, every day worth perDay.
func series(n int, perDay int64) []storage.DailyPoint {
	yesterday := connectors.Day(now).AddDate(0, 0, -1)
	return days(yesterday.AddDate(0, 0, -(n-1)), n, perDay)
}

func TestAdoptionRelativeToOwnHistory(t *testing.T) {
	// npm: 10/day for a year, then 13/day for the last 30 days → 130.
	npm := append(series(365, 10)[:335], days(connectors.Day(now).AddDate(0, 0, -30), 30, 13)...)
	// pypi: steady at 5/day → 100.
	v := adoptionView(map[string][]storage.DailyPoint{"npm": npm, "pypi": series(365, 5)})
	a, err := BuildAdoption(context.Background(), v, now)
	if err != nil {
		t.Fatal(err)
	}
	if a.Index == nil || len(a.Channels) != 2 {
		t.Fatalf("%+v", a)
	}
	by := map[string]AdoptionChannel{}
	for _, c := range a.Channels {
		by[c.Registry] = c
	}
	if c := by["npm"]; c.Index != 130 || c.Recent != 390 || c.Typical != 300 {
		t.Errorf("npm: %+v", c)
	}
	if c := by["pypi"]; c.Index != 100 {
		t.Errorf("pypi: %+v", c)
	}
	// weights are the shares of the recent volume: 390 of 540
	want := round1(390.0/540*130 + 150.0/540*100)
	if *a.Index != want {
		t.Errorf("index %v, want %v", *a.Index, want)
	}
	if a.Quality != storage.QualityComplete || a.Formula == "" {
		t.Errorf("quality/formula: %+v", a)
	}
}

func TestAdoptionLeavesOutWhatItCannotJudge(t *testing.T) {
	gap := series(365, 10)
	gap = append(gap[:350], gap[351:]...) // a day missing in the last 30 days
	v := adoptionView(map[string][]storage.DailyPoint{
		"npm":       series(365, 10),
		"crates":    series(100, 10), // only 70 days of history before the last 30
		"pypi":      gap,
		"dockerhub": series(365, 0), // always zero
	})
	a, _ := BuildAdoption(context.Background(), v, now)
	if len(a.Channels) != 1 || a.Channels[0].Registry != "npm" {
		t.Fatalf("channels: %+v", a.Channels)
	}
	if len(a.LeftOut) != 3 {
		t.Errorf("left out: %+v", a.LeftOut)
	}
}

func TestAdoptionQualityIsTheWorstInput(t *testing.T) {
	pts := series(365, 10)
	pts[100].Quality = storage.QualityEstimated
	a, _ := BuildAdoption(context.Background(), adoptionView(map[string][]storage.DailyPoint{"pypi": pts}), now)
	if a.Index == nil || a.Quality != storage.QualityEstimated {
		t.Errorf("%+v", a)
	}
}

func TestAdoptionNothingToShow(t *testing.T) {
	a, _ := BuildAdoption(context.Background(), adoptionView(map[string][]storage.DailyPoint{"npm": series(40, 10)}), now)
	if a.Index != nil || a.Quality != storage.QualityUnavailable || a.Note == "" {
		t.Errorf("%+v", a)
	}
	// history, but nothing downloaded recently: the weights are undefined
	quiet := append(series(365, 10)[:335], days(connectors.Day(now).AddDate(0, 0, -30), 30, 0)...)
	a, _ = BuildAdoption(context.Background(), adoptionView(map[string][]storage.DailyPoint{"npm": quiet}), now)
	if a.Index != nil {
		t.Errorf("%+v", a)
	}
}

func TestAdoptionBadge(t *testing.T) {
	up := append(series(365, 10)[:335], days(connectors.Day(now).AddDate(0, 0, -30), 30, 13)...)
	b, err := AdoptionBadge(context.Background(), adoptionView(map[string][]storage.DailyPoint{"npm": up}), now)
	if err != nil || b.Message != "↑ 30%" || b.Color != ColorBlue {
		t.Errorf("%+v %v", b, err)
	}
	b, _ = AdoptionBadge(context.Background(), adoptionView(map[string][]storage.DailyPoint{"npm": series(365, 10)}), now)
	if b.Message != "steady" {
		t.Errorf("%+v", b)
	}
	b, _ = AdoptionBadge(context.Background(), adoptionView(map[string][]storage.DailyPoint{"npm": series(20, 10)}), now)
	if b.Message != "n/a" || b.Color != ColorGrey {
		t.Errorf("%+v", b)
	}
}
