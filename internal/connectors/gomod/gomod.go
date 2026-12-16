// SPDX-License-Identifier: AGPL-3.0-only

// Package gomod reads Go modules from the module proxy (proxy.golang.org).
//
// The Go ecosystem publishes no download counts: the proxy does not expose
// them and pkg.go.dev has no API (and is never scraped). This connector
// therefore records versions only and never a download number; adoption
// for Go comes from GitHub (stars, release downloads) and ecosyste.ms
// (dependents). See docs/connectors/go.md.
package gomod

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// DefaultProxyURL is the public Go module proxy.
const DefaultProxyURL = "https://proxy.golang.org"

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "The Go module proxy publishes no download counts"

// Client is the Go modules connector.
type Client struct {
	http  *httpx.Client
	proxy string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, proxyURL string) *Client {
	if proxyURL == "" {
		proxyURL = DefaultProxyURL
	}
	return &Client{http: c, proxy: strings.TrimRight(proxyURL, "/")}
}

// Hosts lists the hosts the connector calls.
func Hosts() []string { return []string{"proxy.golang.org"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Go }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Versions: true}
}

// EscapePath applies the module proxy's case encoding: each uppercase
// letter becomes "!" followed by its lowercase form.
func EscapePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if unicode.IsUpper(r) {
			b.WriteByte('!')
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

type info struct {
	Version string    `json:"Version"`
	Time    time.Time `json:"Time"`
}

// Latest returns the module's latest version (used by discovery to check a
// module exists).
func (c *Client) Latest(ctx context.Context, module string) (string, time.Time, error) {
	module, err := connectors.NormalizeIdentifier(connectors.Go, module)
	if err != nil {
		return "", time.Time{}, err
	}
	var i info
	if err := connectors.GetJSON(ctx, c.http, c.proxy+"/"+EscapePath(module)+"/@latest", nil, &i); err != nil {
		return "", time.Time{}, err
	}
	return i.Version, i.Time, nil
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	module, err := connectors.NormalizeIdentifier(connectors.Go, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	base := c.proxy + "/" + EscapePath(module) + "/@v/list"
	resp, err := c.http.Get(ctx, base, nil)
	if err != nil {
		if httpx.IsNotFound(err) {
			return connectors.Result{}, connectors.ErrNotFound
		}
		return connectors.Result{}, err
	}
	var versions []string
	for _, line := range strings.Split(string(resp.Body), "\n") {
		if v := strings.TrimSpace(line); v != "" {
			versions = append(versions, v)
		}
	}
	now := time.Now().UTC()
	res := connectors.Result{Notes: []string{NoDownloadsNote}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(versions)), FetchedAt: now, Quality: storage.QualityComplete})

	// No homepage: the Go proxy publishes no metadata (the pkg.go.dev link
	// is the card URL, not something the maintainer set).
	l := &connectors.Listing{Name: module}
	latest, at, err := c.Latest(ctx, module)
	switch {
	case err == nil:
		l.LatestVersion = latest
		l.LatestVersionAt = &at
		res.Releases = append(res.Releases, connectors.Release{
			Version: latest, Title: module + " " + latest, PublishedAt: at,
			URL: connectors.PackageURL(connectors.Go, module) + "@" + latest,
		})
	case errors.Is(err, connectors.ErrNotFound):
		// A module with only pseudo-versions has no @latest.
		l.LatestVersion = version.Latest(versions)
	default:
		return connectors.Result{}, err
	}
	// What pkg.go.dev shows comes from the module zip: the root package's
	// doc comment and the license file. Unknown (no extra key) when the
	// zip cannot be read; that never fails the collection.
	if l.LatestVersion != "" {
		f, err := c.Inspect(ctx, module, l.LatestVersion)
		switch {
		case err == nil:
			l.Extra = map[string]any{"root_package": f.RootPackage, "license_file": f.LicenseFile}
			if f.RootPackage {
				l.Extra["doc_comment"] = f.DocComment
				l.Extra["synopsis"] = f.Synopsis
			}
		case ctx.Err() != nil:
			return connectors.Result{}, ctx.Err()
		default:
			res.Notes = append(res.Notes, "the module zip could not be read: doc comment and license file not checked")
		}
	}
	res.Listing = l
	return res, nil
}
