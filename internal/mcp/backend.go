// SPDX-License-Identifier: AGPL-3.0-only

package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// ErrProjectNotFound is returned for an unknown project slug.
var ErrProjectNotFound = errors.New("project not found in this workspace (see list_projects)")

// StoreBackend reads the database within one workspace scope.
type StoreBackend struct {
	Store *storage.Store
	Scope storage.WorkspaceScope
	// MinBreakdownCount is public.telemetry.min_breakdown_count.
	MinBreakdownCount int
}

func (b StoreBackend) project(ctx context.Context, slug string) (storage.Project, error) {
	p, err := b.Store.GetProject(ctx, b.Scope, slug)
	if errors.Is(err, storage.ErrNotFound) {
		return p, ErrProjectNotFound
	}
	return p, err
}

// ListProjects implements Backend.
func (b StoreBackend) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	ps, err := b.Store.ListProjects(ctx, b.Scope)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, 0, len(ps))
	for _, p := range ps {
		out = append(out, ProjectSummary{Slug: p.Slug, Name: p.Name, RepoURL: p.RepoURL, Visibility: p.Visibility, OwnershipVerified: p.Verified()})
	}
	return out, nil
}

// Overview implements Backend.
func (b StoreBackend) Overview(ctx context.Context, slug string) (insights.Overview, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Overview{}, err
	}
	return insights.BuildOverview(ctx, b.Store.ProjectView(b.Scope, p.ID), p, time.Now())
}

// Series implements Backend.
func (b StoreBackend) Series(ctx context.Context, slug, m string, from, to time.Time) ([]SeriesItem, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return nil, err
	}
	ds, err := b.Store.ListDistributions(ctx, b.Scope, p.ID)
	if err != nil {
		return nil, err
	}
	series, err := b.Store.DailySeries(ctx, b.Scope, p.ID, m, from, to)
	if err != nil {
		return nil, err
	}
	var out []SeriesItem
	for _, d := range ds {
		if !d.Enabled {
			continue
		}
		it := SeriesItem{DistributionID: d.ID, Registry: d.Registry, Identifier: d.Identifier}
		for _, pt := range series[d.ID] {
			it.Points = append(it.Points, struct {
				Day     string          `json:"day"`
				Value   int64           `json:"value"`
				Quality storage.Quality `json:"quality"`
			}{pt.Day.Format(time.DateOnly), pt.Value, pt.Quality})
		}
		out = append(out, it)
	}
	return out, nil
}

// Coverage implements Backend.
func (b StoreBackend) Coverage(ctx context.Context, slug string) (insights.Coverage, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Coverage{}, err
	}
	return insights.BuildCoverage(ctx, b.Store.ProjectView(b.Scope, p.ID))
}

// Reach implements Backend.
func (b StoreBackend) Reach(ctx context.Context, slug string) (insights.Reach, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Reach{}, err
	}
	return insights.ReachFor(ctx, b.Store, b.Scope, p)
}

// Adoption implements Backend.
func (b StoreBackend) Adoption(ctx context.Context, slug string) (insights.Adoption, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Adoption{}, err
	}
	return insights.BuildAdoption(ctx, b.Store.ProjectView(b.Scope, p.ID), time.Now())
}

// Milestones implements Backend.
func (b StoreBackend) Milestones(ctx context.Context, slug string) (insights.Milestones, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Milestones{}, err
	}
	return insights.BuildMilestones(ctx, b.Store.ProjectView(b.Scope, p.ID), time.Now())
}

// Propagation implements Backend.
func (b StoreBackend) Propagation(ctx context.Context, slug string) (insights.Propagation, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.Propagation{}, err
	}
	return insights.BuildPropagation(ctx, b.Store.ProjectView(b.Scope, p.ID), time.Now())
}

// Listings implements Backend.
func (b StoreBackend) Listings(ctx context.Context, slug string) ([]Listing, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return nil, err
	}
	ds, err := b.Store.ListDistributions(ctx, b.Scope, p.ID)
	if err != nil {
		return nil, err
	}
	ls, err := b.Store.LatestListings(ctx, b.Scope, p.ID)
	if err != nil {
		return nil, err
	}
	var out []Listing
	for _, d := range ds {
		for _, l := range ls {
			if l.DistributionID != d.ID || !d.Enabled {
				continue
			}
			it := Listing{Registry: d.Registry, Identifier: d.Identifier}
			if err := decode(l.Data, &it.Listing); err != nil {
				return nil, err
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// Findings implements Backend.
func (b StoreBackend) Findings(ctx context.Context, slug, category, status string) ([]Finding, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return nil, err
	}
	fs, err := b.Store.ListFindings(ctx, b.Scope, p.ID, category, status)
	if err != nil {
		return nil, err
	}
	out := make([]Finding, 0, len(fs))
	for _, f := range fs {
		out = append(out, Finding{Rule: f.Rule, Category: f.Category, Severity: f.Severity, Status: f.Status, Title: f.Title, LastSeen: f.LastSeenAt, Detail: f.Detail})
	}
	return out, nil
}

// ListingKit implements Backend.
func (b StoreBackend) ListingKit(ctx context.Context, slug string) (lint.Kit, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return lint.Kit{}, err
	}
	ds, err := b.Store.ListDistributions(ctx, b.Scope, p.ID)
	if err != nil {
		return lint.Kit{}, err
	}
	ls, err := b.Store.LatestListings(ctx, b.Scope, p.ID)
	if err != nil {
		return lint.Kit{}, err
	}
	in, _ := lint.FromStored(p.RepoOwner+"/"+p.RepoName, ds, ls)
	return lint.BuildKit(in), nil
}

// Telemetry implements Backend.
func (b StoreBackend) Telemetry(ctx context.Context, slug string, from, to time.Time) (insights.TelemetrySummary, error) {
	p, err := b.project(ctx, slug)
	if err != nil {
		return insights.TelemetrySummary{}, err
	}
	rows, err := b.Store.TelemetryDaily(ctx, b.Scope, p.ID, from.AddDate(0, 0, -insights.TelemetryLookback), to)
	if err != nil {
		return insights.TelemetrySummary{}, err
	}
	return insights.BuildTelemetry(rows, from, to, time.Now(), max(b.MinBreakdownCount, 1)), nil
}

// HTTPBackend calls a liftoss server's REST API with an API key (scope
// "read"), for `liftoss mcp` over stdio.
type HTTPBackend struct {
	Client *httpx.Client
	// Base is the server's base URL (api.base_url).
	Base string
	Key  string
}

func (b HTTPBackend) get(ctx context.Context, path string, q url.Values, out any) error {
	u := strings.TrimRight(b.Base, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+b.Key)
	resp, err := b.Client.Get(ctx, u, h)
	if err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) {
			switch se.Code {
			case http.StatusNotFound:
				return ErrProjectNotFound
			case http.StatusUnauthorized:
				return errors.New("the liftoss server rejected the API key")
			case http.StatusForbidden:
				return errors.New("the API key lacks the read scope")
			}
			return fmt.Errorf("liftoss server answered HTTP %d", se.Code)
		}
		return err
	}
	return decode(resp.Body, out)
}

func projectPath(slug, suffix string) string {
	return "/api/v1/projects/" + url.PathEscape(slug) + suffix
}

// ListProjects implements Backend.
func (b HTTPBackend) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	var res struct {
		Items []struct {
			ProjectSummary
			OwnershipVerifiedAt *time.Time `json:"ownership_verified_at"`
		} `json:"items"`
	}
	if err := b.get(ctx, "/api/v1/projects", nil, &res); err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, 0, len(res.Items))
	for _, p := range res.Items {
		s := p.ProjectSummary
		s.OwnershipVerified = p.OwnershipVerifiedAt != nil
		out = append(out, s)
	}
	return out, nil
}

// Overview implements Backend.
func (b HTTPBackend) Overview(ctx context.Context, slug string) (insights.Overview, error) {
	var o insights.Overview
	err := b.get(ctx, projectPath(slug, "/overview"), nil, &o)
	return o, err
}

// Series implements Backend.
func (b HTTPBackend) Series(ctx context.Context, slug, m string, from, to time.Time) ([]SeriesItem, error) {
	var res struct {
		Series []SeriesItem `json:"series"`
	}
	q := url.Values{"metric": {m}, "from": {from.Format(time.DateOnly)}, "to": {to.Format(time.DateOnly)}}
	err := b.get(ctx, projectPath(slug, "/series"), q, &res)
	return res.Series, err
}

// Coverage implements Backend.
func (b HTTPBackend) Coverage(ctx context.Context, slug string) (insights.Coverage, error) {
	var c insights.Coverage
	err := b.get(ctx, projectPath(slug, "/coverage"), nil, &c)
	return c, err
}

// Reach implements Backend.
func (b HTTPBackend) Reach(ctx context.Context, slug string) (insights.Reach, error) {
	var r insights.Reach
	err := b.get(ctx, projectPath(slug, "/reach"), nil, &r)
	return r, err
}

// Adoption implements Backend.
func (b HTTPBackend) Adoption(ctx context.Context, slug string) (insights.Adoption, error) {
	var a insights.Adoption
	err := b.get(ctx, projectPath(slug, "/adoption"), nil, &a)
	return a, err
}

// Milestones implements Backend.
func (b HTTPBackend) Milestones(ctx context.Context, slug string) (insights.Milestones, error) {
	var m insights.Milestones
	err := b.get(ctx, projectPath(slug, "/milestones"), nil, &m)
	return m, err
}

// Propagation implements Backend.
func (b HTTPBackend) Propagation(ctx context.Context, slug string) (insights.Propagation, error) {
	var p insights.Propagation
	err := b.get(ctx, projectPath(slug, "/propagation"), nil, &p)
	return p, err
}

// Listings implements Backend.
func (b HTTPBackend) Listings(ctx context.Context, slug string) ([]Listing, error) {
	var res struct {
		Items []Listing `json:"items"`
	}
	err := b.get(ctx, projectPath(slug, "/listings"), nil, &res)
	return res.Items, err
}

// Findings implements Backend.
func (b HTTPBackend) Findings(ctx context.Context, slug, category, status string) ([]Finding, error) {
	var res struct {
		Items []Finding `json:"items"`
	}
	q := url.Values{"category": {category}}
	if status != "" {
		q.Set("status", status)
	}
	err := b.get(ctx, projectPath(slug, "/findings"), q, &res)
	return res.Items, err
}

// ListingKit implements Backend.
func (b HTTPBackend) ListingKit(ctx context.Context, slug string) (lint.Kit, error) {
	var k lint.Kit
	err := b.get(ctx, projectPath(slug, "/listings/kit"), nil, &k)
	return k, err
}

// Telemetry implements Backend.
func (b HTTPBackend) Telemetry(ctx context.Context, slug string, from, to time.Time) (insights.TelemetrySummary, error) {
	var s insights.TelemetrySummary
	q := url.Values{"from": {from.Format(time.DateOnly)}, "to": {to.Format(time.DateOnly)}}
	err := b.get(ctx, projectPath(slug, "/telemetry"), q, &s)
	return s, err
}
