// SPDX-License-Identifier: AGPL-3.0-only

// Package snapcraft reads snaps from the Snap Store's public info API
// (channels, versions, release times, metadata) and, with the publisher's
// exported login on a verified project, the publisher metrics API (daily
// installed base). See docs/connectors/snapcraft.md.
package snapcraft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Default endpoints.
const (
	DefaultURL          = "https://api.snapcraft.io"
	DefaultDashboardURL = "https://dashboard.snapcraft.io"
)

// CredentialKind is the credential type for publisher metrics: the output
// of `snapcraft export-login --acls package_metrics`.
const CredentialKind = "snapcraft_login"

// NoInstallsNote explains the missing number wherever it is shown.
const NoInstallsNote = "Snap install counts are only available to the publisher: attach a Snapcraft login (package_metrics) to this distribution on a verified project"

// metricsDays is the window each collection reads (re-reading lets the
// store fill late days).
const metricsDays = 30

// Client is the Snapcraft connector.
type Client struct {
	http      *httpx.Client
	base      string
	dashboard string
}

// New builds a Client; empty URLs use the defaults.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/"), dashboard: DefaultDashboardURL}
}

// WithDashboard overrides the publisher API URL (tests).
func (c *Client) WithDashboard(u string) *Client { c.dashboard = strings.TrimRight(u, "/"); return c }

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"api.snapcraft.io", "dashboard.snapcraft.io"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Snapcraft }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true, OwnerOnly: true}
}

type info struct {
	Name       string `json:"name"`
	SnapID     string `json:"snap-id"`
	ChannelMap []struct {
		Channel struct {
			Name         string    `json:"name"`
			Track        string    `json:"track"`
			Risk         string    `json:"risk"`
			Architecture string    `json:"architecture"`
			ReleasedAt   time.Time `json:"released-at"`
		} `json:"channel"`
		Version string `json:"version"`
	} `json:"channel-map"`
	Snap struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		License string `json:"license"`
		Website string `json:"website"`
		Media   []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"media"`
		Categories []struct {
			Name string `json:"name"`
		} `json:"categories"`
		Publisher struct {
			Username   string `json:"username"`
			Validation string `json:"validation"`
		} `json:"publisher"`
	} `json:"snap"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, cred *connectors.Credential) (connectors.Result, error) {
	name, err := connectors.NormalizeIdentifier(connectors.Snapcraft, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	h := http.Header{}
	h.Set("Snap-Device-Series", "16") // required by the store API
	var in info
	u := c.base + "/v2/snaps/info/" + url.PathEscape(name) + "?fields=" + url.QueryEscape("title,summary,license,publisher,website,version,media,categories")
	if err := connectors.GetJSON(ctx, c.http, u, h, &in); err != nil {
		return connectors.Result{}, err
	}
	l := &connectors.Listing{Name: in.Name, Description: in.Snap.Summary, License: in.Snap.License, Homepage: in.Snap.Website,
		Extra: map[string]any{"title": in.Snap.Title, "publisher": in.Snap.Publisher.Username, "publisher_validation": in.Snap.Publisher.Validation}}
	// The latest version is the one on latest/stable; its release time is
	// the earliest across architectures.
	channels := map[string]string{}
	for _, ch := range in.ChannelMap {
		key := ch.Channel.Track + "/" + ch.Channel.Risk
		channels[key] = ch.Version
		if ch.Channel.Track != "latest" || ch.Channel.Risk != "stable" {
			continue
		}
		l.LatestVersion = ch.Version
		if at := ch.Channel.ReleasedAt; !at.IsZero() && (l.LatestVersionAt == nil || at.Before(*l.LatestVersionAt)) {
			l.LatestVersionAt = &at
		}
	}
	l.Extra["channels"] = channels
	// Store listing fields set in the dashboard (or snapcraft.yaml for the
	// icon): the listing rules check they are filled in.
	icon, screenshots := false, 0
	for _, m := range in.Snap.Media {
		switch m.Type {
		case "icon":
			icon = icon || m.URL != ""
		case "screenshot":
			screenshots++
		}
	}
	categories := []string{}
	for _, cat := range in.Snap.Categories {
		categories = append(categories, cat.Name)
	}
	l.Extra["icon"], l.Extra["screenshots"], l.Extra["categories"] = icon, screenshots, categories
	res := connectors.Result{Listing: l, Daily: map[string][]storage.DailyPoint{}}
	switch {
	case !t.Verified && t.HasCredential:
		res.Notes = append(res.Notes, "publisher metrics are only collected once ownership is verified")
	case cred == nil || !t.Verified:
		res.Notes = append(res.Notes, NoInstallsNote)
	default:
		pm, err := c.installedBase(ctx, in.SnapID, cred)
		var se *httpx.StatusError
		switch {
		case err == nil:
			res.Daily[metric.ActiveInstalls] = pm.Installed
			if len(pm.Breakdowns) > 0 {
				res.Breakdowns = map[string][]storage.BreakdownPoint{metric.ActiveInstalls: pm.Breakdowns}
			}
		case errors.Is(err, ErrBadCredential):
			res.Notes = append(res.Notes, err.Error())
		case errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden):
			res.Notes = append(res.Notes, fmt.Sprintf("publisher metrics unavailable (HTTP %d): the Snapcraft login expired or lacks package_metrics for this snap", se.Code))
		default:
			return connectors.Result{}, err
		}
	}
	if l.LatestVersion == "" {
		res.Notes = append(res.Notes, "nothing is released on latest/stable")
	} else if l.LatestVersionAt != nil {
		res.Releases = append(res.Releases, connectors.Release{Version: l.LatestVersion, Title: name + " " + l.LatestVersion,
			PublishedAt: *l.LatestVersionAt, URL: connectors.PackageURL(connectors.Snapcraft, name)})
	}
	return res, nil
}

type metricsResponse struct {
	Metrics []struct {
		Status     string   `json:"status"`
		MetricName string   `json:"metric_name"`
		Buckets    []string `json:"buckets"`
		Series     []struct {
			Name   string            `json:"name"`
			Values []json.RawMessage `json:"values"`
		} `json:"series"`
	} `json:"metrics"`
}

// installedBaseMetrics are the publisher metrics read, and the dimension
// each splits the installed base by. All count devices.
var installedBaseMetrics = []struct{ name, dimension string }{
	{"installed_base_by_channel", storage.DimChannel},
	{"installed_base_by_country", storage.DimCountry},
	{"installed_base_by_version", storage.DimVersion},
	{"installed_base_by_operating_system", storage.DimOS},
}

// publisherMetrics is what the publisher metrics returned.
type publisherMetrics struct {
	// Installed is the daily installed base: the sum over channels, as a
	// device tracks one channel.
	Installed  []storage.DailyPoint
	Breakdowns []storage.BreakdownPoint
}

// installedBase reads the installed base of the last metricsDays days (up
// to yesterday), in one request: the daily total, and the split by
// channel, country, version and operating system. Days with no value are
// left out, never set to 0; a dimension the store has no data for is left
// out.
func (c *Client) installedBase(ctx context.Context, snapID string, cred *connectors.Credential) (publisherMetrics, error) {
	var out publisherMetrics
	if snapID == "" {
		return out, errors.New("snapcraft: the store did not return a snap-id")
	}
	auth, err := AuthorizationHeader(cred.Token)
	if err != nil {
		return out, err
	}
	end := connectors.Day(time.Now()).AddDate(0, 0, -1)
	var filters []map[string]string
	for _, m := range installedBaseMetrics {
		filters = append(filters, map[string]string{
			"snap_id": snapID, "metric_name": m.name,
			"start": end.AddDate(0, 0, -(metricsDays - 1)).Format(time.DateOnly), "end": end.Format(time.DateOnly),
		})
	}
	body, err := json.Marshal(map[string]any{"filters": filters})
	if err != nil {
		return out, err
	}
	h := http.Header{}
	h.Set("Authorization", auth)
	h.Set("Content-Type", "application/json")
	resp, err := c.http.Do(ctx, http.MethodPost, c.dashboard+"/dev/api/snaps/metrics", h, body)
	if err != nil {
		return out, err
	}
	var mr metricsResponse
	if err := json.Unmarshal(resp.Body, &mr); err != nil {
		return out, fmt.Errorf("snapcraft: decode metrics: %w", err)
	}
	for _, m := range mr.Metrics {
		if m.Status != "OK" {
			continue // "NO_DATA" or "FAIL": nothing to store
		}
		var dimension string
		for _, k := range installedBaseMetrics {
			if k.name == m.MetricName {
				dimension = k.dimension
			}
		}
		if dimension == "" {
			continue
		}
		series := map[string][]storage.DailyPoint{}
		for _, s := range m.Series {
			for i, bucket := range m.Buckets {
				day, err := time.Parse(time.DateOnly, bucket)
				if err != nil || i >= len(s.Values) || string(s.Values[i]) == "null" {
					continue
				}
				var n int64
				if json.Unmarshal(s.Values[i], &n) != nil || n < 0 {
					continue
				}
				series[s.Name] = append(series[s.Name], storage.DailyPoint{Day: day, Value: n, Quality: storage.QualityComplete})
			}
		}
		if dimension == storage.DimChannel {
			out.Installed = sumByDay(series)
		}
		out.Breakdowns = append(out.Breakdowns, foldBreakdown(dimension, series, storage.MaxBreakdownKeys)...)
	}
	return out, nil
}

// sumByDay adds series up per day, in day order. A day with no value in any
// series is absent.
func sumByDay(series map[string][]storage.DailyPoint) []storage.DailyPoint {
	byDay := map[time.Time]int64{}
	for _, pts := range series {
		for _, p := range pts {
			byDay[p.Day] += p.Value
		}
	}
	out := make([]storage.DailyPoint, 0, len(byDay))
	for d, v := range byDay {
		out = append(out, storage.DailyPoint{Day: d, Value: v, Quality: storage.QualityComplete})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day.Before(out[j].Day) })
	return out
}

// foldBreakdown keeps the max series with the largest total and sums the
// others, day by day, under storage.OtherKey: the parts still add up to the
// whole, and nothing is invented.
func foldBreakdown(dimension string, series map[string][]storage.DailyPoint, max int) []storage.BreakdownPoint {
	type ranked struct {
		key   string
		total int64
	}
	var order []ranked
	for k, pts := range series {
		var t int64
		for _, p := range pts {
			t += p.Value
		}
		order = append(order, ranked{k, t})
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].total != order[j].total {
			return order[i].total > order[j].total
		}
		return order[i].key < order[j].key
	})
	var out []storage.BreakdownPoint
	rest := map[string][]storage.DailyPoint{}
	for i, r := range order {
		if i >= max {
			rest[r.key] = series[r.key]
			continue
		}
		for _, p := range series[r.key] {
			out = append(out, storage.BreakdownPoint{Dimension: dimension, Key: r.key, Day: p.Day, Value: p.Value, Quality: p.Quality})
		}
	}
	for _, p := range sumByDay(rest) {
		out = append(out, storage.BreakdownPoint{Dimension: dimension, Key: storage.OtherKey, Day: p.Day, Value: p.Value, Quality: p.Quality})
	}
	return out
}
