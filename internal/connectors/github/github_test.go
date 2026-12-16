// SPDX-License-Identifier: AGPL-3.0-only

package github

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func snapshot(t *testing.T, res connectors.Result, m string) storage.Snapshot {
	t.Helper()
	for _, s := range res.Snapshots {
		if s.Metric == m {
			return s
		}
	}
	t.Fatalf("no %s snapshot", m)
	return storage.Snapshot{}
}

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/widget":                              {File: "testdata/repo.json"},
		"/repos/acme/widget/releases?per_page=100&page=1": {File: "testdata/releases.json"},
	})
	c := New(hc, srv.URL, "")
	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for m, want := range map[string]int64{
		metric.Stars: 292, metric.Forks: 38, metric.Watchers: 2, metric.OpenIssues: 19,
		metric.Versions: 35, metric.DownloadsTotal: 13653,
	} {
		if s := snapshot(t, res, m); s.Value != want || s.Quality != storage.QualityComplete {
			t.Errorf("%s = %d (%s), want %d complete", m, s.Value, s.Quality, want)
		}
	}
	if res.Listing.LatestVersion != "v0.10.0" || res.Listing.License != "MIT" || len(res.Listing.Keywords) != 15 {
		t.Errorf("listing: %+v", res.Listing)
	}
	if len(res.Releases) != 35 {
		t.Errorf("releases: %d", len(res.Releases))
	}
	if len(res.Daily) != 0 {
		t.Error("traffic must not be collected without a credential")
	}
	for _, h := range srv.Hits() {
		if h.Header.Get("Authorization") != "" {
			t.Error("no token configured: no Authorization header expected")
		}
	}
}

func TestTrafficNeedsVerifiedProjectAndCredential(t *testing.T) {
	routes := map[string]connectortest.Route{
		"/repos/o/r": {File: "testdata/repo.json"},
		"/repos/o/r/releases?per_page=100&page=1": {Body: "[]"},
		"/repos/o/r/traffic/views":                {Body: `{"count":3,"uniques":2,"views":[{"timestamp":"2026-11-01T00:00:00Z","count":3,"uniques":2}]}`},
		"/repos/o/r/traffic/clones":               {Body: `{"count":1,"uniques":1,"clones":[{"timestamp":"2026-11-01T00:00:00Z","count":1,"uniques":1}]}`},
	}
	srv, hc := connectortest.New(t, routes)
	c := New(hc, srv.URL, "instance-token")
	cred := &connectors.Credential{Kind: "github_token", Token: "owner-token"}

	res, err := c.Collect(context.Background(), connectors.Target{Identifier: "o/r", Verified: false, HasCredential: true}, cred)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Daily) != 0 {
		t.Fatal("unverified project: no traffic")
	}
	res, err = c.Collect(context.Background(), connectors.Target{Identifier: "o/r", Verified: true}, cred)
	if err != nil {
		t.Fatal(err)
	}
	if v := res.Daily[metric.Views]; len(v) != 1 || v[0].Value != 3 {
		t.Fatalf("views: %+v", v)
	}
	if v := res.Daily[metric.UniqueCloners]; len(v) != 1 || v[0].Value != 1 {
		t.Fatalf("unique cloners: %+v", v)
	}
	last := srv.Hits()[len(srv.Hits())-1]
	if last.Header.Get("Authorization") != "Bearer owner-token" {
		t.Fatal("the distribution's credential must take precedence over the instance token")
	}
	if strings.Contains(cred.String(), "owner-token") {
		t.Fatal("Credential.String must redact the token")
	}
}

func TestTrafficForbiddenIsANote(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/o/r": {File: "testdata/repo.json"},
		"/repos/o/r/releases?per_page=100&page=1": {Body: "[]"},
		"/repos/o/r/traffic/views":                {Status: 403, Body: `{"message":"Resource not accessible"}`},
	})
	res, err := New(hc, srv.URL, "").Collect(context.Background(), connectors.Target{Identifier: "o/r", Verified: true},
		&connectors.Credential{Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Notes, " "), "traffic unavailable") {
		t.Fatalf("notes: %v", res.Notes)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	_, err := New(hc, srv.URL, "").Collect(context.Background(), connectors.Target{Identifier: "o/missing"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestListDirAndReadFile(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/widget/contents/":       {File: "testdata/contents_root.json"},
		"/repos/acme/widget/contents/go.mod": {Body: "module github.com/acme/widget\n"},
	})
	c := New(hc, srv.URL, "")
	entries, err := c.ListDir(context.Background(), "acme/widget", "")
	if err != nil || len(entries) == 0 {
		t.Fatalf("%v %v", entries, err)
	}
	b, err := c.ReadFile(context.Background(), "acme/widget", "go.mod")
	if err != nil || !strings.HasPrefix(string(b), "module ") {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := c.ReadFile(context.Background(), "acme/widget", "package.json"); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestParseRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/widget":              "acme/widget",
		"https://github.com/Acme/Widget.git":          "acme/widget",
		"https://www.github.com/o/r/tree/main/docs":          "o/r",
		"git+https://github.com/jonschlinkert/is-number.git": "jonschlinkert/is-number",
		"git@github.com:o/r.git":                             "o/r",
		"github.com/o/r":                                     "o/r",
		"o/r":                                                "o/r",
	} {
		o, r, err := ParseRepoURL(in)
		if err != nil || o+"/"+r != want {
			t.Errorf("%s: got %s/%s %v", in, o, r, err)
		}
	}
	for _, in := range []string{"https://gitlab.com/o/r", "https://github.com/o", "", "https://evil.com/github.com/o/r"} {
		if _, _, err := ParseRepoURL(in); err == nil {
			t.Errorf("%q should be rejected", in)
		}
	}
}

func TestSecurityFacts(t *testing.T) {
	sum := "sha256:fa6eb59a0488ae55a42c8a325830c451fbe6e68269081ee32f51aee2cdc861fc"
	bin := "sha256:85c42ee8b1836ba7c3b3e96f2f6930eb5651b1fe723befc4d3321e8117eea655"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/o/r": {Body: `{"full_name":"o/r","default_branch":"main"}`},
		"/repos/o/r/releases?per_page=100&page=1": {Body: `[{"tag_name":"v1.0.0","published_at":"2026-08-30T09:29:00Z","assets":[
			{"name":"app_linux_amd64.tar.gz","digest":"` + bin + `"},
			{"name":"checksums.txt","digest":"` + sum + `"},
			{"name":"checksums.txt.sigstore.json","digest":"sha256:37"}]}]`},
		"/repos/o/r/contents/":                           {Body: `[{"name":"README.md","type":"file"},{"name":"SECURITY.md","type":"file"},{"name":".github","type":"dir"}]`},
		"/repos/o/r/contents/.github":                    {Body: `[{"name":"CODEOWNERS","type":"file"}]`},
		"/repos/o/r/private-vulnerability-reporting":     {Body: `{"enabled":true}`},
		"/repos/o/r/branches/main":                       {Body: `{"name":"main","protected":false}`},
		"/repos/o/r/attestations/" + bin + "?per_page=1": {Body: `{"attestations":[{"bundle":{}}]}`},
	})
	res, err := New(hc, srv.URL, "").Collect(context.Background(), connectors.Target{Identifier: "o/r"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Listing.Security.Baseline
	if !*b.SecurityPolicy || !*b.CodeOwners || !*b.PrivateVulnReporting || *b.DefaultBranchProtected {
		t.Fatalf("baseline: %+v", b)
	}
	// The checksums file is checked first (404: not attested), then the
	// archive, which is attested; the sigstore bundle is a signature.
	ra := res.Listing.Security.ReleaseAttestations
	if ra.Release != "v1.0.0" || ra.Checked != 2 || ra.Attested != 1 || ra.Unattested[0] != "checksums.txt" ||
		len(ra.Signatures) != 1 {
		t.Fatalf("attestations: %+v", ra)
	}
}

func TestSecurityFactsUnknownOnErrors(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/o/r": {Body: `{"full_name":"o/r","default_branch":"main"}`},
		"/repos/o/r/releases?per_page=100&page=1":    {Body: `[]`},
		"/repos/o/r/contents/":                       {Status: 403, Body: `{}`},
		"/repos/o/r/private-vulnerability-reporting": {Status: 403, Body: `{}`},
	})
	res, err := New(hc, srv.URL, "").Collect(context.Background(), connectors.Target{Identifier: "o/r"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Listing.Security.Baseline
	if b.SecurityPolicy != nil || b.PrivateVulnReporting != nil || b.DefaultBranchProtected != nil || res.Listing.Security.ReleaseAttestations != nil {
		t.Fatalf("unknown facts must stay nil: %+v", b)
	}
}

func TestListingFactsNeedAToken(t *testing.T) {
	routes := map[string]connectortest.Route{
		"/repos/o/r": {File: "testdata/repo.json"},
		"/repos/o/r/releases?per_page=100&page=1": {Body: "[]"},
		"/graphql": {Body: `{"data":{"repository":{"usesCustomOpenGraphImage":true,"fundingLinks":[{"url":"https://github.com/sponsors/o"}]}}}`},
	}
	srv, hc := connectortest.New(t, routes)
	res, err := New(hc, srv.URL, "").Collect(context.Background(), connectors.Target{Identifier: "o/r"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Listing.Extra["custom_social_preview"]; ok {
		t.Fatal("without a token the social preview is unknown")
	}
	res, err = New(hc, srv.URL, "instance-token").Collect(context.Background(), connectors.Target{Identifier: "o/r"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	x := res.Listing.Extra
	if x["custom_social_preview"] != true || len(x["funding_links"].([]string)) != 1 {
		t.Fatalf("%v", x)
	}
	for _, h := range srv.Hits() {
		if h.URL.Path == "/graphql" && h.Method != "POST" {
			t.Fatal("GraphQL is a POST")
		}
	}
}

func TestGraphQLURL(t *testing.T) {
	if u := New(nil, "https://ghe.example.com/api/v3", "").graphQLURL(); u != "https://ghe.example.com/api/graphql" {
		t.Fatal(u)
	}
	if u := New(nil, "", "").graphQLURL(); u != "https://api.github.com/graphql" {
		t.Fatal(u)
	}
}
