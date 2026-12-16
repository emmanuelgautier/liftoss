// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// thresholds are the round numbers worth celebrating: 1, 2 and 5 times
// each power of ten from 100.
var thresholds = func() []int64 {
	var out []int64
	for p := int64(100); p <= 1_000_000_000; p *= 10 {
		out = append(out, p, 2*p, 5*p)
	}
	return out
}()

// Milestone is a threshold a metric has passed, and the next one.
type Milestone struct {
	Metric  string          `json:"metric"`
	Label   string          `json:"label"`
	Value   int64           `json:"value"`
	Quality storage.Quality `json:"quality"`
	Reached int64           `json:"reached"` // largest threshold at or below Value (0 when none)
	Next    int64           `json:"next"`    // smallest threshold above Value (0 when none)
	Note    string          `json:"note"`
}

// BestWeek is the best window of 7 consecutive tracked days.
type BestWeek struct {
	Value int64  `json:"value"`
	From  string `json:"from"`
	To    string `json:"to"`
	// Current is true when the window ends yesterday: a record in progress.
	Current bool   `json:"current"`
	Note    string `json:"note"`
}

// Milestones are a project's thresholds and its best week.
type Milestones struct {
	Items    []Milestone `json:"items"`
	BestWeek *BestWeek   `json:"best_week"`
}

// threshold returns the largest threshold <= v (0 if none) and the next one.
func threshold(v int64) (reached, next int64) {
	for _, t := range thresholds {
		if t > v {
			return reached, t
		}
		reached = t
	}
	return reached, 0
}

// BuildMilestones computes thresholds on the overview totals (so they keep
// their quality and note) and the best 7-day window of tracked downloads.
func BuildMilestones(ctx context.Context, v storage.ProjectView, now time.Time) (Milestones, error) {
	d, err := load(ctx, v, now)
	if err != nil {
		return Milestones{}, err
	}
	out := Milestones{Items: []Milestone{}}
	totals, _ := d.totalsFor(nil)
	for _, m := range totals {
		if (m.Metric != KeyInstalls && m.Metric != metric.Stars) || m.Value == nil {
			continue
		}
		r, n := threshold(*m.Value)
		out.Items = append(out.Items, Milestone{Metric: m.Metric, Label: m.Label, Value: *m.Value, Quality: m.Quality,
			Reached: r, Next: n, Note: m.Note})
	}
	yesterday := connectors.Day(now).AddDate(0, 0, -1)
	series, err := v.DailySeries(ctx, metric.Downloads, yesterday.AddDate(-5, 0, 0), yesterday)
	if err != nil {
		return Milestones{}, err
	}
	out.BestWeek = bestWeek(series, yesterday)
	return out, nil
}

// bestWeek sums the daily downloads of every channel per day and returns
// the best 7 consecutive days. A window with a day nobody tracked is not
// eligible: a gap is not a zero. Channels are summed as tracked that day, so
// adding a channel can raise the number; the note says so.
func bestWeek(series map[uuid.UUID][]storage.DailyPoint, yesterday time.Time) *BestWeek {
	perDay := map[time.Time]int64{}
	var first time.Time
	for _, pts := range series {
		for _, p := range pts {
			day := connectors.Day(p.Day)
			perDay[day] += p.Value
			if first.IsZero() || day.Before(first) {
				first = day
			}
		}
	}
	if len(perDay) < 7 {
		return nil
	}
	var best *BestWeek
	for end := first.AddDate(0, 0, 6); !end.After(yesterday); end = end.AddDate(0, 0, 1) {
		var sum int64
		ok := true
		for i := range 7 {
			v, found := perDay[end.AddDate(0, 0, -i)]
			if !found {
				ok = false
				break
			}
			sum += v
		}
		if ok && (best == nil || sum > best.Value) {
			best = &BestWeek{Value: sum, From: end.AddDate(0, 0, -6).Format(time.DateOnly), To: end.Format(time.DateOnly), Current: end.Equal(yesterday)}
		}
	}
	if best != nil {
		best.Note = "downloads of every channel tracked on those days, since " + first.Format(time.DateOnly)
	}
	return best
}
