// SPDX-License-Identifier: AGPL-3.0-only

// Package smithery reads a server's entry in the Smithery directory
// (registry.smithery.ai): whether it is listed, its verified badge, the
// tools it exposes (as Smithery scanned them) and its use count. The API is
// public and needs no key. See docs/connectors/mcp-directories.md.
package smithery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// DefaultURL is the Smithery registry API.
const DefaultURL = "https://registry.smithery.ai"

// UsesNote explains what the count is wherever it is shown.
const UsesNote = "Smithery's own use count for the server: how often it was used there, not downloads"

// Client is the Smithery connector.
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
func Hosts() []string { return []string{"registry.smithery.ai"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.Smithery }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, Metadata: true}
}

type detail struct {
	QualifiedName string `json:"qualifiedName"`
	DisplayName   string `json:"displayName"`
	Description   string `json:"description"`
	Remote        bool   `json:"remote"`
	DeploymentURL string `json:"deploymentUrl"`
	Security      any    `json:"security"`
	Tools         []any  `json:"tools"`
}

type listItem struct {
	QualifiedName string `json:"qualifiedName"`
	Homepage      string `json:"homepage"`
	Verified      bool   `json:"verified"`
	UseCount      *int64 `json:"useCount"`
	Inactive      bool   `json:"inactive"`
	Unlisted      bool   `json:"unlisted"`
}

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	id, err := connectors.NormalizeIdentifier(connectors.Smithery, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	name := strings.TrimPrefix(id, "@")
	var d detail
	// The qualified name keeps its slash: "namespace/name".
	if err := connectors.GetJSON(ctx, c.http, c.base+"/servers/"+escapeName(name), nil, &d); err != nil {
		return connectors.Result{}, err
	}
	l := &connectors.Listing{Name: firstNonEmpty(d.QualifiedName, name), Description: d.Description}
	extra := map[string]any{"title": d.DisplayName, "remote": d.Remote, "deployment_url": d.DeploymentURL, "security_scanned": d.Security != nil}
	l.Extra = extra
	res := connectors.Result{Listing: l, Notes: []string{UsesNote}}

	// The tools, reduced to what the tool rules read.
	if len(d.Tools) > 0 {
		if raw, err := json.Marshal(d.Tools); err == nil {
			if tools, perr := mcptools.Parse(raw); perr == nil {
				extra["tools"] = tools
			}
		}
	}

	// The use count and the badges are only in the list endpoint. A failure
	// there leaves the count out (unavailable), it does not fail the listing.
	ns, _, _ := strings.Cut(name, "/")
	var page struct {
		Servers []listItem `json:"servers"`
	}
	lerr := connectors.GetJSON(ctx, c.http, c.base+"/servers?pageSize=50&q="+url.QueryEscape("namespace:"+ns), nil, &page)
	var item *listItem
	if lerr == nil {
		for i := range page.Servers {
			if strings.EqualFold(page.Servers[i].QualifiedName, name) {
				item = &page.Servers[i]
			}
		}
	}
	switch {
	case item != nil:
		l.Homepage = item.Homepage
		extra["verified"] = item.Verified
		extra["inactive"] = item.Inactive
		if item.Inactive {
			res.Notes = append(res.Notes, "Smithery marks this server inactive")
		}
		if item.UseCount != nil {
			res.Snapshots = append(res.Snapshots, storage.Snapshot{Metric: metric.Uses, Value: *item.UseCount, FetchedAt: time.Now().UTC(), Quality: storage.QualityComplete})
		}
	case lerr != nil:
		res.Notes = append(res.Notes, "the use count could not be read this time")
	default:
		res.Notes = append(res.Notes, fmt.Sprintf("the use count was not found in Smithery's list for %q", ns))
	}
	return res, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// escapeName escapes each segment of a qualified name and keeps the slash.
func escapeName(n string) string {
	parts := strings.Split(n, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}
