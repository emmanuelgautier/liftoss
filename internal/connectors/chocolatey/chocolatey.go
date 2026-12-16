// SPDX-License-Identifier: AGPL-3.0-only

// Package chocolatey reads packages from the Chocolatey community
// repository's OData (NuGet v2) feed: versions, publish and moderation
// status, metadata.
//
// The feed's download counts are not used: on 2026-11-08 they disagreed
// with the package page (for widget, a package total of 670 or 0 and
// per-version counts summing to 703, against 1,442 on the site). The page
// itself is HTML and is not scraped. See docs/connectors/chocolatey.md.
package chocolatey

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// DefaultURL is the community repository.
const DefaultURL = "https://community.chocolatey.org"

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "Chocolatey's API reports download counts that disagree with its website, so none are shown"

// maxPages bounds feed pagination.
const maxPages = 10

// Client is the Chocolatey connector.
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
func Hosts() []string { return []string{"community.chocolatey.org"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Chocolatey }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true}
}

type feed struct {
	Links []struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
	} `xml:"link"`
	Entries []struct {
		Title string `xml:"title"`
		Props entry  `xml:"properties"`
	} `xml:"entry"`
}

type entry struct {
	Version       string `xml:"Version"`
	Title         string `xml:"Title"`
	Summary       string `xml:"Summary"`
	Description   string `xml:"Description"`
	Tags          string `xml:"Tags"`
	ProjectURL    string `xml:"ProjectUrl"`
	LicenseURL    string `xml:"LicenseUrl"`
	IconURL       string `xml:"IconUrl"`
	Published     string `xml:"Published"`
	IsApproved    bool   `xml:"IsApproved"`
	IsPrerelease  bool   `xml:"IsPrerelease"`
	PackageStatus string `xml:"PackageStatus"`
}

func (e entry) published() (time.Time, bool) {
	t, err := time.Parse("2006-01-02T15:04:05.999999999", e.Published)
	return t, err == nil && t.Year() > 1900 // unpublished versions carry 1900-01-01
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.Chocolatey, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	// The identifier is restricted to [a-z0-9._-], so it cannot break out
	// of the quoted OData string.
	next := c.base + "/api/v2/FindPackagesById()?id=" + url.QueryEscape("'"+id+"'")
	var all []entry
	for page := 0; next != "" && page < maxPages; page++ {
		resp, err := c.http.Get(ctx, next, http.Header{"Accept": {"application/atom+xml"}})
		if err != nil {
			return connectors.Result{}, err
		}
		var f feed
		if err := xml.Unmarshal(resp.Body, &f); err != nil {
			return connectors.Result{}, fmt.Errorf("chocolatey: decode feed: %w", err)
		}
		for _, e := range f.Entries {
			all = append(all, e.Props)
		}
		next = ""
		for _, l := range f.Links {
			if l.Rel == "next" && len(f.Entries) > 0 {
				next = c.rebase(l.Href)
			}
		}
	}
	if len(all) == 0 {
		return connectors.Result{}, connectors.ErrNotFound
	}

	byVersion := map[string]entry{}
	var approved []string
	pending := 0
	for _, e := range all {
		byVersion[e.Version] = e
		switch {
		case e.IsApproved && !e.IsPrerelease:
			approved = append(approved, e.Version)
		case !e.IsApproved && e.PackageStatus != "Rejected":
			pending++
		}
	}
	now := time.Now().UTC()
	res := connectors.Result{Notes: []string{NoDownloadsNote}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(approved)), FetchedAt: now, Quality: storage.QualityComplete})
	latest := version.Latest(approved)
	e := byVersion[latest]
	l := &connectors.Listing{Name: id, Description: firstNonEmpty(e.Summary, e.Description), Homepage: e.ProjectURL,
		Keywords: strings.Fields(e.Tags), LatestVersion: latest,
		Extra: map[string]any{"title": e.Title, "license_url": e.LicenseURL, "icon": e.IconURL != "", "versions_awaiting_moderation": pending}}
	if at, ok := e.published(); ok {
		l.LatestVersionAt = &at
	}
	if pending > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d version(s) awaiting moderation", pending))
	}
	for _, v := range approved {
		if at, ok := byVersion[v].published(); ok {
			res.Releases = append(res.Releases, connectors.Release{Version: v, Title: id + " " + v, PublishedAt: at,
				URL: connectors.PackageURL(connectors.Chocolatey, id) + "/" + v})
		}
	}
	res.Listing = l
	return res, nil
}

// rebase keeps a pagination link's path and query on the configured base
// URL, so the feed can never send the client to another host.
func (c *Client) rebase(href string) string {
	u, err := url.Parse(href)
	if err != nil || !strings.HasPrefix(u.Path, "/api/v2/") {
		return ""
	}
	return c.base + u.EscapedPath() + "?" + u.RawQuery
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
