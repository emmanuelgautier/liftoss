// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// The public project page is a showcase a maintainer can share: the
// project's numbers on every channel, with their quality and notes, as
// plain HTML (no script, no cookies, no tracking, no external resource).
// It shows exactly what GET /api/v1/projects/{workspace}/{project} shows.

//go:embed page.html.tmpl
var pageSource string

var pageTemplate = template.Must(template.New("page").Funcs(template.FuncMap{
	"number": number,
	"day":    func(t time.Time) string { return t.UTC().Format(time.DateOnly) },
}).Parse(pageSource))

// number writes 1234567 as "1,234,567".
func number(v int64) string {
	s := fmt.Sprint(v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type pageMetric struct {
	Label string
	// Value is empty when there is no number: missing data is shown as
	// such, never as zero.
	Value string
	// Quality is set (and shown) when the number is not complete.
	Quality string
	Note    string
}

type pageCard struct {
	Registry string
	Name     string
	URL      string
	Version  string
	Metrics  []pageMetric
	Notes    []string
}

type pageData struct {
	Name, Description, RepoURL string
	Verified                   bool
	Totals                     []pageMetric
	Cards                      []pageCard
	Attribution                []string
	Generated                  time.Time
	BaseURL                    string
	NotFound                   bool
}

func metricsOf(ms []insights.MetricValue) []pageMetric {
	out := make([]pageMetric, 0, len(ms))
	for _, m := range ms {
		pm := pageMetric{Label: m.Label, Note: m.Note}
		if m.Value != nil {
			pm.Value = number(*m.Value)
		}
		if m.Quality != storage.QualityComplete {
			pm.Quality = string(m.Quality)
		}
		out = append(out, pm)
	}
	return out
}

func (s *Server) projectPage(w http.ResponseWriter, r *http.Request) {
	ws, slug := chi.URLParam(r, "workspace"), chi.URLParam(r, "project")
	s.cached(w, r, func(ctx context.Context) (cacheEntry, error) {
		ps, p, err := s.store.ResolvePublicProject(ctx, ws, slug)
		if errors.Is(err, storage.ErrNotFound) {
			// Private and unknown projects answer the same page.
			body, rerr := render(pageData{NotFound: true})
			return cacheEntry{body: body, contentType: contentTypeHTML, status: http.StatusNotFound, short: true}, rerr
		}
		if err != nil {
			return cacheEntry{}, err
		}
		o, err := insights.BuildOverview(ctx, s.store.ProjectView(ps), p, time.Now())
		if err != nil {
			return cacheEntry{}, err
		}
		d := pageData{
			Name: p.Name, Description: p.Description, RepoURL: p.RepoURL, Verified: p.Verified(),
			Totals: metricsOf(o.Totals), Attribution: o.Attribution, Generated: time.Now(),
		}
		for _, c := range o.Cards {
			d.Cards = append(d.Cards, pageCard{
				Registry: c.Distribution.Registry, Name: connectors.Label(c.Distribution.Registry), URL: c.URL, Version: c.LatestVersion,
				Metrics: metricsOf(c.Metrics), Notes: c.Notes,
			})
		}
		if len(d.Attribution) == 0 {
			d.Attribution = nil
		}
		body, err := render(d)
		return cacheEntry{body: body, contentType: contentTypeHTML, status: http.StatusOK}, err
	})
}

const contentTypeHTML = "text/html; charset=utf-8"

func render(d pageData) ([]byte, error) {
	var b bytes.Buffer
	if err := pageTemplate.Execute(&b, d); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
