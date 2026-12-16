// SPDX-License-Identifier: AGPL-3.0-only

// Package npm reads packages from the npm registry and daily downloads from
// the npm downloads API. See docs/connectors/npm.md.
package npm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	DefaultRegistryURL  = "https://registry.npmjs.org"
	DefaultDownloadsURL = "https://api.npmjs.org"
)

// FirstDay is the first day the downloads API has data for.
var FirstDay = time.Date(2015, 1, 10, 0, 0, 0, 0, time.UTC)

// maxRangeDays is the chunk size for range queries. The API silently
// truncates ranges longer than about 18 months, so stay well under.
const maxRangeDays = 365

// recentDays is how many days each collection re-reads: npm sometimes
// fills a day in late, and re-reading corrects it.
const recentDays = 30

// maxReleases bounds the release markers kept from the version history.
const maxReleases = 200

// Client is the npm connector.
type Client struct {
	http      *httpx.Client
	registry  string
	downloads string
}

// New builds a Client; empty URLs use the defaults.
func New(c *httpx.Client, registryURL, downloadsURL string) *Client {
	if registryURL == "" {
		registryURL = DefaultRegistryURL
	}
	if downloadsURL == "" {
		downloadsURL = DefaultDownloadsURL
	}
	return &Client{http: c, registry: strings.TrimRight(registryURL, "/"), downloads: strings.TrimRight(downloadsURL, "/")}
}

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"registry.npmjs.org", "api.npmjs.org"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.NPM }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, DailyDownloads: true, Metadata: true, Versions: true, Provenance: true, Backfill: true}
}

type packument struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Keywords    json.RawMessage       `json:"keywords"`
	Homepage    string                `json:"homepage"`
	License     json.RawMessage       `json:"license"`
	Repository  json.RawMessage       `json:"repository"`
	DistTags    map[string]string     `json:"dist-tags"`
	Time        map[string]string     `json:"time"`
	Maintainers []json.RawMessage     `json:"maintainers"`
	Readme      string                `json:"readme"`
	Versions    map[string]pkgVersion `json:"versions"`
}

type pkgVersion struct {
	// MCPName is the MCP registry server name the package claims
	// ("mcpName" in package.json).
	MCPName    string          `json:"mcpName"`
	Deprecated json.RawMessage `json:"deprecated"`
	Bugs       json.RawMessage `json:"bugs"`
	Funding    json.RawMessage `json:"funding"`
	Dist       struct {
		Attestations json.RawMessage `json:"attestations"`
	} `json:"dist"`
}

// escape encodes a package name for the registry: a scoped name keeps its
// "@" and encodes the slash.
func escape(name string) string {
	if strings.HasPrefix(name, "@") {
		scope, pkg, _ := strings.Cut(name, "/")
		return "@" + url.PathEscape(scope[1:]) + "%2F" + url.PathEscape(pkg)
	}
	return url.PathEscape(name)
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	name, err := connectors.NormalizeIdentifier(connectors.NPM, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	var p packument
	if err := connectors.GetJSON(ctx, c.http, c.registry+"/"+escape(name), nil, &p); err != nil {
		return connectors.Result{}, err
	}
	now := time.Now().UTC()
	res := connectors.Result{Daily: map[string][]storage.DailyPoint{}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(p.Versions)), FetchedAt: now, Quality: storage.QualityComplete},
		storage.Snapshot{Metric: metric.Maintainers, Value: int64(len(p.Maintainers)), FetchedAt: now, Quality: storage.QualityComplete},
	)
	res.Listing = p.listing()
	res.Releases = p.releases()
	res.Listing.Security = p.security(res.Releases)
	if vd, err := c.VersionDownloads(ctx, name); err == nil {
		res.Listing.Security.VersionDownloads = vd
		res.Listing.Security.DownloadsPeriod = "last-week"
	} else if !errors.Is(err, connectors.ErrNotFound) {
		return connectors.Result{}, err
	}

	to := connectors.Day(now).AddDate(0, 0, -1)
	points, err := c.Downloads(ctx, name, to.AddDate(0, 0, -(recentDays-1)), to)
	if err != nil {
		return connectors.Result{}, err
	}
	res.Daily[metric.Downloads] = points
	return res, nil
}

func (p *packument) listing() *connectors.Listing {
	l := &connectors.Listing{
		Name: p.Name, Description: p.Description, Homepage: p.Homepage,
		Keywords: stringList(p.Keywords), License: licenseString(p.License), RepositoryURL: repositoryURL(p.Repository),
		LatestVersion: p.DistTags["latest"],
	}
	if ts, ok := p.Time[l.LatestVersion]; ok {
		if at, err := time.Parse(time.RFC3339, ts); err == nil {
			l.LatestVersionAt = &at
		}
	}
	l.Extra = map[string]any{"readme": hasReadme(p.Readme)}
	if v, ok := p.Versions[l.LatestVersion]; ok {
		has := len(v.Dist.Attestations) > 0 && string(v.Dist.Attestations) != jsonNull
		l.HasProvenance = &has
		l.Extra["bugs"] = bugsURL(v.Bugs)
		l.Extra["funding"] = present(v.Funding)
		if v.MCPName != "" {
			l.Extra["mcp_name"] = v.MCPName
		}
	}
	return l
}

// maxProvenanceVersions bounds the versions whose provenance is recorded.
const maxProvenanceVersions = 20

// security records the facts the security rules use: provenance of the
// most recent versions (releases is newest first) and the maintainers'
// names (never their email addresses).
func (p *packument) security(releases []connectors.Release) *connectors.Security {
	s := &connectors.Security{}
	for _, r := range releases {
		if len(s.Provenance) == maxProvenanceVersions {
			break
		}
		v := p.Versions[r.Version]
		at := r.PublishedAt
		s.Provenance = append(s.Provenance, connectors.VersionProvenance{
			Version: r.Version, PublishedAt: &at,
			Attested: len(v.Dist.Attestations) > 0 && string(v.Dist.Attestations) != jsonNull,
		})
	}
	for _, raw := range p.Maintainers {
		var m struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &m) == nil && m.Name != "" {
			s.Maintainers = append(s.Maintainers, m.Name)
		}
	}
	sort.Strings(s.Maintainers)
	return s
}

// VersionDownloads returns the downloads of each version over the last
// seven days (the only period npm publishes per version).
func (c *Client) VersionDownloads(ctx context.Context, name string) (map[string]int64, error) {
	var r struct {
		Downloads map[string]int64 `json:"downloads"`
	}
	if err := connectors.GetJSON(ctx, c.http, c.downloads+"/versions/"+escape(name)+"/last-week", nil, &r); err != nil {
		return nil, err
	}
	return r.Downloads, nil
}

func (p *packument) releases() []connectors.Release {
	var out []connectors.Release
	for v, ts := range p.Time {
		if v == "created" || v == "modified" || strings.Contains(v, "-") {
			continue // metadata keys and prereleases
		}
		if _, ok := p.Versions[v]; !ok {
			continue // unpublished
		}
		at, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			continue
		}
		out = append(out, connectors.Release{
			Version: v, Title: p.Name + " " + v, PublishedAt: at,
			URL: "https://www.npmjs.com/package/" + p.Name + "/v/" + v,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.After(out[j].PublishedAt) })
	if len(out) > maxReleases {
		out = out[:maxReleases]
	}
	return out
}

type rangeResponse struct {
	Start     string `json:"start"`
	End       string `json:"end"`
	Downloads []struct {
		Day       string `json:"day"`
		Downloads int64  `json:"downloads"`
	} `json:"downloads"`
}

// Downloads returns daily downloads between from and to (inclusive), in
// chunks the API does not truncate. Days the API does not return are left
// out (never filled with zeros).
func (c *Client) Downloads(ctx context.Context, name string, from, to time.Time) ([]storage.DailyPoint, error) {
	from, to = connectors.Day(from), connectors.Day(to)
	if from.Before(FirstDay) {
		from = FirstDay
	}
	var out []storage.DailyPoint
	for start := from; !start.After(to); {
		end := start.AddDate(0, 0, maxRangeDays-1)
		if end.After(to) {
			end = to
		}
		u := fmt.Sprintf("%s/downloads/range/%s:%s/%s", c.downloads, start.Format(time.DateOnly), end.Format(time.DateOnly), name)
		var r rangeResponse
		err := connectors.GetJSON(ctx, c.http, u, nil, &r)
		switch {
		case errors.Is(err, connectors.ErrNotFound):
			// The downloads API answers 404 for a range entirely before
			// the package existed; that is not "package not found".
		case err != nil:
			return nil, err
		default:
			for _, d := range r.Downloads {
				day, perr := time.Parse(time.DateOnly, d.Day)
				if perr != nil || day.Before(start) || day.After(end) {
					continue
				}
				out = append(out, storage.DailyPoint{Day: day, Value: d.Downloads, Quality: storage.QualityComplete})
			}
		}
		start = end.AddDate(0, 0, 1)
	}
	return out, nil
}

// Backfill implements connectors.Backfiller.
func (c *Client) Backfill(ctx context.Context, t connectors.Target, from, to time.Time) (map[string][]storage.DailyPoint, error) {
	name, err := connectors.NormalizeIdentifier(connectors.NPM, t.Identifier)
	if err != nil {
		return nil, err
	}
	points, err := c.Downloads(ctx, name, from, to)
	if err != nil {
		return nil, err
	}
	return map[string][]storage.DailyPoint{metric.Downloads: trimLeadingZeros(points)}, nil
}

// trimLeadingZeros drops the zero days before a package's first download,
// so "tracked since" reflects real data.
func trimLeadingZeros(p []storage.DailyPoint) []storage.DailyPoint {
	for i, d := range p {
		if d.Value != 0 {
			return p[i:]
		}
	}
	return nil
}

func stringList(raw json.RawMessage) []string {
	var l []string
	if json.Unmarshal(raw, &l) == nil {
		return l
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	return nil
}

func licenseString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.Type
	}
	return ""
}

func repositoryURL(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.URL
	}
	return ""
}

// Repository returns the repository URL a package declares ("" if none),
// or connectors.ErrNotFound. Discovery uses it to tell a project's own
// package from an unrelated one with the same name.
func (c *Client) Repository(ctx context.Context, name string) (string, error) {
	name, err := connectors.NormalizeIdentifier(connectors.NPM, name)
	if err != nil {
		return "", err
	}
	var p packument
	if err := connectors.GetJSON(ctx, c.http, c.registry+"/"+escape(name), nil, &p); err != nil {
		return "", err
	}
	return repositoryURL(p.Repository), nil
}

// jsonNull is a JSON null value.
const jsonNull = "null"

// hasReadme: the registry stores the README of the latest version, or a
// placeholder when the package was published without one.
func hasReadme(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && !strings.HasPrefix(s, "ERROR: No README data found")
}

// bugsURL reads package.json "bugs": a URL string or {url, email}.
func bugsURL(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		URL   string `json:"url"`
		Email string `json:"email"`
	}
	if json.Unmarshal(raw, &o) == nil {
		if o.URL != "" {
			return o.URL
		}
		if o.Email != "" {
			return "mailto:" + o.Email
		}
	}
	return ""
}

// present reports a non-empty JSON value (package.json "funding" is a
// string, an object or an array).
func present(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", jsonNull, `""`, "[]", "{}":
		return false
	}
	return true
}
