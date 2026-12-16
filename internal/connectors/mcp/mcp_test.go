// SPDX-License-Identifier: AGPL-3.0-only

package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v0/servers/io.github.acme%2Fwidget-mcp/versions/latest": {File: "testdata/server.json"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "io.github.acme/widget-mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.LatestVersion != "1.4.0" || l.RepositoryURL != "https://github.com/acme/widget" || l.LatestVersionAt == nil || l.Homepage == "" {
		t.Fatalf("%+v", l)
	}
	pkgs, _ := l.Extra["packages"].([]map[string]any)
	if len(pkgs) != 2 || pkgs[0]["registry_type"] != "npm" || pkgs[0]["identifier"] != "@acme/widget-mcp" {
		t.Fatalf("%v", l.Extra["packages"])
	}
	if len(res.Releases) != 1 || len(res.Snapshots) != 0 || len(res.Notes) != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestNotListed(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{})
	_, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "io.github.acme/other"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestInvalidIdentifier(t *testing.T) {
	_, hc := connectortest.New(t, nil)
	_, err := New(hc, "").Collect(context.Background(), connectors.Target{Identifier: "no-namespace"}, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid identifier") {
		t.Fatal(err)
	}
}

func TestGitHubRegistry(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v0.1/servers/io.github.acme%2Fwidget-mcp/versions/latest": {File: "testdata/server.json"},
	})
	c := NewGitHub(hc, srv.URL)
	if c.Registry() != connectors.GitHubMCP {
		t.Fatal(c.Registry())
	}
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "io.github.acme/widget-mcp"}, nil)
	if err != nil || res.Listing.LatestVersion != "1.4.0" {
		t.Fatalf("%v %+v", err, res.Listing)
	}
	if len(res.Releases) != 1 || !strings.Contains(res.Releases[0].URL, "/v0.1/servers/") {
		t.Fatalf("%+v", res.Releases)
	}
}
