// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

// TelemetryLookback is how many days before a window BuildTelemetry needs
// to detect inflated days (the median of the 28 previous days).
const TelemetryLookback = 28

// spikeFactor flags a day above this multiple of the 28-day median.
const spikeFactor = 10

// spikeMinimum keeps tiny projects (median 0 or 1) from being flagged for a
// handful of hits.
const spikeMinimum = 50

// minSpikeHistory is the number of earlier days with data needed before a
// day can be flagged.
const minSpikeHistory = 7

// maxBreakdownItems bounds each breakdown; the rest is "other".
const maxBreakdownItems = 20

// TelemetryPoint is one day of one telemetry kind. Unique is null when no
// visitor could be de-duplicated (GitHub's proxy, DNT, Sec-GPC only).
type TelemetryPoint struct {
	Day     string          `json:"day"`
	Value   int64           `json:"value"`
	Unique  *int64          `json:"unique"`
	Quality storage.Quality `json:"quality"`
	// Spike is set when the day is more than 10× the 28-day median.
	Spike bool `json:"spike"`
}

// BreakdownItem is one dimension value.
type BreakdownItem struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// Breakdown is a dimension over the window. Day buckets below the minimum
// count are merged into Other, never shown.
type Breakdown struct {
	Dimension string          `json:"dimension"`
	Items     []BreakdownItem `json:"items"`
	Other     int64           `json:"other"`
}

// TelemetryKind sums one kind (pixel, beacon, redirect) over the window.
type TelemetryKind struct {
	Kind  string `json:"kind"`
	Total int64  `json:"total"`
	// Unique sums daily distinct visitors (a visitor coming back on
	// another day counts again).
	Unique     int64            `json:"unique"`
	Quality    storage.Quality  `json:"quality"`
	Notes      []string         `json:"notes"`
	Points     []TelemetryPoint `json:"points"`
	Breakdowns []Breakdown      `json:"breakdowns"`
}

// TelemetrySummary is BuildTelemetry's result.
type TelemetrySummary struct {
	From              string          `json:"from"`
	To                string          `json:"to"`
	MinBreakdownCount int             `json:"min_breakdown_count"`
	Kinds             []TelemetryKind `json:"kinds"`
}

var telemetryKinds = []string{storage.TelemetryPixel, storage.TelemetryBeacon, storage.TelemetryRedirect, storage.TelemetryClient}

var breakdownOrder = map[string][]string{
	storage.TelemetryPixel:    {telemetry.DimSource, telemetry.DimCountry},
	storage.TelemetryBeacon:   {telemetry.DimPath, telemetry.DimReferrerHost, telemetry.DimCountry},
	storage.TelemetryRedirect: {telemetry.DimAsset, telemetry.DimVersion, telemetry.DimCountry},
	storage.TelemetryClient:   {telemetry.DimClient, telemetry.DimProtocol},
}

// BuildTelemetry summarizes telemetry counters between from and to
// (inclusive). rows may start TelemetryLookback days before from, for spike
// detection. Breakdown buckets with fewer than k hits on a day are merged
// into "other". today is the current UTC day (its counts are partial).
func BuildTelemetry(rows []storage.TelemetryRow, from, to, today time.Time, k int) TelemetrySummary {
	from, to, today = day(from), day(to), day(today)
	out := TelemetrySummary{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), MinBreakdownCount: k}
	type dayKey struct {
		kind string
		day  time.Time
	}
	totals := map[dayKey]int64{}
	uniques := map[dayKey]int64{}
	capped := map[dayKey]bool{}
	camo := map[string]bool{}
	type bucket struct{ kind, dim, value string }
	sums := map[bucket]int64{}
	other := map[[2]string]int64{}
	for _, r := range rows {
		d := day(r.Day)
		dk := dayKey{r.Kind, d}
		switch r.DimKey {
		case "":
			totals[dk] += r.Count
			continue
		case telemetry.DimUnique:
			uniques[dk] += r.Count
			continue
		case telemetry.DimUniqueCapped:
			capped[dk] = true
			continue
		}
		if d.Before(from) || d.After(to) {
			continue
		}
		if r.DimKey == telemetry.DimSource && r.DimValue == telemetry.SourceGitHubReadme {
			camo[r.Kind] = true
		}
		if r.Count < int64(k) || r.DimValue == telemetry.OtherValue {
			other[[2]string{r.Kind, r.DimKey}] += r.Count
			continue
		}
		sums[bucket{r.Kind, r.DimKey, r.DimValue}] += r.Count
	}

	for _, kind := range telemetryKinds {
		tk := TelemetryKind{Kind: kind, Quality: storage.QualityComplete, Notes: []string{}, Points: []TelemetryPoint{}, Breakdowns: []Breakdown{}}
		// Days without any counter are left out (no hit, or telemetry off):
		// absent, never 0. The median only uses days with data.
		var history []int64
		for d := from.AddDate(0, 0, -TelemetryLookback); !d.After(to); d = d.AddDate(0, 0, 1) {
			n, ok := totals[dayKey{kind, d}]
			if !ok {
				continue
			}
			window := history[max(0, len(history)-TelemetryLookback):]
			history = append(history, n)
			if d.Before(from) {
				continue
			}
			p := TelemetryPoint{Day: d.Format(time.DateOnly), Value: n, Quality: storage.QualityComplete}
			if u, ok := uniques[dayKey{kind, d}]; ok {
				p.Unique = &u
				tk.Unique += u
			}
			if capped[dayKey{kind, d}] {
				p.Quality = storage.QualityPartial
			}
			if len(window) >= minSpikeHistory && n >= spikeMinimum && n > spikeFactor*max(median(window), 1) {
				p.Spike, p.Quality = true, storage.QualityEstimated
			}
			if d.Equal(today) {
				p.Quality = storage.QualityPartial
			}
			tk.Total += n
			tk.Points = append(tk.Points, p)
		}
		spikes := 0
		for _, p := range tk.Points {
			if p.Spike {
				spikes++
			}
		}
		if kind == storage.TelemetryPixel && camo[kind] {
			tk.Quality = storage.QualityEstimated
			tk.Notes = append(tk.Notes, "README views on github.com come through GitHub's image proxy: they are approximate and have no country or distinct-visitor count.")
		}
		if spikes > 0 {
			tk.Quality = storage.QualityEstimated
			tk.Notes = append(tk.Notes, spikeText(spikes)+" more than 10× the 28-day median: possible inflation (bots, scripts); the counts are kept as they are.")
		}
		for _, dim := range breakdownOrder[kind] {
			b := Breakdown{Dimension: dim, Items: []BreakdownItem{}, Other: other[[2]string{kind, dim}]}
			for bk, n := range sums {
				if bk.kind == kind && bk.dim == dim {
					b.Items = append(b.Items, BreakdownItem{Value: bk.value, Count: n})
				}
			}
			sort.Slice(b.Items, func(i, j int) bool {
				if b.Items[i].Count != b.Items[j].Count {
					return b.Items[i].Count > b.Items[j].Count
				}
				return b.Items[i].Value < b.Items[j].Value
			})
			if len(b.Items) > maxBreakdownItems {
				for _, it := range b.Items[maxBreakdownItems:] {
					b.Other += it.Count
				}
				b.Items = b.Items[:maxBreakdownItems]
			}
			if len(b.Items) > 0 || b.Other > 0 {
				tk.Breakdowns = append(tk.Breakdowns, b)
			}
		}
		out.Kinds = append(out.Kinds, tk)
	}
	return out
}

func spikeText(n int) string {
	if n == 1 {
		return "1 day is"
	}
	return strconv.Itoa(n) + " days are"
}

func day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func median(xs []int64) int64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	if len(s) == 0 {
		return 0
	}
	return s[len(s)/2]
}
