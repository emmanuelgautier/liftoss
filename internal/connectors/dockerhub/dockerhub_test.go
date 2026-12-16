// SPDX-License-Identifier: AGPL-3.0-only

package dockerhub

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

const latestDigest = "sha256:50915f46bb5e7c46eb8dc307e4d2bdaea6b052d84127c4a232a4aebda8edb119"

func TestCollect(t *testing.T) {
	base := "/v2/namespaces/acme/repositories/widget"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		base: {File: "testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated":                                 {File: "testdata/tags.json"},
		"/token?service=registry.docker.io&scope=repository%3Aacme%2Fwidget%3Apull": {Body: `{"token":"anonymous"}`},
		"/v2/acme/widget/referrers/" + latestDigest:                                 {File: "testdata/referrers.json"},
	})
	res, err := New(hc, srv.URL).WithRegistry(srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, s := range res.Snapshots {
		got[s.Metric] = s.Value
	}
	if got[metric.DownloadsTotal] != 16301 || got[metric.Stars] != 1 || got[metric.Versions] != 57 {
		t.Fatalf("snapshots: %v", got)
	}
	if res.Listing.LatestVersion != "v0.10.0" || res.Listing.LatestVersionAt == nil {
		t.Fatalf("latest: %+v", res.Listing)
	}
	if res.Listing.Extra["cosign_signature_tags"] != 9 {
		t.Fatalf("signature tags: %v", res.Listing.Extra["cosign_signature_tags"])
	}
	// v0.10.0 has no legacy .sig tag; its signature is an OCI referrer.
	sec := res.Listing.Security
	if sec.LatestDigest != latestDigest || sec.LatestSigned == nil || !*sec.LatestSigned {
		t.Fatalf("signature: %+v", sec)
	}
	if sec.TagDigests["v0.10.0"] != latestDigest || sec.TagDigests["latest"] != "" || len(sec.TagDigests) > maxTagDigests {
		t.Fatalf("tag digests: %v", sec.TagDigests)
	}
	for _, r := range res.Releases {
		if r.Version == "v0" || r.Version == "v0.10" || r.Version == "latest" {
			t.Fatalf("floating tag kept as a release: %s", r.Version)
		}
	}
	if len(res.Daily) != 0 {
		t.Fatal("Docker Hub has no native daily values")
	}
}

func TestOfficialImageNamespace(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v2/namespaces/library/repositories/postgres": {Body: `{"name":"postgres","namespace":"library","pull_count":1}`},
	})
	r, err := New(hc, srv.URL).GetRepository(context.Background(), "postgres")
	if err != nil || r.PullCount != 1 {
		t.Fatal(r, err)
	}
	if u := connectors.PackageURL(connectors.DockerHub, "library/postgres"); u != "https://hub.docker.com/_/postgres" {
		t.Fatal(u)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	_, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/missing"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestUnsignedWhenNoReferrer(t *testing.T) {
	base := "/v2/namespaces/acme/repositories/widget"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		base: {File: "testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated":                                 {File: "testdata/tags.json"},
		"/token?service=registry.docker.io&scope=repository%3Aacme%2Fwidget%3Apull": {Body: `{"token":"anonymous"}`},
		"/v2/acme/widget/referrers/" + latestDigest:                                 {Body: `{"manifests":[]}`},
	})
	res, err := New(hc, srv.URL).WithRegistry(srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := res.Listing.Security.LatestSigned; s == nil || *s {
		t.Fatalf("want unsigned, got %v", s)
	}
	// A failing lookup leaves the answer unknown rather than "unsigned".
	srv2, hc2 := connectortest.New(t, map[string]connectortest.Route{
		base: {File: "testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated": {File: "testdata/tags.json"},
	})
	res, err = New(hc2, srv2.URL).WithRegistry(srv2.URL, srv2.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil || res.Listing.Security.LatestSigned != nil {
		t.Fatalf("%v %v", err, res.Listing.Security.LatestSigned)
	}
}

func TestOCILabels(t *testing.T) {
	base := "/v2/namespaces/acme/repositories/widget"
	cfg := "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		base: {File: "testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated":                                 {File: "testdata/tags.json"},
		"/token?service=registry.docker.io&scope=repository%3Aacme%2Fwidget%3Apull": {Body: `{"token":"anonymous"}`},
		"/v2/acme/widget/referrers/" + latestDigest:                                 {File: "testdata/referrers.json"},
		"/v2/acme/widget/manifests/" + latestDigest:                                 {File: "testdata/manifest.json"},
		"/v2/acme/widget/blobs/" + cfg:                                              {File: "testdata/config.json"},
	})
	res, err := New(hc, srv.URL).WithRegistry(srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.Listing
	labels, ok := l.Extra["oci_labels"].(map[string]string)
	if !ok || labels["org.opencontainers.image.source"] != "https://github.com/acme/widget" || labels["org.opencontainers.image.description"] != "" {
		t.Fatalf("labels: %#v", l.Extra["oci_labels"])
	}
	if l.RepositoryURL != "https://github.com/acme/widget" || l.License != "MIT" {
		t.Fatalf("listing: %+v", l)
	}
	// Without the manifest, labels stay unknown (no key) rather than empty.
	if _, ok := mustCollectWithoutManifest(t)["oci_labels"]; ok {
		t.Fatal("labels reported although the manifest could not be read")
	}
}

func mustCollectWithoutManifest(t *testing.T) map[string]any {
	t.Helper()
	base := "/v2/namespaces/acme/repositories/widget"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		base: {File: "testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated":                                 {File: "testdata/tags.json"},
		"/token?service=registry.docker.io&scope=repository%3Aacme%2Fwidget%3Apull": {Body: `{"token":"anonymous"}`},
	})
	res, err := New(hc, srv.URL).WithRegistry(srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Listing.Extra
}

func TestMCPCatalogImageIsTagged(t *testing.T) {
	base := "/v2/namespaces/mcp/repositories/widget"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		base: {Body: `{"name":"widget","namespace":"mcp","pull_count":42,"star_count":0}`},
		base + "/tags?page_size=100&ordering=last_updated": {Body: `{"count":0,"results":[]}`},
	})
	res, err := New(hc, srv.URL).WithRegistry(srv.URL, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "mcp/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Listing.Extra["mcp_catalog"] != true || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Docker MCP catalog") {
		t.Fatalf("%+v %v", res.Listing.Extra, res.Notes)
	}
}
