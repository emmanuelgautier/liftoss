// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// The adoption index compares each channel with its own past, so no weight
// between units (a pull, a download, an install) is ever chosen.
const (
	adoptionWindow      = 30  // days in "recent" and in each rolling total
	adoptionBaseline    = 365 // days of rolling totals the "typical" level is taken over
	adoptionMinHistory  = 90  // days of history a channel needs, before the recent window
	adoptionMinWindows  = adoptionMinHistory - adoptionWindow + 1
	adoptionFormulaText = "Per channel: 100 × downloads of the last 30 days ÷ the median of its rolling 30-day totals over the previous 12 months. " +
		"Project index: the channel indexes averaged with each channel's share of the recent downloads as weight. " +
		"A channel needs 90 days of daily history before the last 30 days; a missing day is never counted as zero."
)

// AdoptionChannel is one channel's contribution to the index.
type AdoptionChannel struct {
	DistributionID uuid.UUID       `json:"distribution_id"`
	Registry       string          `json:"registry"`
	Identifier     string          `json:"identifier"`
	Recent         int64           `json:"recent"`
	Typical        int64           `json:"typical"`
	Index          float64         `json:"index"`
	Weight         float64         `json:"weight"` // share of the recent downloads of the included channels, 0 to 1
	Quality        storage.Quality `json:"quality"`
}

// AdoptionLeftOut is a channel that is not in the index, and why.
type AdoptionLeftOut struct {
	DistributionID uuid.UUID `json:"distribution_id"`
	Registry       string    `json:"registry"`
	Identifier     string    `json:"identifier"`
	Reason         string    `json:"reason"`
}

// Adoption is a project's adoption index relative to its own history.
type Adoption struct {
	// Index is nil when no channel qualifies. 100 means "as usual".
	Index    *float64          `json:"index"`
	Quality  storage.Quality   `json:"quality"`
	Channels []AdoptionChannel `json:"channels"`
	LeftOut  []AdoptionLeftOut `json:"left_out"`
	Formula  string            `json:"formula"`
	Note     string            `json:"note"`
}

// qualityRank orders qualities from the best to the worst.
func qualityRank(q storage.Quality) int {
	switch q {
	case storage.QualityComplete:
		return 0
	case storage.QualityPartial:
		return 1
	case storage.QualityEstimated:
		return 2
	}
	return 3
}

// BuildAdoption computes the index from the daily downloads of every
// channel. Stars and dependents are not install-like and are left out;
// Snap's installed base is a stock, not a flow, so it is left out too.
func BuildAdoption(ctx context.Context, v storage.ProjectView, now time.Time) (Adoption, error) {
	out := Adoption{Channels: []AdoptionChannel{}, LeftOut: []AdoptionLeftOut{}, Formula: adoptionFormulaText}
	dists, err := v.Distributions(ctx)
	if err != nil {
		return out, err
	}
	yesterday := connectors.Day(now).AddDate(0, 0, -1)
	series, err := v.DailySeries(ctx, metric.Downloads, yesterday.AddDate(0, 0, -(adoptionBaseline+adoptionWindow)), yesterday)
	if err != nil {
		return out, err
	}
	for _, dist := range dists {
		pts, ok := series[dist.ID]
		if !ok {
			continue // not a channel with daily downloads (stars, installs windows…)
		}
		ch, reason := adoptionChannel(pts, yesterday)
		if reason != "" {
			out.LeftOut = append(out.LeftOut, AdoptionLeftOut{DistributionID: dist.ID, Registry: dist.Registry, Identifier: dist.Identifier, Reason: reason})
			continue
		}
		ch.DistributionID, ch.Registry, ch.Identifier = dist.ID, dist.Registry, dist.Identifier
		out.Channels = append(out.Channels, ch)
	}
	var recent int64
	for _, c := range out.Channels {
		recent += c.Recent
	}
	switch {
	case len(out.Channels) == 0:
		out.Quality = storage.QualityUnavailable
		out.Note = "No channel has enough daily history yet."
		return out, nil
	case recent == 0:
		out.Quality = storage.QualityUnavailable
		out.Note = "No downloads in the last 30 days on the channels with history: the weights are undefined."
		return out, nil
	}
	worst := storage.QualityComplete
	var idx float64
	for i := range out.Channels {
		c := &out.Channels[i]
		c.Weight = float64(c.Recent) / float64(recent)
		idx += c.Weight * c.Index
		if qualityRank(c.Quality) > qualityRank(worst) {
			worst = c.Quality
		}
	}
	idx = round1(idx)
	out.Index, out.Quality = &idx, worst
	sort.SliceStable(out.Channels, func(i, j int) bool { return out.Channels[i].Weight > out.Channels[j].Weight })
	out.Note = "Relative to the project's own history: it says whether adoption grows or shrinks, not how large it is, and it is not comparable between projects."
	return out, nil
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// adoptionChannel returns the channel's figures, or the reason it is left out.
func adoptionChannel(pts []storage.DailyPoint, yesterday time.Time) (AdoptionChannel, string) {
	byDay := make(map[time.Time]storage.DailyPoint, len(pts))
	for _, p := range pts {
		byDay[connectors.Day(p.Day)] = p
	}
	quality := storage.QualityComplete
	note := func(p storage.DailyPoint) {
		if qualityRank(p.Quality) > qualityRank(quality) {
			quality = p.Quality
		}
	}
	// windowSum is the total of the 30 days ending on end, false if a day is missing.
	windowSum := func(end time.Time) (int64, bool) {
		var sum int64
		for i := range adoptionWindow {
			p, ok := byDay[end.AddDate(0, 0, -i)]
			if !ok || p.Quality == storage.QualityUnavailable {
				return 0, false
			}
			sum += p.Value
		}
		return sum, true
	}
	recent, ok := windowSum(yesterday)
	if !ok {
		return AdoptionChannel{}, "a day is missing from the last 30 days"
	}
	var totals []int64
	for end := yesterday.AddDate(0, 0, -adoptionWindow); end.After(yesterday.AddDate(0, 0, -adoptionWindow-adoptionBaseline)); end = end.AddDate(0, 0, -1) {
		if s, ok := windowSum(end); ok {
			totals = append(totals, s)
		}
	}
	if len(totals) < adoptionMinWindows {
		return AdoptionChannel{}, fmt.Sprintf("not enough history (needs %d days of daily values before the last 30)", adoptionMinHistory)
	}
	sort.Slice(totals, func(i, j int) bool { return totals[i] < totals[j] })
	typical := totals[len(totals)/2]
	if len(totals)%2 == 0 {
		typical = (totals[len(totals)/2-1] + totals[len(totals)/2]) / 2
	}
	if typical == 0 {
		return AdoptionChannel{}, "its usual level is zero, so a ratio is undefined"
	}
	for i := range adoptionWindow + adoptionBaseline {
		if p, ok := byDay[yesterday.AddDate(0, 0, -i)]; ok {
			note(p)
		}
	}
	return AdoptionChannel{Recent: recent, Typical: typical, Index: round1(100 * float64(recent) / float64(typical)), Quality: quality}, ""
}
