// SPDX-License-Identifier: AGPL-3.0-only

// Package crates reads Rust crates from the crates.io API: the all-time
// download total, daily downloads for the last 90 days, versions and
// metadata. See docs/connectors/crates.md.
package crates

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// DefaultURL is crates.io.
const DefaultURL = "https://crates.io"

// maxReleases bounds the release markers kept.
const maxReleases = 200

// Client is the crates.io connector.
type Client struct {
	http *httpx.Client
	base string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/")}
}

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"crates.io"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Crates }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, DailyDownloads: true, Metadata: true, Versions: true, Backfill: true}
}

type crateResponse struct {
	Crate struct {
		Name             string  `json:"name"`
		Downloads        int64   `json:"downloads"`
		MaxStableVersion *string `json:"max_stable_version"`
		NewestVersion    string  `json:"newest_version"`
		Description      string  `json:"description"`
		Homepage         string  `json:"homepage"`
		Repository       string  `json:"repository"`
		Documentation    string  `json:"documentation"`
	} `json:"crate"`
	Keywords []struct {
		ID string `json:"id"`
	} `json:"keywords"`
	Versions []struct {
		Num       string    `json:"num"`
		CreatedAt time.Time `json:"created_at"`
		Yanked    bool      `json:"yanked"`
		License   string    `json:"license"`
	} `json:"versions"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	name, err := connectors.NormalizeIdentifier(connectors.Crates, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	var cr crateResponse
	if err := connectors.GetJSON(ctx, c.http, c.base+"/api/v1/crates/"+url.PathEscape(name), nil, &cr); err != nil {
		return connectors.Result{}, err
	}
	now := time.Now().UTC()
	res := connectors.Result{Daily: map[string][]storage.DailyPoint{}}
	published := 0
	for _, v := range cr.Versions {
		if !v.Yanked {
			published++
		}
	}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.DownloadsTotal, Value: cr.Crate.Downloads, FetchedAt: now, Quality: storage.QualityComplete},
		storage.Snapshot{Metric: metric.Versions, Value: int64(published), FetchedAt: now, Quality: storage.QualityComplete})

	latest := cr.Crate.NewestVersion
	if cr.Crate.MaxStableVersion != nil && *cr.Crate.MaxStableVersion != "" {
		latest = *cr.Crate.MaxStableVersion
	}
	l := &connectors.Listing{Name: cr.Crate.Name, Description: cr.Crate.Description, Homepage: cr.Crate.Homepage,
		RepositoryURL: cr.Crate.Repository, LatestVersion: latest, Extra: map[string]any{"documentation": cr.Crate.Documentation}}
	for _, k := range cr.Keywords {
		l.Keywords = append(l.Keywords, k.ID)
	}
	for _, v := range cr.Versions {
		if v.Num == latest {
			at := v.CreatedAt
			l.LatestVersionAt, l.License = &at, v.License
		}
		if v.Yanked || !version.IsStable(v.Num) || len(res.Releases) >= maxReleases {
			continue
		}
		res.Releases = append(res.Releases, connectors.Release{Version: v.Num, Title: cr.Crate.Name + " " + v.Num,
			PublishedAt: v.CreatedAt, URL: "https://crates.io/crates/" + cr.Crate.Name + "/" + v.Num})
	}
	res.Listing = l
	// Who can publish. A failure leaves the list unknown: it is a bonus on
	// top of the crate itself.
	if owners, err := c.owners(ctx, name); err == nil {
		l.Security = &connectors.Security{Maintainers: owners}
	}

	daily, err := c.Daily(ctx, name)
	if err != nil {
		return connectors.Result{}, err
	}
	res.Daily[metric.Downloads] = daily
	return res, nil
}

// Daily returns the per-day downloads crates.io keeps (the last 90 days):
// the sum over versions, including the older versions crates.io groups as
// "extra_downloads". The current UTC day is still being counted and is
// marked partial.
func (c *Client) Daily(ctx context.Context, name string) ([]storage.DailyPoint, error) {
	var d struct {
		VersionDownloads []struct {
			Date      string `json:"date"`
			Downloads int64  `json:"downloads"`
		} `json:"version_downloads"`
		Meta struct {
			ExtraDownloads []struct {
				Date      string `json:"date"`
				Downloads int64  `json:"downloads"`
			} `json:"extra_downloads"`
		} `json:"meta"`
	}
	if err := connectors.GetJSON(ctx, c.http, c.base+"/api/v1/crates/"+url.PathEscape(name)+"/downloads", nil, &d); err != nil {
		return nil, err
	}
	sums := map[string]int64{}
	for _, v := range d.VersionDownloads {
		sums[v.Date] += v.Downloads
	}
	for _, v := range d.Meta.ExtraDownloads {
		sums[v.Date] += v.Downloads
	}
	today := connectors.Day(time.Now())
	out := make([]storage.DailyPoint, 0, len(sums))
	for date, n := range sums {
		day, err := time.Parse(time.DateOnly, date)
		if err != nil {
			continue
		}
		q := storage.QualityComplete
		if !day.Before(today) {
			q = storage.QualityPartial
		}
		out = append(out, storage.DailyPoint{Day: day, Value: n, Quality: q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day.Before(out[j].Day) })
	return out, nil
}

// Backfill implements connectors.Backfiller: crates.io keeps 90 days.
func (c *Client) Backfill(ctx context.Context, t connectors.Target, from, to time.Time) (map[string][]storage.DailyPoint, error) {
	name, err := connectors.NormalizeIdentifier(connectors.Crates, t.Identifier)
	if err != nil {
		return nil, err
	}
	points, err := c.Daily(ctx, name)
	if err != nil {
		return nil, err
	}
	kept := points[:0]
	for _, p := range points {
		if !p.Day.Before(connectors.Day(from)) && !p.Day.After(connectors.Day(to)) {
			kept = append(kept, p)
		}
	}
	return map[string][]storage.DailyPoint{metric.Downloads: kept}, nil
}

// owners lists the accounts and teams that can publish the crate (logins
// only, sorted).
func (c *Client) owners(ctx context.Context, name string) ([]string, error) {
	var o struct {
		Users []struct {
			Login string `json:"login"`
		} `json:"users"`
	}
	if err := connectors.GetJSON(ctx, c.http, c.base+"/api/v1/crates/"+url.PathEscape(name)+"/owners", nil, &o); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(o.Users))
	for _, u := range o.Users {
		if u.Login != "" {
			out = append(out, u.Login)
		}
	}
	sort.Strings(out)
	return out, nil
}
