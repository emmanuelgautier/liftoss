// SPDX-License-Identifier: AGPL-3.0-only

package scoop

import (
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
)

func TestBucketRepo(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/scoop-bucket/contents/widget.json": {File: "testdata/widget.json"},
	})
	res, err := New(github.New(hc, srv.URL, "")).Collect(context.Background(), connectors.Target{Identifier: "acme/scoop-bucket/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.LatestVersion != "0.10.0" || l.License != "MIT" || l.Extra["path"] != "widget.json" || res.Notes[0] != NoDownloadsNote {
		t.Fatalf("%+v", l)
	}
}

func TestOfficialBuckets(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/scoopinstaller/extras/contents/bucket/tool.json": {Body: `{"version":"2.1.0","license":{"identifier":"Apache-2.0"}}`},
	})
	res, err := New(github.New(hc, srv.URL, "")).Collect(context.Background(), connectors.Target{Identifier: "tool"}, nil)
	if err != nil || res.Listing.LatestVersion != "2.1.0" || res.Listing.License != "Apache-2.0" {
		t.Fatalf("%+v %v", res.Listing, err)
	}
	if _, err := New(github.New(hc, srv.URL, "")).Collect(context.Background(), connectors.Target{Identifier: "nope"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestConformance(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/scoop-bucket/contents/widget.json": {File: "testdata/widget.json"},
	})
	c := New(github.New(hc, srv.URL, ""))
	connectortest.Conform(t, c, connectors.Target{Identifier: "acme/scoop-bucket/widget"})
	connectortest.ConformErrors(t, c, "acme/scoop-bucket/missing", "../etc")
}
