// SPDX-License-Identifier: AGPL-3.0-only

package ghcr

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

const (
	repoPath    = "/v2/acme/widget"
	indexDigest = "sha256:be25d9adb65464b498eccbf8093432776723453531afa24da2ddc83758f49868"
	childDigest = "sha256:e5f818d5c42826c119bd9a8e614458fd350733c99a80528a65507d40e2b02380"
	cfgDigest   = "sha256:1291c2b8f22c788ff3823eb79cf3c0525104483bdc302a4bd40f2e06a3bc3050"
)

func routes() map[string]connectortest.Route {
	return map[string]connectortest.Route{
		"/token?service=ghcr.io&scope=repository%3Aacme%2Fwidget%3Apull": {File: "testdata/token.json"},
		repoPath + "/tags/list?n=1000":                                          {File: "testdata/tags.json"},
		repoPath + "/manifests/v0.10.0":                                         {File: "testdata/index.json", Header: map[string]string{"Docker-Content-Digest": indexDigest}},
		repoPath + "/manifests/" + childDigest:                                  {File: "testdata/manifest_amd64.json"},
		// Blobs redirect to another location, as GHCR does.
		repoPath + "/blobs/" + cfgDigest: {Status: 307, Header: map[string]string{"Location": "/blobstore/config"}},
		"/blobstore/config":              {File: "testdata/config.json"},
	}
}

func TestCollect(t *testing.T) {
	r := routes()
	srv, hc := connectortest.New(t, r)
	// Redirect to another host name, as GHCR does (to
	// pkg-containers.githubusercontent.com): the same server reached as
	// "localhost" instead of 127.0.0.1.
	u, _ := url.Parse(srv.URL)
	hc.AllowHosts("localhost")
	r[repoPath+"/blobs/"+cfgDigest] = connectortest.Route{Status: 307, Header: map[string]string{"Location": "http://localhost:" + u.Port() + "/blobstore/config"}}
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "ghcr.io/acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Snapshots {
		if s.Metric == metric.DownloadsTotal || s.Metric == metric.Downloads {
			t.Fatal("GHCR has no download counts: none may be recorded")
		}
		if s.Metric == metric.Versions && s.Value != 46 {
			t.Fatalf("versions (signature/referrer tags excluded): %d", s.Value)
		}
	}
	l := res.Listing
	want := time.Date(2026, 8, 30, 9, 29, 11, 898223438, time.UTC)
	if l.LatestVersion != "v0.10.0" || l.LatestVersionAt == nil || !l.LatestVersionAt.Equal(want) {
		t.Fatalf("latest: %+v", l)
	}
	if l.Extra["latest_digest"] != indexDigest || l.Extra["latest_referrers_tag"] != true || l.Extra["latest_cosign_sig_tag"] != false ||
		l.Extra["cosign_signature_tags"] != 13 {
		t.Fatalf("signature facts: %v", l.Extra)
	}
	if len(res.Releases) != 1 || len(res.Notes) != 1 {
		t.Fatalf("%+v %v", res.Releases, res.Notes)
	}
	for _, h := range srv.Hits() {
		if h.URL.Path == "/blobstore/config" && h.Header.Get("Authorization") != "" {
			t.Fatal("the bearer token must not follow a redirect")
		}
	}
}

func TestPrivateOrMissing(t *testing.T) {
	r := routes()
	r[repoPath+"/tags/list?n=1000"] = connectortest.Route{Status: 401, Body: `{"errors":[{"code":"UNAUTHORIZED"}]}`}
	srv, hc := connectortest.New(t, r)
	if _, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestIdentifier(t *testing.T) {
	for in, want := range map[string]string{"ghcr.io/Acme/Widget": "acme/widget", "o/r/sub": "o/r/sub"} {
		if got, err := connectors.NormalizeIdentifier(connectors.GHCR, in); err != nil || got != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
	for _, in := range []string{"widget", "o/../x", "o/r:tag"} {
		if _, err := connectors.NormalizeIdentifier(connectors.GHCR, in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
