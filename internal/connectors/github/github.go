// SPDX-License-Identifier: AGPL-3.0-only

// Package github reads repositories through the GitHub REST API: stars,
// forks, watchers, releases (asset download counts), repository metadata,
// file contents (for discovery and ownership verification) and, with an
// owner's read-only token on a verified project, traffic. See
// docs/connectors/github.md.
package github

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

// DefaultAPIURL is api.github.com.
const DefaultAPIURL = "https://api.github.com"

// maxReleasePages bounds release pagination (100 per page).
const maxReleasePages = 5

// Client is the GitHub connector.
type Client struct {
	http *httpx.Client
	api  string
	// token is the instance-wide token from collectors.github.token (read
	// access to public data only; raises the rate limit from 60 to 5000
	// requests per hour). A distribution's own credential takes precedence.
	token string
	// gate spaces code searches (agent.go).
	gate *searchGate
}

// New builds a Client. apiURL defaults to api.github.com.
func New(c *httpx.Client, apiURL, token string) *Client {
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	return &Client{http: c, api: strings.TrimRight(apiURL, "/"), token: token, gate: &searchGate{gap: searchInterval}}
}

// Hosts lists the hosts the connector calls.
func Hosts(apiURL string) []string {
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	u, err := url.Parse(apiURL)
	if err != nil {
		return nil
	}
	return []string{u.Hostname()}
}

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.GitHub }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, Stars: true, Metadata: true, Versions: true, OwnerOnly: true}
}

// Repo is the subset of GET /repos/{owner}/{repo} liftoss uses.
type Repo struct {
	FullName        string   `json:"full_name"`
	HTMLURL         string   `json:"html_url"`
	Description     string   `json:"description"`
	Homepage        string   `json:"homepage"`
	Topics          []string `json:"topics"`
	DefaultBranch   string   `json:"default_branch"`
	StargazersCount int64    `json:"stargazers_count"`
	ForksCount      int64    `json:"forks_count"`
	// SubscribersCount is the real "watchers" number; the API's
	// watchers_count is a legacy alias of stars.
	SubscribersCount int64 `json:"subscribers_count"`
	OpenIssuesCount  int64 `json:"open_issues_count"`
	Archived         bool  `json:"archived"`
	Private          bool  `json:"private"`
	License          *struct {
		SPDXID string `json:"spdx_id"`
	} `json:"license"`
}

type release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name          string `json:"name"`
		Digest        string `json:"digest"`
		DownloadCount int64  `json:"download_count"`
	} `json:"assets"`
}

func (c *Client) header(token string) http.Header {
	h := http.Header{}
	h.Set("Accept", "application/vnd.github+json")
	h.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

func (c *Client) tokenFor(cred *connectors.Credential) string {
	if cred != nil && cred.Token != "" {
		return cred.Token
	}
	return c.token
}

func (c *Client) repoURL(id string) (string, error) {
	id, err := connectors.NormalizeIdentifier(connectors.GitHub, id)
	if err != nil {
		return "", err
	}
	owner, name, _ := strings.Cut(id, "/")
	return c.api + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

// GetRepo fetches repository metadata.
func (c *Client) GetRepo(ctx context.Context, id string) (Repo, error) {
	u, err := c.repoURL(id)
	if err != nil {
		return Repo{}, err
	}
	var r Repo
	err = connectors.GetJSON(ctx, c.http, u, c.header(c.token), &r)
	return r, err
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, cred *connectors.Credential) (connectors.Result, error) {
	base, err := c.repoURL(t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	token := c.tokenFor(cred)
	now := time.Now().UTC()

	var repo Repo
	if err := connectors.GetJSON(ctx, c.http, base, c.header(token), &repo); err != nil {
		return connectors.Result{}, err
	}
	res := connectors.Result{Daily: map[string][]storage.DailyPoint{}}
	snap := func(m string, v int64, q storage.Quality) {
		res.Snapshots = append(res.Snapshots, storage.Snapshot{Metric: m, Value: v, FetchedAt: now, Quality: q})
	}
	snap(metric.Stars, repo.StargazersCount, storage.QualityComplete)
	snap(metric.Forks, repo.ForksCount, storage.QualityComplete)
	snap(metric.Watchers, repo.SubscribersCount, storage.QualityComplete)
	snap(metric.OpenIssues, repo.OpenIssuesCount, storage.QualityComplete)

	rels, complete, err := c.releases(ctx, base, token)
	if err != nil {
		return connectors.Result{}, err
	}
	var downloads int64
	var latest *release
	for i := range rels {
		r := &rels[i]
		for _, a := range r.Assets {
			downloads += a.DownloadCount
		}
		res.Releases = append(res.Releases, connectors.Release{
			Version: r.TagName, Title: firstNonEmpty(r.Name, r.TagName), URL: r.HTMLURL, PublishedAt: r.PublishedAt,
		})
		if !r.Prerelease && (latest == nil || r.PublishedAt.After(latest.PublishedAt)) {
			latest = r
		}
	}
	if len(rels) > 0 {
		q := storage.QualityComplete
		if !complete {
			q = storage.QualityPartial
			res.Notes = append(res.Notes, fmt.Sprintf("only the %d most recent releases are counted", len(rels)))
		}
		snap(metric.Versions, int64(len(rels)), q)
		snap(metric.DownloadsTotal, downloads, q)
	} else {
		res.Notes = append(res.Notes, "no GitHub releases: release asset downloads are not available")
	}

	l := &connectors.Listing{
		Name: repo.FullName, Description: repo.Description, Keywords: repo.Topics, Homepage: repo.Homepage,
		RepositoryURL: repo.HTMLURL, Extra: map[string]any{"default_branch": repo.DefaultBranch, "archived": repo.Archived},
	}
	if repo.License != nil && repo.License.SPDXID != "NOASSERTION" {
		l.License = repo.License.SPDXID
	}
	if latest != nil {
		l.LatestVersion = latest.TagName
		at := latest.PublishedAt
		l.LatestVersionAt = &at
	}
	l.Security = c.security(ctx, base, token, repo.DefaultBranch, latest)
	if f, err := c.listingFacts(ctx, repo.FullName, token); err == nil {
		l.Extra["custom_social_preview"] = f.CustomSocialPreview
		l.Extra["funding_links"] = f.FundingLinks
	} // else unknown: no token, or the query failed
	res.Listing = l

	switch {
	case !t.Verified && t.HasCredential:
		res.Notes = append(res.Notes, "traffic is only collected once ownership is verified")
	case cred == nil || !t.Verified:
	default:
		if err := c.traffic(ctx, base, token, res.Daily); err != nil {
			// A token without the traffic permission must not fail the
			// whole collection: report it and keep the public data.
			var se *httpx.StatusError
			if !errors.As(err, &se) {
				return connectors.Result{}, err
			}
			res.Notes = append(res.Notes, fmt.Sprintf("traffic unavailable (HTTP %d): the token needs read access to repository administration", se.Code))
		}
	}
	return res, nil
}

// maxAttestationChecks bounds the release assets checked for an artifact
// attestation (one request each).
const maxAttestationChecks = 5

// security gathers OSPS Baseline facts and the latest release's artifact
// attestations. Each fact is optional: a failed lookup leaves it nil
// (unknown) instead of failing the collection.
func (c *Client) security(ctx context.Context, base, token, branch string, latest *release) *connectors.Security {
	h := c.header(token)
	b := &connectors.Baseline{DefaultBranch: branch}
	// GitHub looks for SECURITY.md and CODEOWNERS at the root, in .github/
	// and in docs/.
	found := map[string]bool{}
	listed := 0
	for _, dir := range []string{"", ".github", "docs"} {
		var entries []Entry
		err := connectors.GetJSON(ctx, c.http, base+"/contents/"+escapePath(dir), h, &entries)
		switch {
		case err == nil:
			listed++
			for _, e := range entries {
				if e.Type == "file" {
					found[strings.ToLower(e.Name)] = true
				}
			}
		case errors.Is(err, connectors.ErrNotFound):
			listed++ // the directory does not exist
		}
	}
	if listed == 3 {
		b.SecurityPolicy = connectors.Bool(found["security.md"] || found["security.rst"] || found["security.txt"])
		b.CodeOwners = connectors.Bool(found["codeowners"])
	}
	var pvr struct {
		Enabled bool `json:"enabled"`
	}
	if connectors.GetJSON(ctx, c.http, base+"/private-vulnerability-reporting", h, &pvr) == nil {
		b.PrivateVulnReporting = connectors.Bool(pvr.Enabled)
	}
	if branch != "" {
		var br struct {
			Protected bool `json:"protected"`
		}
		if connectors.GetJSON(ctx, c.http, base+"/branches/"+url.PathEscape(branch), h, &br) == nil {
			b.DefaultBranchProtected = connectors.Bool(br.Protected)
		}
	}
	s := &connectors.Security{Baseline: b}
	if latest != nil {
		s.ReleaseAttestations = c.releaseAttestations(ctx, base, h, latest)
	}
	return s
}

// isSignatureFile reports release assets that sign or attest other assets.
func isSignatureFile(name string) bool {
	for _, ext := range []string{".sig", ".pem", ".asc", ".sigstore", ".sigstore.json", ".bundle", ".intoto.jsonl", ".cert", ".crt"} {
		if strings.HasSuffix(strings.ToLower(name), ext) {
			return true
		}
	}
	return false
}

// releaseAttestations checks up to maxAttestationChecks assets of a release
// for a GitHub artifact attestation (by digest), checksum files first, and
// stops at the first attested one. It returns nil when nothing could be
// checked (no digests, or the API failed).
func (c *Client) releaseAttestations(ctx context.Context, base string, h http.Header, r *release) *connectors.ReleaseAttestations {
	type asset struct{ name, digest string }
	var assets, sigs []asset
	for _, a := range r.Assets {
		switch {
		case isSignatureFile(a.Name):
			sigs = append(sigs, asset{a.Name, a.Digest})
		case a.Digest != "":
			assets = append(assets, asset{a.Name, a.Digest})
		}
	}
	isChecksum := func(n string) bool {
		return strings.Contains(strings.ToLower(n), "checksum") || strings.HasSuffix(n, "SHA256SUMS")
	}
	sort.SliceStable(assets, func(i, j int) bool { return isChecksum(assets[i].name) && !isChecksum(assets[j].name) })
	ra := &connectors.ReleaseAttestations{Release: r.TagName}
	for _, s := range sigs {
		ra.Signatures = append(ra.Signatures, s.name)
	}
	for _, a := range assets {
		if ra.Checked == maxAttestationChecks {
			break
		}
		var out struct {
			Attestations []json.RawMessage `json:"attestations"`
		}
		err := connectors.GetJSON(ctx, c.http, base+"/attestations/"+url.PathEscape(a.digest)+"?per_page=1", h, &out)
		if err != nil && !errors.Is(err, connectors.ErrNotFound) {
			break
		}
		ra.Checked++
		if err == nil && len(out.Attestations) > 0 {
			ra.Attested++
			break
		}
		ra.Unattested = append(ra.Unattested, a.name)
	}
	if ra.Checked == 0 {
		return nil
	}
	return ra
}

// releases lists published (non-draft) releases, newest first, and whether
// the list is complete.
func (c *Client) releases(ctx context.Context, base, token string) ([]release, bool, error) {
	var out []release
	for page := 1; page <= maxReleasePages; page++ {
		var batch []release
		u := fmt.Sprintf("%s/releases?per_page=100&page=%d", base, page)
		if err := connectors.GetJSON(ctx, c.http, u, c.header(token), &batch); err != nil {
			return nil, false, err
		}
		for _, r := range batch {
			if !r.Draft && !r.PublishedAt.IsZero() {
				out = append(out, r)
			}
		}
		if len(batch) < 100 {
			return out, true, nil
		}
	}
	return out, false, nil
}

type trafficDay struct {
	Timestamp time.Time `json:"timestamp"`
	Count     int64     `json:"count"`
	Uniques   int64     `json:"uniques"`
}

// traffic fetches the last 14 days of views and clones. GitHub's most
// recent day is still in progress, so it is marked partial.
func (c *Client) traffic(ctx context.Context, base, token string, daily map[string][]storage.DailyPoint) error {
	today := connectors.Day(time.Now())
	add := func(days []trafficDay, countMetric, uniqueMetric string) {
		for _, d := range days {
			q := storage.QualityComplete
			if !connectors.Day(d.Timestamp).Before(today) {
				q = storage.QualityPartial
			}
			day := connectors.Day(d.Timestamp)
			daily[countMetric] = append(daily[countMetric], storage.DailyPoint{Day: day, Value: d.Count, Quality: q})
			daily[uniqueMetric] = append(daily[uniqueMetric], storage.DailyPoint{Day: day, Value: d.Uniques, Quality: q})
		}
	}
	var views struct {
		Views []trafficDay `json:"views"`
	}
	if err := connectors.GetJSON(ctx, c.http, base+"/traffic/views", c.header(token), &views); err != nil {
		return err
	}
	add(views.Views, metric.Views, metric.UniqueVisitors)
	var clones struct {
		Clones []trafficDay `json:"clones"`
	}
	if err := connectors.GetJSON(ctx, c.http, base+"/traffic/clones", c.header(token), &clones); err != nil {
		return err
	}
	add(clones.Clones, metric.Clones, metric.UniqueCloners)
	return nil
}

// ReadFile returns a file of the repository's default branch, or
// connectors.ErrNotFound.
func (c *Client) ReadFile(ctx context.Context, repo, path string) ([]byte, error) {
	base, err := c.repoURL(repo)
	if err != nil {
		return nil, err
	}
	h := c.header(c.token)
	h.Set("Accept", "application/vnd.github.raw+json")
	resp, err := c.http.Get(ctx, base+"/contents/"+escapePath(path), h)
	if err != nil {
		if httpx.IsNotFound(err) {
			return nil, connectors.ErrNotFound
		}
		return nil, err
	}
	return resp.Body, nil
}

// LastChange returns when a file of the default branch was last committed
// (the committer date of the most recent commit touching it).
func (c *Client) LastChange(ctx context.Context, repo, path string) (time.Time, error) {
	base, err := c.repoURL(repo)
	if err != nil {
		return time.Time{}, err
	}
	var commits []struct {
		Commit struct {
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	u := base + "/commits?per_page=1&path=" + url.QueryEscape(strings.Trim(path, "/"))
	if err := connectors.GetJSON(ctx, c.http, u, c.header(c.token), &commits); err != nil {
		return time.Time{}, err
	}
	if len(commits) == 0 {
		return time.Time{}, connectors.ErrNotFound
	}
	return commits[0].Commit.Committer.Date, nil
}

// Entry is a directory entry.
type Entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"` // file, dir, symlink, submodule
}

// ListDir lists a directory of the default branch ("" is the root).
func (c *Client) ListDir(ctx context.Context, repo, path string) ([]Entry, error) {
	base, err := c.repoURL(repo)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := connectors.GetJSON(ctx, c.http, base+"/contents/"+escapePath(path), c.header(c.token), &raw); err != nil {
		return nil, err
	}
	var entries []Entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func escapePath(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ParseRepoURL extracts owner/repo from a GitHub URL or "owner/repo".
// It accepts https://github.com/o/r, with or without .git, trailing slash,
// or extra path segments, and git@github.com:o/r.git.
func ParseRepoURL(raw string) (owner, name string, err error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "git+")
	switch {
	case strings.HasPrefix(s, "git@github.com:"):
		s = strings.TrimPrefix(s, "git@github.com:")
	case strings.HasPrefix(s, "github:"): // npm shorthand
		s = strings.TrimPrefix(s, "github:")
	case strings.Contains(s, "://"):
		u, perr := url.Parse(s)
		if perr != nil || !strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), "github.com") {
			return "", "", fmt.Errorf("%w: not a github.com repository URL", connectors.ErrInvalidIdentifier)
		}
		s = strings.TrimPrefix(u.Path, "/")
	case strings.HasPrefix(strings.ToLower(s), "github.com/"):
		s = s[len("github.com/"):]
	}
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 {
		return "", "", fmt.Errorf("%w: expected github.com/<owner>/<repo>", connectors.ErrInvalidIdentifier)
	}
	id := parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
	id, err = connectors.NormalizeIdentifier(connectors.GitHub, id)
	if err != nil {
		return "", "", err
	}
	owner, name, _ = strings.Cut(id, "/")
	return owner, name, nil
}
