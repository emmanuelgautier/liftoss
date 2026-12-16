// SPDX-License-Identifier: AGPL-3.0-only

// Package nuget reads .NET packages from nuget.org: the all-time download
// total, versions, metadata and who can publish. See docs/connectors/nuget.md.
package nuget

import (
	"context"
	"encoding/json"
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

// Default endpoints, from the service index at
// https://api.nuget.org/v3/index.json.
const (
	DefaultSearchURL       = "https://azuresearch-usnc.nuget.org"
	DefaultRegistrationURL = "https://api.nuget.org"
)

// registrationPath is the "RegistrationsBaseUrl/3.6.0" resource (gzip, SemVer 2).
const registrationPath = "/v3/registration5-gz-semver2/"

// maxReleases bounds the release markers kept.
const maxReleases = 64

// Client is the NuGet connector.
type Client struct {
	http         *httpx.Client
	search, regs string
}

// New builds a Client. A non-empty baseURL serves both the search and the
// registration endpoints (tests); an empty one uses nuget.org.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		return &Client{http: c, search: DefaultSearchURL, regs: DefaultRegistrationURL}
	}
	b := strings.TrimRight(baseURL, "/")
	return &Client{http: c, search: b, regs: b}
}

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"azuresearch-usnc.nuget.org", "api.nuget.org"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.NuGet }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, Metadata: true, Versions: true}
}

// tagList reads NuGet's tags, which are a list in current entries and a
// space-separated string in old ones.
type tagList []string

func (t *tagList) UnmarshalJSON(b []byte) error {
	var list []string
	if json.Unmarshal(b, &list) == nil {
		*t = clean(list)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		*t = nil
		return nil // an odd shape is no tags, not a failed collection
	}
	*t = clean(strings.Fields(s))
	return nil
}

func clean(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type searchResponse struct {
	Data []struct {
		ID            string   `json:"id"`
		Version       string   `json:"version"`
		Description   string   `json:"description"`
		Summary       string   `json:"summary"`
		ProjectURL    string   `json:"projectUrl"`
		IconURL       string   `json:"iconUrl"`
		Tags          tagList  `json:"tags"`
		Owners        []string `json:"owners"`
		TotalDownload int64    `json:"totalDownloads"`
		Verified      bool     `json:"verified"`
		Versions      []struct {
			Version string `json:"version"`
		} `json:"versions"`
	} `json:"data"`
}

type registrationPage struct {
	ID    string `json:"@id"`
	Lower string `json:"lower"`
	Upper string `json:"upper"`
	Items []struct {
		CatalogEntry struct {
			Version           string `json:"version"`
			Published         string `json:"published"`
			Listed            *bool  `json:"listed"`
			LicenseExpression string `json:"licenseExpression"`
			ProjectURL        string `json:"projectUrl"`
			IconURL           string `json:"iconUrl"`
		} `json:"catalogEntry"`
	} `json:"items"`
}

type registrationIndex struct {
	Items []registrationPage `json:"items"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.NuGet, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	// The search service is the only place the all-time total and the
	// owners are published. It answers 200 with no hit for a package it
	// does not know, so "not found" is decided here.
	q := url.Values{"q": {"packageid:" + id}, "prerelease": {"true"}, "semVerLevel": {"2.0.0"}, "take": {"1"}}
	var sr searchResponse
	if err := connectors.GetJSON(ctx, c.http, c.search+"/query?"+q.Encode(), nil, &sr); err != nil {
		return connectors.Result{}, err
	}
	hit := -1
	for i, d := range sr.Data {
		if strings.EqualFold(d.ID, id) {
			hit = i
			break
		}
	}
	if hit < 0 {
		return connectors.Result{}, connectors.ErrNotFound
	}
	pkg := sr.Data[hit]
	now := time.Now().UTC()
	res := connectors.Result{Daily: map[string][]storage.DailyPoint{}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.DownloadsTotal, Value: pkg.TotalDownload, FetchedAt: now, Quality: storage.QualityComplete},
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(pkg.Versions)), FetchedAt: now, Quality: storage.QualityComplete})

	l := &connectors.Listing{Name: pkg.ID, Description: firstNonEmpty(pkg.Description, pkg.Summary), Keywords: pkg.Tags,
		Homepage: pkg.ProjectURL, LatestVersion: pkg.Version,
		Extra: map[string]any{"verified": pkg.Verified, "icon": pkg.IconURL != ""}}
	res.Listing = l

	// The registration says when each version was published and its
	// license. It is a bonus on top of the search hit: without it the
	// listing keeps the latest version the search reports.
	if entries, err := c.versions(ctx, strings.ToLower(pkg.ID)); err == nil {
		latest := ""
		for _, e := range entries {
			if e.listed && version.IsStable(e.version) {
				latest = e.version
			}
		}
		if latest == "" && len(entries) > 0 {
			latest = entries[len(entries)-1].version
		}
		for _, e := range entries {
			if e.version == latest {
				at := e.published
				l.LatestVersion, l.License = e.version, e.license
				if !at.IsZero() {
					l.LatestVersionAt = &at
				}
			}
		}
		for i := len(entries) - 1; i >= 0 && len(res.Releases) < maxReleases; i-- {
			e := entries[i]
			if !e.listed || !version.IsStable(e.version) || e.published.IsZero() {
				continue
			}
			res.Releases = append(res.Releases, connectors.Release{Version: e.version, Title: pkg.ID + " " + e.version,
				PublishedAt: e.published, URL: "https://www.nuget.org/packages/" + pkg.ID + "/" + e.version})
		}
	}
	// Who can publish.
	if owners := clean(pkg.Owners); len(owners) > 0 {
		sort.Strings(owners)
		l.Security = &connectors.Security{Maintainers: owners}
	}
	return res, nil
}

type entry struct {
	version   string
	published time.Time
	license   string
	listed    bool
}

// versions returns the versions of the registration's last page (the
// highest ones, up to 64), lowest first. Pages the index does not inline are
// fetched by the path of their @id on the registration host: a URL taken from
// a response is never followed as is.
func (c *Client) versions(ctx context.Context, lowerID string) ([]entry, error) {
	var idx registrationIndex
	if err := connectors.GetJSON(ctx, c.http, c.regs+registrationPath+url.PathEscape(lowerID)+"/index.json", nil, &idx); err != nil {
		return nil, err
	}
	if len(idx.Items) == 0 {
		return nil, nil
	}
	page := idx.Items[len(idx.Items)-1]
	if len(page.Items) == 0 && page.ID != "" {
		u, err := url.Parse(page.ID)
		if err != nil || !strings.HasPrefix(u.Path, registrationPath) {
			return nil, connectors.ErrNotFound
		}
		if err := connectors.GetJSON(ctx, c.http, c.regs+u.EscapedPath(), nil, &page); err != nil {
			return nil, err
		}
	}
	out := make([]entry, 0, len(page.Items))
	for _, it := range page.Items {
		ce := it.CatalogEntry
		e := entry{version: ce.Version, license: ce.LicenseExpression, listed: ce.Listed == nil || *ce.Listed}
		if ts, err := time.Parse(time.RFC3339, ce.Published); err == nil && ts.Year() > 1900 {
			// NuGet marks unlisted packages with a 1900 date.
			e.published = ts.UTC()
		}
		if e.version != "" {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return compare(out[i].version, out[j].version) < 0 })
	return out, nil
}

func compare(a, b string) int {
	pa, okA := version.Parse(a)
	pb, okB := version.Parse(b)
	if !okA || !okB {
		return strings.Compare(a, b)
	}
	return version.Compare(pa, pb)
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
