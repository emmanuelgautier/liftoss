// SPDX-License-Identifier: AGPL-3.0-only

// Package ecosystems enriches distributions with data from ecosyste.ms
// (packages.ecosyste.ms): dependents counts, and a lookup of the packages
// published from a repository, used by discovery. Native registry APIs stay
// the source of truth for downloads.
//
// ecosyste.ms data is CC BY-SA 4.0: every place that shows it carries an
// attribution (see Attribution). See docs/connectors/ecosystems.md.
package ecosystems

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// DefaultPackagesURL is packages.ecosyste.ms.
const DefaultPackagesURL = "https://packages.ecosyste.ms"

// Attribution is shown wherever ecosyste.ms data is displayed.
const Attribution = "Dependents data from ecosyste.ms (CC BY-SA 4.0)"

// SourceName is the storage.Snapshot source of ecosyste.ms values.
const SourceName = "ecosystems"

// Client is the ecosyste.ms client.
type Client struct {
	http     *httpx.Client
	packages string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, packagesURL string) *Client {
	if packagesURL == "" {
		packagesURL = DefaultPackagesURL
	}
	return &Client{http: c, packages: strings.TrimRight(packagesURL, "/")}
}

// Hosts lists the hosts the client calls.
func Hosts(packagesURL string) []string {
	if packagesURL == "" {
		packagesURL = DefaultPackagesURL
	}
	u, err := url.Parse(packagesURL)
	if err != nil {
		return nil
	}
	return []string{u.Hostname()}
}

// registryNames maps liftoss registries to ecosyste.ms registry names.
var registryNames = map[connectors.Registry]string{
	connectors.NPM:       "npmjs.org",
	connectors.PyPI:      "pypi.org",
	connectors.Go:        "proxy.golang.org",
	connectors.DockerHub: "hub.docker.com",
	connectors.Crates:    "crates.io",
	connectors.NuGet:     "nuget.org",
}

// FromName maps an ecosyste.ms registry name back to a liftoss registry
// name. Registries without a connector keep a short name (e.g. "crates")
// so discovery can still report them.
func FromName(name string) string {
	for r, n := range registryNames {
		if n == name {
			return string(r)
		}
	}
	switch name {
	case "github actions":
		return "github-actions"
	case "crates.io":
		return "crates"
	case "rubygems.org":
		return "rubygems"
	case "formulae.brew.sh":
		return "homebrew"
	case "nuget.org":
		return "nuget"
	case "packagist.org":
		return "packagist"
	}
	return strings.TrimSuffix(strings.TrimSuffix(name, ".org"), ".io")
}

// Package is the subset of an ecosyste.ms package liftoss uses.
type Package struct {
	Name                   string `json:"name"`
	Ecosystem              string `json:"ecosystem"`
	RepositoryURL          string `json:"repository_url"`
	DependentPackagesCount *int64 `json:"dependent_packages_count"`
	DependentReposCount    *int64 `json:"dependent_repos_count"`
	MaintainersCount       *int64 `json:"maintainers_count"`
	LatestReleaseNumber    string `json:"latest_release_number"`
	Registry               struct {
		Name string `json:"name"`
	} `json:"registry"`
}

// Supports reports whether ecosyste.ms covers the registry.
func Supports(r connectors.Registry) bool { _, ok := registryNames[r]; return ok }

// Enrich returns dependents snapshots for a distribution. Values
// ecosyste.ms does not have are left out, never set to zero.
func (c *Client) Enrich(ctx context.Context, r connectors.Registry, identifier string) ([]storage.Snapshot, error) {
	reg, ok := registryNames[r]
	if !ok {
		return nil, nil
	}
	var p Package
	u := c.packages + "/api/v1/registries/" + url.PathEscape(reg) + "/packages/" + url.PathEscape(identifier)
	if err := connectors.GetJSON(ctx, c.http, u, nil, &p); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var out []storage.Snapshot
	add := func(m string, v *int64) {
		if v != nil {
			out = append(out, storage.Snapshot{Metric: m, Value: *v, FetchedAt: now, Quality: storage.QualityComplete, Source: SourceName})
		}
	}
	add(metric.DependentPkgs, p.DependentPackagesCount)
	add(metric.DependentRepos, p.DependentReposCount)
	return out, nil
}

// Lookup lists the packages ecosyste.ms knows were published from a
// repository. Case-only duplicates (ecosyste.ms keeps one per spelling of a
// Go module path) are collapsed, preferring the lowercase spelling.
func (c *Client) Lookup(ctx context.Context, repoURL string) ([]Package, error) {
	var all []Package
	u := c.packages + "/api/v1/packages/lookup?repository_url=" + url.QueryEscape(repoURL)
	if err := connectors.GetJSON(ctx, c.http, u, nil, &all); err != nil {
		return nil, err
	}
	seen := map[string]int{}
	var out []Package
	for _, p := range all {
		key := p.Registry.Name + "\x00" + strings.ToLower(p.Name)
		if i, ok := seen[key]; ok {
			if p.Name == strings.ToLower(p.Name) {
				out[i] = p
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, p)
	}
	return out, nil
}
