// SPDX-License-Identifier: AGPL-3.0-only

package winget

import (
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
)

const dir = "/repos/microsoft/winget-pkgs/contents/manifests/a/Acme/gadget"

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		dir:            {File: "testdata/versions.json"},
		dir + "/0.8.0": {Body: `[{"name":"Acme.gadget.installer.yaml","type":"file"},{"name":"Acme.gadget.locale.en-US.yaml","type":"file"},{"name":"Acme.gadget.yaml","type":"file"}]`},
		dir + "/0.8.0/Acme.gadget.locale.en-US.yaml":                                                 {File: "testdata/locale.yaml"},
		"/repos/microsoft/winget-pkgs/commits?per_page=1&path=manifests%2Fa%2FAcme%2Fgadget%2F0.8.0": {Body: `[{"commit":{"committer":{"date":"2026-09-06T02:16:25Z"}}}]`},
	})
	res, err := New(github.New(hc, srv.URL, "")).Collect(context.Background(), connectors.Target{Identifier: "Acme.gadget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	if l.LatestVersion != "0.8.0" || l.License != "MIT" || l.LatestVersionAt == nil || l.Description == "" || res.Snapshots[0].Value != 3 {
		t.Fatalf("%+v %+v", l, res.Snapshots)
	}
}

func TestPath(t *testing.T) {
	if got := connectors.WingetPath("Microsoft.VisualStudio.Code"); got != "manifests/m/Microsoft/VisualStudio/Code" {
		t.Fatal(got)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	if _, err := New(github.New(hc, srv.URL, "")).Collect(context.Background(), connectors.Target{Identifier: "Nope.Nothing"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}
