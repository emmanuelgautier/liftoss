// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// time5s is kept free of the write timeout for slow outbound calls.
const time5s = 5 * time.Second

// maxSeriesDays bounds a series request.
const maxSeriesDays = 3 * 366

func (s *Server) getOverview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	o, err := insights.BuildOverview(r.Context(), s.Store.ProjectView(principalFrom(r.Context()).Scope, p.ID), p, time.Now())
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

var seriesMetrics = map[string]bool{
	metric.Downloads: true, metric.StarsDelta: true, metric.Views: true, metric.UniqueVisitors: true,
	metric.Clones: true, metric.UniqueCloners: true, metric.ActiveInstalls: true,
}

// dateRange parses from/to (YYYY-MM-DD), defaulting to the 90 days ending
// yesterday.
func dateRange(r *http.Request, defaultDays int) (time.Time, time.Time, error) {
	to := connectors.Day(time.Now()).AddDate(0, 0, -1)
	from := to.AddDate(0, 0, -(defaultDays - 1))
	q := r.URL.Query()
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, badRequest("to must be YYYY-MM-DD")
		}
		if q.Get("from") == "" {
			from = to.AddDate(0, 0, -(defaultDays - 1))
		}
	}
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, badRequest("from must be YYYY-MM-DD")
		}
	}
	if from.After(to) {
		return from, to, badRequest("from must not be after to")
	}
	if to.Sub(from) > maxSeriesDays*24*time.Hour {
		return from, to, badRequest("the range is limited to 3 years")
	}
	return from, to, nil
}

type seriesPoint struct {
	Day     string          `json:"day"`
	Value   int64           `json:"value"`
	Quality storage.Quality `json:"quality"`
}

type seriesItem struct {
	DistributionID uuid.UUID     `json:"distribution_id"`
	Registry       string        `json:"registry"`
	Identifier     string        `json:"identifier"`
	Points         []seriesPoint `json:"points"`
}

func (s *Server) getSeries(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	m := r.URL.Query().Get("metric")
	if m == "" {
		m = metric.Downloads
	}
	if !seriesMetrics[m] {
		writeError(w, r, s.log, badRequest("unknown metric"))
		return
	}
	from, to, err := dateRange(r, 90)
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
	series, err := s.Store.DailySeries(r.Context(), sc, p.ID, m, from, to)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out := []seriesItem{}
	for _, d := range ds {
		pts, ok := series[d.ID]
		if !ok || !d.Enabled {
			continue
		}
		it := seriesItem{DistributionID: d.ID, Registry: d.Registry, Identifier: d.Identifier, Points: make([]seriesPoint, 0, len(pts))}
		for _, pt := range pts {
			it.Points = append(it.Points, seriesPoint{Day: pt.Day.Format(time.DateOnly), Value: pt.Value, Quality: pt.Quality})
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"metric": m, "from": from.Format(time.DateOnly), "to": to.Format(time.DateOnly), "series": out,
	})
}

func (s *Server) getPropagation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := insights.BuildPropagation(r.Context(), s.Store.ProjectView(principalFrom(r.Context()).Scope, p.ID), time.Now())
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getCoverage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := insights.BuildCoverage(r.Context(), s.Store.ProjectView(principalFrom(r.Context()).Scope, p.ID))
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getMilestones(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := insights.BuildMilestones(r.Context(), s.Store.ProjectView(principalFrom(r.Context()).Scope, p.ID), time.Now())
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAdoption(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := insights.BuildAdoption(r.Context(), s.Store.ProjectView(principalFrom(r.Context()).Scope, p.ID), time.Now())
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type listingItem struct {
	DistributionID uuid.UUID       `json:"distribution_id"`
	Registry       string          `json:"registry"`
	Identifier     string          `json:"identifier"`
	FetchedAt      time.Time       `json:"fetched_at"`
	Listing        json.RawMessage `json:"listing"`
}

// getListings returns the latest normalized listing of each distribution
// (the input of the cross-registry diff and of the MCP metadata_diff
// tool).
func (s *Server) getListings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	sc := principalFrom(r.Context()).Scope
	ds, err := s.Store.ListDistributions(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	ls, err := s.Store.LatestListings(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	byID := map[uuid.UUID]storage.Listing{}
	for _, l := range ls {
		byID[l.DistributionID] = l
	}
	out := []listingItem{}
	for _, d := range ds {
		if l, ok := byID[d.ID]; ok && d.Enabled {
			out = append(out, listingItem{DistributionID: d.ID, Registry: d.Registry, Identifier: d.Identifier, FetchedAt: l.FetchedAt, Listing: l.Data})
		}
	}
	writeJSON(w, http.StatusOK, list(out))
}

// getListingKit renders the listing kit: snippets for the files that feed
// each registry and the checklist of fields set by hand on registry
// websites, from the reference listing.
func (s *Server) getListingKit(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	sc := principalFrom(r.Context()).Scope
	ds, err := s.Store.ListDistributions(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	ls, err := s.Store.LatestListings(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	in, _ := lint.FromStored(p.RepoOwner+"/"+p.RepoName, ds, ls)
	writeJSON(w, http.StatusOK, lint.BuildKit(in))
}

// getReach returns the project's reach checklist: what to do next to make
// the project easier to find and adopt.
func (s *Server) getReach(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	out, err := insights.ReachFor(r.Context(), s.Store, principalFrom(r.Context()).Scope, p)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listFindings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	cat, status := q.Get("category"), q.Get("status")
	if (cat != "" && cat != "lint" && cat != "security") || (status != "" && status != "open" && status != "resolved" && status != "dismissed") {
		writeError(w, r, s.log, badRequest("category must be lint or security; status open, resolved or dismissed"))
		return
	}
	fs, err := s.Store.ListFindings(r.Context(), principalFrom(r.Context()).Scope, p.ID, cat, status)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(fs))
}

func (s *Server) updateFinding(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, r, s.log, notFound("no such finding"))
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if in.Status != "open" && in.Status != "dismissed" {
		writeError(w, r, s.log, badRequest("status must be open or dismissed"))
		return
	}
	if err := s.Store.SetFindingStatus(r.Context(), principalFrom(r.Context()).Scope, p.ID, id, in.Status); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	from, to, err := dateRange(r, 365)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	es, err := s.Store.ListEvents(r.Context(), principalFrom(r.Context()).Scope, p.ID, from, to.Add(24*time.Hour-time.Nanosecond))
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(es))
}

func (s *Server) createAnnotation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var in struct {
		OccurredAt time.Time `json:"occurred_at"`
		Title      string    `json:"title"`
		URL        string    `json:"url"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len([]rune(in.Title)) > 300 || in.OccurredAt.IsZero() {
		writeError(w, r, s.log, badRequest("occurred_at and a title (1-300 characters) are required"))
		return
	}
	if in.URL != "" && !strings.HasPrefix(in.URL, "https://") && !strings.HasPrefix(in.URL, "http://") {
		writeError(w, r, s.log, badRequest("url must be an http(s) URL"))
		return
	}
	e, err := s.Store.CreateAnnotation(r.Context(), principalFrom(r.Context()).Scope, p.ID, in.OccurredAt, in.Title, truncateStr(in.URL, 2000))
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *Server) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, r, s.log, notFound("no such event"))
		return
	}
	if err := s.Store.DeleteAnnotation(r.Context(), principalFrom(r.Context()).Scope, p.ID, id); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// optionalString distinguishes a missing JSON field from an explicit null.
type optionalString struct {
	set   bool
	value *string
}

func (o *optionalString) UnmarshalJSON(b []byte) error {
	o.set = true
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.value = &s
	return nil
}

// upstream reports a failure of an outside service (GitHub, a registry)
// without its details.
func upstream(err error) error {
	if errors.Is(err, connectors.ErrInvalidIdentifier) {
		return badRequest(err.Error())
	}
	return fmt.Errorf("%w: %w", errUpstream, err)
}

// errUpstream marks failures of outside services; writeError logs the
// cause and answers 502 without details.
var errUpstream = errors.New("upstream unavailable")
