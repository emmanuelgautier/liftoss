// SPDX-License-Identifier: AGPL-3.0-only

// Package scoop reads Scoop app manifests from bucket repositories on
// GitHub: the official Main and Extras buckets for a bare app name, or any
// bucket as owner/repo/app. Scoop publishes no download counts. See
// docs/connectors/scoop.md.
package scoop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
)

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "Scoop publishes no download counts"

// OfficialBuckets are searched, in order, for a bare app name.
var OfficialBuckets = []string{"ScoopInstaller/Main", "ScoopInstaller/Extras"}

// Client is the Scoop connector. It only uses the GitHub connector.
type Client struct{ gh *github.Client }

// New builds a Client.
func New(gh *github.Client) *Client { return &Client{gh: gh} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Scoop }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true}
}

type manifest struct {
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Homepage    string          `json:"homepage"`
	License     json.RawMessage `json:"license"`
}

func (m manifest) license() string {
	var s string
	if json.Unmarshal(m.License, &s) == nil {
		return s
	}
	var o struct {
		Identifier string `json:"identifier"`
	}
	_ = json.Unmarshal(m.License, &o)
	return o.Identifier
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.Scoop, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	repos, app := OfficialBuckets, id
	if parts := strings.Split(id, "/"); len(parts) == 3 {
		repos, app = []string{parts[0] + "/" + parts[1]}, parts[2]
	}
	for _, repo := range repos {
		for _, path := range []string{"bucket/" + app + ".json", app + ".json"} {
			b, err := c.gh.ReadFile(ctx, repo, path)
			if errors.Is(err, connectors.ErrNotFound) {
				continue
			}
			if err != nil {
				return connectors.Result{}, err
			}
			return c.result(ctx, id, repo, path, b)
		}
	}
	return connectors.Result{}, fmt.Errorf("%w: no manifest for %s", connectors.ErrNotFound, id)
}

func (c *Client) result(ctx context.Context, id, repo, path string, b []byte) (connectors.Result, error) {
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return connectors.Result{}, fmt.Errorf("scoop: %s is not valid JSON: %w", path, err)
	}
	l := &connectors.Listing{Name: id, Description: m.Description, Homepage: m.Homepage, License: m.license(),
		LatestVersion: m.Version, RepositoryURL: "https://github.com/" + repo, Extra: map[string]any{"path": path}}
	res := connectors.Result{Listing: l, Notes: []string{NoDownloadsNote}}
	at, err := c.gh.LastChange(ctx, repo, path)
	switch {
	case err == nil:
		l.LatestVersionAt = &at
		if m.Version != "" {
			res.Releases = append(res.Releases, connectors.Release{Version: m.Version, Title: id + " " + m.Version, PublishedAt: at,
				URL: "https://github.com/" + repo + "/blob/HEAD/" + path})
		}
	case !errors.Is(err, connectors.ErrNotFound):
		return connectors.Result{}, err
	}
	return res, nil
}
