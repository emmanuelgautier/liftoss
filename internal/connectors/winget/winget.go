// SPDX-License-Identifier: AGPL-3.0-only

// Package winget reads Windows Package Manager packages from the
// community repository github.com/microsoft/winget-pkgs (through the GitHub
// API): versions, the date each version was merged, and the manifest's
// metadata. winget publishes no download counts. See docs/connectors/winget.md.
package winget

import (
	"context"
	"errors"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// Repo is the community manifests repository.
const Repo = "microsoft/winget-pkgs"

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "winget publishes no download counts"

// Client is the winget connector. It only uses the GitHub connector.
type Client struct{ gh *github.Client }

// New builds a Client.
func New(gh *github.Client) *Client { return &Client{gh: gh} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Winget }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true}
}

type localeManifest struct {
	PackageName      string   `yaml:"PackageName"`
	Publisher        string   `yaml:"Publisher"`
	PackageURL       string   `yaml:"PackageUrl"`
	License          string   `yaml:"License"`
	ShortDescription string   `yaml:"ShortDescription"`
	Tags             []string `yaml:"Tags"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.Winget, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	dir := connectors.WingetPath(id)
	entries, err := c.gh.ListDir(ctx, Repo, dir)
	if err != nil {
		return connectors.Result{}, err
	}
	// Version directories; other directories are sub-packages
	// (Publisher.Package.Sub) with their own identifier.
	var versions []string
	for _, e := range entries {
		if _, ok := version.Parse(e.Name); ok && e.Type == "dir" {
			versions = append(versions, e.Name)
		}
	}
	if len(versions) == 0 {
		return connectors.Result{}, connectors.ErrNotFound
	}
	res := connectors.Result{Notes: []string{NoDownloadsNote}}
	res.Snapshots = append(res.Snapshots, storage.Snapshot{Metric: metric.Versions, Value: int64(len(versions)), Quality: storage.QualityComplete})
	latest := version.Latest(versions)
	if latest == "" { // only prereleases
		latest = versions[len(versions)-1]
	}
	l := &connectors.Listing{Name: id, LatestVersion: latest}
	vdir := dir + "/" + latest
	if m, err := c.locale(ctx, vdir, id); err == nil {
		l.Description, l.Homepage, l.License, l.Keywords = m.ShortDescription, m.PackageURL, m.License, m.Tags
		l.Extra = map[string]any{"publisher": m.Publisher, "package_name": m.PackageName}
	} else if !errors.Is(err, connectors.ErrNotFound) {
		return connectors.Result{}, err
	}
	at, err := c.gh.LastChange(ctx, Repo, vdir)
	switch {
	case err == nil:
		l.LatestVersionAt = &at
		res.Releases = append(res.Releases, connectors.Release{Version: latest, Title: id + " " + latest, PublishedAt: at,
			URL: "https://github.com/" + Repo + "/tree/master/" + vdir})
	case !errors.Is(err, connectors.ErrNotFound):
		return connectors.Result{}, err
	}
	res.Listing = l
	return res, nil
}

// locale reads the version's en-US locale manifest, or the first locale
// manifest there is.
func (c *Client) locale(ctx context.Context, vdir, id string) (localeManifest, error) {
	entries, err := c.gh.ListDir(ctx, Repo, vdir)
	if err != nil {
		return localeManifest{}, err
	}
	name := ""
	for _, e := range entries {
		if !strings.HasPrefix(e.Name, id+".locale.") {
			continue
		}
		if e.Name == id+".locale.en-US.yaml" || name == "" {
			name = e.Name
		}
	}
	if name == "" {
		return localeManifest{}, connectors.ErrNotFound
	}
	b, err := c.gh.ReadFile(ctx, Repo, vdir+"/"+name)
	if err != nil {
		return localeManifest{}, err
	}
	var m localeManifest
	err = yaml.Unmarshal(b, &m)
	return m, err
}
