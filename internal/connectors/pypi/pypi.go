// SPDX-License-Identifier: AGPL-3.0-only

// Package pypi reads projects from the PyPI JSON API and daily downloads
// from pypistats.org. See docs/connectors/pypi.md.
package pypi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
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
	DefaultPyPIURL  = "https://pypi.org"
	DefaultStatsURL = "https://pypistats.org"
)

// maxReleases bounds the release markers kept from the version history.
const maxReleases = 200

// Client is the PyPI connector.
type Client struct {
	http           *httpx.Client
	pypi           string
	stats          string
	includeMirrors bool
}

// New builds a Client; empty URLs use the defaults. includeMirrors counts
// downloads by PyPI mirrors too (pypistats "with_mirrors").
func New(c *httpx.Client, pypiURL, statsURL string, includeMirrors bool) *Client {
	if pypiURL == "" {
		pypiURL = DefaultPyPIURL
	}
	if statsURL == "" {
		statsURL = DefaultStatsURL
	}
	return &Client{http: c, pypi: strings.TrimRight(pypiURL, "/"), stats: strings.TrimRight(statsURL, "/"), includeMirrors: includeMirrors}
}

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"pypi.org", "pypistats.org"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.PyPI }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, DailyDownloads: true, Metadata: true, Versions: true, Provenance: true, Backfill: true}
}

type project struct {
	Info struct {
		Name              string            `json:"name"`
		Summary           string            `json:"summary"`
		Keywords          string            `json:"keywords"`
		License           string            `json:"license"`
		LicenseExpression string            `json:"license_expression"`
		HomePage          string            `json:"home_page"`
		ProjectURLs       map[string]string `json:"project_urls"`
		Version           string            `json:"version"`
		Classifiers       []string          `json:"classifiers"`
		RequiresPython    string            `json:"requires_python"`
		Description       string            `json:"description"`
		DescriptionType   string            `json:"description_content_type"`
	} `json:"info"`
	URLs []struct {
		UploadTime time.Time `json:"upload_time_iso_8601"`
	} `json:"urls"`
	Releases map[string][]struct {
		Filename   string    `json:"filename"`
		UploadTime time.Time `json:"upload_time_iso_8601"`
		Yanked     bool      `json:"yanked"`
	} `json:"releases"`
	Ownership *struct {
		Organization string `json:"organization"`
		Roles        []struct {
			Role string `json:"role"`
			User string `json:"user"`
		} `json:"roles"`
	} `json:"ownership"`
}

// maxProvenanceVersions bounds the versions whose PEP 740 provenance is
// checked (one request each).
const maxProvenanceVersions = 5

// security records who can publish (the project's roles; an organization's
// members are not public, so nil then) and the PEP 740 provenance of the
// most recent versions (releases is newest first). A provenance lookup
// failing for another reason than 404 stops the lookup: the versions
// already checked are kept.
func (c *Client) security(ctx context.Context, p *project, releases []connectors.Release) *connectors.Security {
	s := &connectors.Security{}
	if p.Ownership != nil {
		for _, r := range p.Ownership.Roles {
			if r.User != "" {
				s.Maintainers = append(s.Maintainers, r.User)
			}
		}
		sort.Strings(s.Maintainers)
	}
	for _, r := range releases {
		if len(s.Provenance) == maxProvenanceVersions {
			break
		}
		file := ""
		for _, f := range p.Releases[r.Version] {
			if f.Yanked {
				continue
			}
			if file == "" || strings.HasSuffix(f.Filename, ".whl") && !strings.HasSuffix(file, ".whl") {
				file = f.Filename
			}
		}
		if file == "" {
			continue
		}
		u := c.pypi + "/integrity/" + url.PathEscape(p.Info.Name) + "/" + url.PathEscape(r.Version) + "/" + url.PathEscape(file) + "/provenance"
		var prov struct {
			Bundles []json.RawMessage `json:"attestation_bundles"`
		}
		err := connectors.GetJSON(ctx, c.http, u, http.Header{"Accept": {"application/vnd.pypi.integrity.v1+json"}}, &prov)
		if err != nil && !errors.Is(err, connectors.ErrNotFound) {
			break
		}
		at := r.PublishedAt
		s.Provenance = append(s.Provenance, connectors.VersionProvenance{Version: r.Version, PublishedAt: &at, Attested: err == nil && len(prov.Bundles) > 0})
	}
	return s
}

var sepRe = regexp.MustCompile(`[-_.]+`)

// normalize applies PEP 503 name normalization.
func normalize(name string) string {
	return strings.ToLower(sepRe.ReplaceAllString(name, "-"))
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	name, err := connectors.NormalizeIdentifier(connectors.PyPI, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	var p project
	if err := connectors.GetJSON(ctx, c.http, c.pypi+"/pypi/"+url.PathEscape(name)+"/json", nil, &p); err != nil {
		return connectors.Result{}, err
	}
	now := time.Now().UTC()
	res := connectors.Result{Daily: map[string][]storage.DailyPoint{}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(p.Releases)), FetchedAt: now, Quality: storage.QualityComplete})
	res.Listing = p.listing()
	res.Releases = p.releases()
	res.Listing.Security = c.security(ctx, &p, res.Releases)
	if pv := res.Listing.Security.Provenance; len(pv) > 0 && pv[0].Version == res.Listing.LatestVersion {
		res.Listing.HasProvenance = connectors.Bool(pv[0].Attested)
	}

	points, err := c.Downloads(ctx, name)
	switch {
	case err == nil:
		res.Daily[metric.Downloads] = points
	case errors.Is(err, connectors.ErrNotFound):
		res.Notes = append(res.Notes, "pypistats.org has no download data for this project yet")
	default:
		return connectors.Result{}, err
	}
	return res, nil
}

func (p *project) listing() *connectors.Listing {
	i := p.Info
	l := &connectors.Listing{
		Name: i.Name, Description: i.Summary, Keywords: splitKeywords(i.Keywords),
		License: firstNonEmpty(i.LicenseExpression, shortLicense(i.License)), LatestVersion: i.Version,
		Homepage:      firstNonEmpty(i.HomePage, urlFor(i.ProjectURLs, "homepage", "home", "documentation")),
		RepositoryURL: urlFor(i.ProjectURLs, "source", "source code", "repository", "github", "code"),
		Extra: map[string]any{"classifiers": i.Classifiers, "requires_python": i.RequiresPython,
			"readme": strings.TrimSpace(i.Description) != "" && strings.TrimSpace(i.Description) != "UNKNOWN", "readme_content_type": i.DescriptionType},
	}
	if name := mcpName(i.Description); name != "" {
		l.Extra["mcp_name"] = name
	}
	var first *time.Time
	for _, u := range p.URLs {
		if first == nil || u.UploadTime.Before(*first) {
			at := u.UploadTime
			first = &at
		}
	}
	l.LatestVersionAt = first
	return l
}

func (p *project) releases() []connectors.Release {
	var out []connectors.Release
	for v, files := range p.Releases {
		var first time.Time
		yanked := len(files) > 0
		for _, f := range files {
			if first.IsZero() || f.UploadTime.Before(first) {
				first = f.UploadTime
			}
			yanked = yanked && f.Yanked
		}
		if first.IsZero() || yanked || isPrerelease(v) {
			continue
		}
		out = append(out, connectors.Release{
			Version: v, Title: p.Info.Name + " " + v, PublishedAt: first,
			URL: "https://pypi.org/project/" + p.Info.Name + "/" + v + "/",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.After(out[j].PublishedAt) })
	if len(out) > maxReleases {
		out = out[:maxReleases]
	}
	return out
}

var preRe = regexp.MustCompile(`(?i)(a|b|rc|alpha|beta|dev)\d*$|\.dev\d*`)

func isPrerelease(v string) bool { return preRe.MatchString(v) }

type overall struct {
	Data []struct {
		Category  string `json:"category"`
		Date      string `json:"date"`
		Downloads int64  `json:"downloads"`
	} `json:"data"`
}

// Downloads returns the daily downloads pypistats.org keeps (about the last
// 180 days). The most recent day may still be filling in on their side, so
// it is marked partial; the next collection overwrites it.
func (c *Client) Downloads(ctx context.Context, name string) ([]storage.DailyPoint, error) {
	mirrors, category := "false", "without_mirrors"
	if c.includeMirrors {
		mirrors, category = "true", "with_mirrors"
	}
	var o overall
	u := c.stats + "/api/packages/" + url.PathEscape(normalize(name)) + "/overall?mirrors=" + mirrors
	if err := connectors.GetJSON(ctx, c.http, u, nil, &o); err != nil {
		return nil, err
	}
	var out []storage.DailyPoint
	var latest time.Time
	for _, d := range o.Data {
		if d.Category != category {
			continue
		}
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			continue
		}
		if day.After(latest) {
			latest = day
		}
		out = append(out, storage.DailyPoint{Day: day, Value: d.Downloads, Quality: storage.QualityComplete})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day.Before(out[j].Day) })
	if n := len(out); n > 0 && !out[n-1].Day.Before(connectors.Day(time.Now()).AddDate(0, 0, -1)) {
		out[n-1].Quality = storage.QualityPartial
	}
	return out, nil
}

// Backfill implements connectors.Backfiller: pypistats only keeps about 180
// days, so from is ignored beyond that (older history needs a BigQuery
// export, which liftoss does not read).
func (c *Client) Backfill(ctx context.Context, t connectors.Target, from, to time.Time) (map[string][]storage.DailyPoint, error) {
	name, err := connectors.NormalizeIdentifier(connectors.PyPI, t.Identifier)
	if err != nil {
		return nil, err
	}
	points, err := c.Downloads(ctx, name)
	if err != nil {
		if errors.Is(err, connectors.ErrNotFound) {
			return map[string][]storage.DailyPoint{}, nil
		}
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

func splitKeywords(s string) []string {
	sep := func(r rune) bool { return r == ',' }
	if !strings.Contains(s, ",") {
		sep = func(r rune) bool { return r == ' ' }
	}
	var out []string
	for _, k := range strings.FieldsFunc(s, sep) {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// shortLicense keeps the legacy license field only when it is a short
// identifier, not a pasted license text.
func shortLicense(s string) string {
	if len(s) > 60 || strings.Contains(s, "\n") {
		return ""
	}
	return s
}

func urlFor(urls map[string]string, keys ...string) string {
	for _, k := range keys {
		for label, u := range urls {
			if strings.EqualFold(strings.TrimSpace(label), k) {
				return u
			}
		}
	}
	return ""
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// Repository returns the source repository URL a project declares (or its
// homepage when that is the repository), or connectors.ErrNotFound.
func (c *Client) Repository(ctx context.Context, name string) (string, error) {
	name, err := connectors.NormalizeIdentifier(connectors.PyPI, name)
	if err != nil {
		return "", err
	}
	var p project
	if err := connectors.GetJSON(ctx, c.http, c.pypi+"/pypi/"+url.PathEscape(name)+"/json", nil, &p); err != nil {
		return "", err
	}
	l := p.listing()
	if l.RepositoryURL != "" {
		return l.RepositoryURL, nil
	}
	for _, u := range p.Info.ProjectURLs {
		if strings.Contains(strings.ToLower(u), "github.com/") {
			return u, nil
		}
	}
	return l.Homepage, nil
}

// mcpNameRe finds the "mcp-name: <server name>" line (usually inside an
// HTML comment) the MCP registry looks for in a PyPI project's README.
var mcpNameRe = regexp.MustCompile(`(?m)mcp-name:\s*([A-Za-z0-9._/-]+)`)

func mcpName(readme string) string {
	if m := mcpNameRe.FindStringSubmatch(readme); m != nil {
		return m[1]
	}
	return ""
}
