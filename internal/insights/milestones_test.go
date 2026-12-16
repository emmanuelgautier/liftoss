// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestThreshold(t *testing.T) {
	cases := []struct{ v, reached, next int64 }{
		{0, 0, 100}, {99, 0, 100}, {100, 100, 200}, {292, 200, 500}, {13653, 10000, 20000}, {5_000_000_000, 5_000_000_000, 0},
	}
	for _, c := range cases {
		if r, n := threshold(c.v); r != c.reached || n != c.next {
			t.Errorf("threshold(%d) = %d, %d; want %d, %d", c.v, r, n, c.reached, c.next)
		}
	}
}

func TestMilestones(t *testing.T) {
	v, _ := widgetView()
	m, err := BuildMilestones(context.Background(), v, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Milestone{}
	for _, it := range m.Items {
		got[it.Metric] = it
	}
	if s := got[metric.Stars]; s.Value != 292 || s.Reached != 200 || s.Next != 500 {
		t.Errorf("stars: %+v", s)
	}
	if i := got[KeyInstalls]; i.Reached != 20000 || i.Quality == "" {
		t.Errorf("installs: %+v", i)
	}
	// 6 tracked days only (Nov 1-6): no complete 7-day window, so no record.
	if m.BestWeek != nil {
		t.Errorf("best week from 6 days: %+v", m.BestWeek)
	}
}

func TestBestWeek(t *testing.T) {
	id := uuid.New()
	start := now.AddDate(0, 0, -20)
	pts := days(connectors.Day(start), 10, 1)
	pts = append(pts, days(connectors.Day(start).AddDate(0, 0, 11), 7, 5)...) // a gap at day 10, then a better week
	yesterday := connectors.Day(now).AddDate(0, 0, -1)
	b := bestWeek(map[uuid.UUID][]storage.DailyPoint{id: pts}, yesterday)
	if b == nil || b.Value != 35 {
		t.Fatalf("best week: %+v", b)
	}
	if b.Current != (b.To == yesterday.Format(time.DateOnly)) {
		t.Errorf("current flag: %+v", b)
	}
	// With a gap in the middle of the only candidate windows, nothing qualifies.
	gap := []storage.DailyPoint{pts[0], pts[1], pts[2], pts[4], pts[5], pts[6], pts[7]}
	if b := bestWeek(map[uuid.UUID][]storage.DailyPoint{id: gap}, yesterday); b != nil {
		t.Errorf("a gap is not a zero: %+v", b)
	}
}
