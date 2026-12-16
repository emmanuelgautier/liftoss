// SPDX-License-Identifier: AGPL-3.0-only

package smithery

import (
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func routes() map[string]connectortest.Route {
	return map[string]connectortest.Route{
		"/servers/acme/widget": {File: "testdata/server.json"},
		"/servers":             {File: "testdata/list.json"},
	}
}

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, routes())
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.Name != "acme/widget" || l.Homepage != "https://widget.example.com" || l.Extra["verified"] != true || l.Extra["remote"] != true {
		t.Fatalf("%+v", l)
	}
	tools, _ := l.Extra["tools"].([]mcptools.Tool)
	if len(tools) != 2 || tools[0].ReadOnlyHint == nil || tools[0].Described != 1 {
		t.Fatalf("%+v", l.Extra["tools"])
	}
	if len(res.Snapshots) != 1 || res.Snapshots[0].Metric != metric.Uses || res.Snapshots[0].Value != 1234 {
		t.Fatalf("%+v", res.Snapshots)
	}
}

func TestUseCountMissingIsNotInvented(t *testing.T) {
	r := routes()
	delete(r, "/servers")
	srv, hc := connectortest.New(t, r)
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Snapshots) != 0 || len(res.Notes) < 2 {
		t.Fatalf("%+v", res)
	}
}

func TestNotListed(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{})
	_, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/other"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestInvalidIdentifier(t *testing.T) {
	_, hc := connectortest.New(t, nil)
	_, err := New(hc, "").Collect(context.Background(), connectors.Target{Identifier: "a b"}, nil)
	if !errors.Is(err, connectors.ErrInvalidIdentifier) {
		t.Fatal(err)
	}
}
