// SPDX-License-Identifier: AGPL-3.0-only

// Package homebrew reads Homebrew formulae and casks.
//
//   - homebrew-core / homebrew-cask ("jq", "firefox"): the formulae.brew.sh
//     JSON API, with install analytics over 30, 90 and 365 days.
//   - Third-party taps ("owner/tap/name", i.e. github.com/owner/homebrew-tap):
//     the formula or cask file read through the GitHub API. Homebrew
//     publishes no analytics for taps, so only the version is known.
//
// See docs/connectors/homebrew.md.
package homebrew

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// DefaultAPIURL is formulae.brew.sh.
const DefaultAPIURL = "https://formulae.brew.sh"

// NoTapAnalyticsNote explains the missing number for taps.
const NoTapAnalyticsNote = "Homebrew publishes install analytics only for homebrew-core formulae and casks; taps have none"

// Client is the Homebrew connector.
type Client struct {
	http *httpx.Client
	api  string
	gh   *github.Client
}

// New builds a Client; gh reads tap repositories.
func New(c *httpx.Client, apiURL string, gh *github.Client) *Client {
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	return &Client{http: c, api: strings.TrimRight(apiURL, "/"), gh: gh}
}

// Hosts lists the hosts the connector calls (taps go through the GitHub
// connector's host).
func Hosts() []string { return []string{"formulae.brew.sh"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Homebrew }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, Metadata: true, Versions: true}
}

// extraKind is the listing field saying "formula" or "cask".
const extraKind = "kind"

// IsTap reports whether an identifier names a third-party tap formula.
func IsTap(id string) bool { return strings.Count(id, "/") == 2 }

type windows map[string]map[string]int64 // "30d" -> {name or "name --HEAD": count}

type formula struct {
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Desc     string `json:"desc"`
	Homepage string `json:"homepage"`
	License  string `json:"license"`
	Versions struct {
		Stable string `json:"stable"`
	} `json:"versions"`
	Deprecated bool `json:"deprecated"`
	Disabled   bool `json:"disabled"`
	Analytics  struct {
		Install windows `json:"install"`
	} `json:"analytics"`
}

type cask struct {
	Token      string   `json:"token"`
	Name       []string `json:"name"`
	Desc       string   `json:"desc"`
	Homepage   string   `json:"homepage"`
	Version    string   `json:"version"`
	Deprecated bool     `json:"deprecated"`
	Disabled   bool     `json:"disabled"`
	Analytics  struct {
		Install windows `json:"install"`
	} `json:"analytics"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.Homebrew, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	if IsTap(id) {
		return c.collectTap(ctx, id)
	}
	return c.collectCore(ctx, id)
}

func (c *Client) collectCore(ctx context.Context, name string) (connectors.Result, error) {
	res := connectors.Result{}
	var install windows
	var f formula
	err := connectors.GetJSON(ctx, c.http, c.api+"/api/formula/"+url.PathEscape(name)+".json", nil, &f)
	switch {
	case err == nil:
		res.Listing = &connectors.Listing{Name: f.FullName, Description: f.Desc, Homepage: f.Homepage, License: f.License,
			LatestVersion: f.Versions.Stable, Extra: map[string]any{extraKind: "formula"}}
		install = f.Analytics.Install
		res.Notes = lifecycle(f.Deprecated, f.Disabled, res.Notes)
	case errors.Is(err, connectors.ErrNotFound):
		var k cask
		if err := connectors.GetJSON(ctx, c.http, c.api+"/api/cask/"+url.PathEscape(name)+".json", nil, &k); err != nil {
			return res, err
		}
		v, _, _ := strings.Cut(k.Version, ",") // casks may append a build: "1.2.3,456"
		res.Listing = &connectors.Listing{Name: k.Token, Description: k.Desc, Homepage: k.Homepage, LatestVersion: v,
			Extra: map[string]any{extraKind: "cask"}}
		install = k.Analytics.Install
		res.Notes = lifecycle(k.Deprecated, k.Disabled, res.Notes)
	default:
		return res, err
	}
	now := time.Now().UTC()
	for window, m := range map[string]string{"30d": metric.Installs30d, "90d": metric.Installs90d, "365d": metric.Installs365d} {
		counts, ok := install[window]
		if !ok {
			continue // not published: unavailable, never 0
		}
		var sum int64
		for _, n := range counts { // includes variants such as "jq --HEAD"
			sum += n
		}
		res.Snapshots = append(res.Snapshots, storage.Snapshot{Metric: m, Value: sum, FetchedAt: now, Quality: storage.QualityComplete})
	}
	return res, nil
}

func lifecycle(deprecated, disabled bool, notes []string) []string {
	switch {
	case disabled:
		return append(notes, "disabled in Homebrew: it can no longer be installed")
	case deprecated:
		return append(notes, "deprecated in Homebrew")
	}
	return notes
}

// tapPaths are where a tap keeps a formula or cask, in lookup order.
func tapPaths(name string) []string {
	return []string{"Casks/" + name + ".rb", "Formula/" + name + ".rb", "HomebrewFormula/" + name + ".rb", name + ".rb"}
}

func (c *Client) collectTap(ctx context.Context, id string) (connectors.Result, error) {
	parts := strings.Split(id, "/")
	owner, tap, name := parts[0], parts[1], parts[2]
	repo := owner + "/homebrew-" + strings.TrimPrefix(tap, "homebrew-")
	var body []byte
	var path string
	for _, p := range tapPaths(name) {
		b, err := c.gh.ReadFile(ctx, repo, p)
		if errors.Is(err, connectors.ErrNotFound) {
			continue
		}
		if err != nil {
			return connectors.Result{}, err
		}
		body, path = b, p
		break
	}
	if body == nil {
		return connectors.Result{}, fmt.Errorf("%w: %s not found in github.com/%s", connectors.ErrNotFound, name, repo)
	}
	r := parseRuby(string(body))
	kind := "formula"
	if strings.HasPrefix(path, "Casks/") {
		kind = "cask"
	}
	l := &connectors.Listing{Name: id, Description: r.desc, Homepage: r.homepage, License: r.license, LatestVersion: r.version,
		RepositoryURL: "https://github.com/" + repo, Extra: map[string]any{extraKind: kind, "path": path}}
	res := connectors.Result{Listing: l, Notes: []string{NoTapAnalyticsNote}}
	if at, err := c.gh.LastChange(ctx, repo, path); err == nil {
		l.LatestVersionAt = &at
		if r.version != "" {
			res.Releases = append(res.Releases, connectors.Release{Version: r.version, Title: id + " " + r.version, PublishedAt: at,
				URL: "https://github.com/" + repo + "/blob/HEAD/" + path})
		}
	} else if !errors.Is(err, connectors.ErrNotFound) {
		return connectors.Result{}, err
	}
	if r.version == "" {
		res.Notes = append(res.Notes, "the version could not be read from "+path)
	}
	return res, nil
}

type rubyInfo struct{ version, desc, homepage, license string }

var (
	rbVersion  = regexp.MustCompile(`(?m)^\s*version\s+"([^"]+)"`)
	rbDesc     = regexp.MustCompile(`(?m)^\s*desc\s+"([^"]*)"`)
	rbHomepage = regexp.MustCompile(`(?m)^\s*homepage\s+"([^"]*)"`)
	rbLicense  = regexp.MustCompile(`(?m)^\s*license\s+"([^"]*)"`)
	rbURL      = regexp.MustCompile(`(?m)^\s*url\s+"([^"]+)"`)
	urlVersion = regexp.MustCompile(`[/_-]v?(\d+\.\d+(?:\.\d+)*)(?:[._-]|$)`)
)

// parseRuby reads the few literal fields of a formula or cask. Ruby is not
// evaluated: computed values are left empty.
func parseRuby(s string) rubyInfo {
	first := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(s); m != nil {
			return m[1]
		}
		return ""
	}
	r := rubyInfo{version: first(rbVersion), desc: first(rbDesc), homepage: first(rbHomepage), license: first(rbLicense)}
	if r.version == "" { // formulae usually derive the version from the url
		if m := urlVersion.FindStringSubmatch(first(rbURL)); m != nil {
			r.version = m[1]
		}
	}
	r.version, _, _ = strings.Cut(r.version, ",")
	if strings.Contains(r.version, "#{") {
		r.version = ""
	}
	return r
}

// Exists reports whether the formula or cask exists (used by discovery).
func (c *Client) Exists(ctx context.Context, id string) error {
	_, err := c.Collect(ctx, connectors.Target{Identifier: id}, nil)
	return err
}
