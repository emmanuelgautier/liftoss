// SPDX-License-Identifier: AGPL-3.0-only

// Package mcp reads a server's entry in the official MCP Registry
// (registry.modelcontextprotocol.io) or in the GitHub MCP Registry
// (api.mcp.github.com, same entries and API): whether it is listed, its
// latest version and the packages it points to. Neither publishes usage
// counts. See docs/connectors/mcp.md.
package mcp

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// DefaultURL is the official registry.
const DefaultURL = "https://registry.modelcontextprotocol.io"

// GitHubURL is the GitHub MCP Registry.
const GitHubURL = "https://api.mcp.github.com"

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "the MCP registries publish no usage counts"

// metaKey holds the registry's own metadata on an entry.
const metaKey = "io.modelcontextprotocol.registry/official"

// Client is the MCP Registry connector.
type Client struct {
	http *httpx.Client
	base string
	reg  connectors.Registry
	// api is the path prefix of the registry's API version.
	api string
}

// New builds a client of the official registry; an empty URL uses the
// default.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/"), reg: connectors.MCP, api: "/v0"}
}

// NewGitHub builds a client of the GitHub MCP Registry; an empty URL uses
// the default.
func NewGitHub(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = GitHubURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/"), reg: connectors.GitHubMCP, api: "/v0.1"}
}

// Hosts lists the hosts the connectors call.
func Hosts() []string { return []string{"registry.modelcontextprotocol.io", "api.mcp.github.com"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return c.reg }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true}
}

type entry struct {
	Server struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Version     string `json:"version"`
		WebsiteURL  string `json:"websiteUrl"`
		Repository  struct {
			URL    string `json:"url"`
			Source string `json:"source"`
		} `json:"repository"`
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
			Version      string `json:"version"`
			Transport    struct {
				Type string `json:"type"`
			} `json:"transport"`
		} `json:"packages"`
		Remotes []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"remotes"`
	} `json:"server"`
	Meta map[string]struct {
		Status      string    `json:"status"`
		PublishedAt time.Time `json:"publishedAt"`
		UpdatedAt   time.Time `json:"updatedAt"`
		IsLatest    bool      `json:"isLatest"`
	} `json:"_meta"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	name, err := connectors.NormalizeIdentifier(c.reg, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	var e entry
	// The server name contains a slash, sent encoded as one path segment.
	u := c.base + c.api + "/servers/" + url.PathEscape(name) + "/versions/latest"
	if err := connectors.GetJSON(ctx, c.http, u, nil, &e); err != nil {
		return connectors.Result{}, err
	}
	s := e.Server
	meta := e.Meta[metaKey]
	l := &connectors.Listing{
		Name: s.Name, Description: s.Description, Homepage: s.WebsiteURL, RepositoryURL: s.Repository.URL, LatestVersion: s.Version,
	}
	if !meta.PublishedAt.IsZero() {
		at := meta.PublishedAt
		l.LatestVersionAt = &at
	}
	var pkgs, remotes []map[string]any
	for _, p := range s.Packages {
		pkgs = append(pkgs, map[string]any{"registry_type": p.RegistryType, "identifier": p.Identifier, "version": p.Version, "transport": p.Transport.Type})
	}
	for _, r := range s.Remotes {
		remotes = append(remotes, map[string]any{"type": r.Type, "url": r.URL})
	}
	l.Extra = map[string]any{"title": s.Title, "status": meta.Status, "packages": pkgs, "remotes": remotes}
	res := connectors.Result{Listing: l, Notes: []string{NoDownloadsNote}}
	if meta.Status != "" && meta.Status != "active" {
		res.Notes = append(res.Notes, fmt.Sprintf("the registry marks this server %s", meta.Status))
	}
	if s.Version != "" && !meta.PublishedAt.IsZero() {
		res.Releases = append(res.Releases, connectors.Release{
			Version: s.Version, Title: name + " " + s.Version, PublishedAt: meta.PublishedAt,
			URL: c.base + c.api + "/servers/" + url.PathEscape(name) + "/versions/" + url.PathEscape(s.Version),
		})
	}
	return res, nil
}
