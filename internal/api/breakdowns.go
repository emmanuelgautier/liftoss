// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// breakdownMetrics are the metrics that can be split by a dimension.
var breakdownMetrics = []string{metric.ActiveInstalls}

type breakdownItem struct {
	DistributionID uuid.UUID     `json:"distribution_id"`
	Registry       string        `json:"registry"`
	Identifier     string        `json:"identifier"`
	Key            string        `json:"key"`
	Points         []seriesPoint `json:"points"`
}

type breakdownsResponse struct {
	Metric    string          `json:"metric"`
	Dimension string          `json:"dimension"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	Series    []breakdownItem `json:"series"`
}

// getBreakdowns returns a metric split by a dimension (the Snap Store's
// installed base by country, version, operating system or channel). The
// parts of a day add up to the day's metric; the small ones are summed under
// "(other)".
func (s *Server) getBreakdowns(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	m := q.Get("metric")
	if m == "" {
		m = metric.ActiveInstalls
	}
	dim := q.Get("dimension")
	if !slices.Contains(breakdownMetrics, m) || !slices.Contains(storage.Dimensions, dim) {
		writeError(w, r, s.log, badRequest("metric must be "+strings.Join(breakdownMetrics, ", ")+" and dimension one of "+strings.Join(storage.Dimensions, ", ")))
		return
	}
	from, to, err := dateRange(r, 30)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	sc := principalFrom(r.Context()).Scope
	ds, err := s.Store.ListDistributions(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	bs, err := s.Store.Breakdowns(r.Context(), sc, p.ID, m, dim, from, to)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	byID := map[uuid.UUID]storage.Distribution{}
	for _, d := range ds {
		byID[d.ID] = d
	}
	out := []breakdownItem{}
	for _, b := range bs {
		d, ok := byID[b.DistributionID]
		if !ok || !d.Enabled {
			continue
		}
		it := breakdownItem{DistributionID: d.ID, Registry: d.Registry, Identifier: d.Identifier, Key: b.Key, Points: make([]seriesPoint, 0, len(b.Points))}
		for _, pt := range b.Points {
			it.Points = append(it.Points, seriesPoint{Day: pt.Day.Format(time.DateOnly), Value: pt.Value, Quality: pt.Quality})
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, breakdownsResponse{Metric: m, Dimension: dim, From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Series: out})
}
