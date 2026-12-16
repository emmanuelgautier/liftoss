// SPDX-License-Identifier: AGPL-3.0-only

package security

import (
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

var b = connectors.Bool

func byRule(fs []Finding) map[string][]Finding {
	out := map[string][]Finding{}
	for _, f := range fs {
		out[f.Rule] = append(out[f.Rule], f)
	}
	return out
}

func listing(reg, id, latest string, s *connectors.Security, history ...*connectors.Security) Listing {
	l := Listing{Registry: reg, Identifier: id, Current: connectors.Listing{LatestVersion: latest, Security: s}}
	for _, h := range history {
		l.History = append(l.History, connectors.Listing{LatestVersion: "old", Security: h})
	}
	return l
}

func TestProvenance(t *testing.T) {
	fs := byRule(Check(Input{Repo: "o/r", Listings: []Listing{
		listing("npm", "a", "2.0.0", &connectors.Security{Provenance: []connectors.VersionProvenance{{Version: "2.0.0"}, {Version: "1.0.0"}}}),
		listing("npm", "b", "2.0.0", &connectors.Security{Provenance: []connectors.VersionProvenance{{Version: "2.0.0"}, {Version: "1.0.0", Attested: true}}}),
		listing("pypi", "c", "2.0", &connectors.Security{Provenance: []connectors.VersionProvenance{{Version: "2.0"}}}),
		listing("pypi", "ok", "2.0", &connectors.Security{Provenance: []connectors.VersionProvenance{{Version: "2.0", Attested: true}}}),
		// The latest version was not checked (e.g. a prerelease): no verdict.
		listing("npm", "unknown", "3.0.0-rc.1", &connectors.Security{Provenance: []connectors.VersionProvenance{{Version: "2.0.0"}}}),
	}}))
	if len(fs["provenance/npm-missing"]) != 1 || fs["provenance/npm-missing"][0].Identifier != "a" {
		t.Fatalf("npm-missing: %+v", fs["provenance/npm-missing"])
	}
	reg := fs["provenance/regression"]
	if len(reg) != 1 || reg[0].Identifier != "b" || !reg[0].Alert || reg[0].Severity != High {
		t.Fatalf("regression: %+v", reg)
	}
	if len(fs["provenance/pypi-missing"]) != 1 || fs["provenance/pypi-missing"][0].Advice.Title == "" {
		t.Fatalf("pypi-missing: %+v", fs["provenance/pypi-missing"])
	}
}

func TestImageSignature(t *testing.T) {
	fs := byRule(Check(Input{Listings: []Listing{
		listing("dockerhub", "o/unsigned", "v2", &connectors.Security{LatestDigest: "sha256:2", LatestSigned: b(false)}),
		listing("ghcr", "o/regressed", "v2", &connectors.Security{LatestDigest: "sha256:2", LatestSigned: b(false)},
			&connectors.Security{LatestDigest: "sha256:1", LatestSigned: b(true)}),
		listing("dockerhub", "o/unknown", "v2", &connectors.Security{LatestDigest: "sha256:2"}),
		listing("dockerhub", "o/signed", "v2", &connectors.Security{LatestDigest: "sha256:2", LatestSigned: b(true)}),
	}}))
	if u := fs["provenance/image-unsigned"]; len(u) != 1 || u[0].Identifier != "o/unsigned" {
		t.Fatalf("%+v", u)
	}
	if r := fs["provenance/regression"]; len(r) != 1 || r[0].Identifier != "o/regressed" || !r[0].Alert {
		t.Fatalf("%+v", r)
	}
}

func TestReleaseAttestations(t *testing.T) {
	fs := Check(Input{Listings: []Listing{
		listing("github", "o/a", "v1", &connectors.Security{ReleaseAttestations: &connectors.ReleaseAttestations{Release: "v1", Checked: 2, Unattested: []string{"x", "y"}}}),
		listing("github", "o/b", "v1", &connectors.Security{ReleaseAttestations: &connectors.ReleaseAttestations{Release: "v1", Checked: 1, Unattested: []string{"x"}, Signatures: []string{"checksums.txt.sigstore.json"}}}),
		listing("github", "o/c", "v1", &connectors.Security{ReleaseAttestations: &connectors.ReleaseAttestations{Release: "v1", Checked: 2, Attested: 1}}),
	}})
	if len(fs) != 2 || fs[0].Severity != Low || fs[1].Severity != Info || !strings.Contains(fs[1].Title, "signed") {
		t.Fatalf("%+v", fs)
	}
}

func TestVulnerabilities(t *testing.T) {
	s := &connectors.Security{
		VersionDownloads: map[string]int64{"1.0.0": 600, "2.0.0": 300, "0.9.0": 100},
		DownloadsPeriod:  "last-week",
		OSV: &connectors.OSVResult{Version: "2.0.0",
			Vulnerabilities: []connectors.Vulnerability{
				{ID: "GHSA-1", Severity: "low", Fixed: []string{"2.0.1"}},
				{ID: "GO-1", Severity: "unknown"},
			},
			VulnerableVersions: map[string][]string{"2.0.0": {"GHSA-1", "GO-1"}, "1.0.0": {"GHSA-0"}}},
	}
	fs := byRule(Check(Input{Listings: []Listing{listing("npm", "p", "2.0.0", s)}}))
	latest := fs["osv/vulnerable-latest"]
	// An advisory without a rating counts as medium, above "low".
	if len(latest) != 1 || latest[0].Severity != Medium || latest[0].Title != "2.0.0 has 2 known vulnerabilities" ||
		!strings.Contains(latest[0].Evidence[0], "fixed in 2.0.1") {
		t.Fatalf("%+v", latest)
	}
	dl := fs["osv/vulnerable-downloads"]
	if len(dl) != 1 || dl[0].Severity != High || !strings.HasPrefix(dl[0].Title, "90% of last week's downloads") ||
		!strings.HasPrefix(dl[0].Evidence[0], "1.0.0: 600 downloads") {
		t.Fatalf("%+v", dl)
	}
	// OSV answered for an older latest version: no verdict on the current one.
	s.OSV.Version = "1.9.0"
	if fs := byRule(Check(Input{Listings: []Listing{listing("npm", "p", "2.0.0", s)}})); len(fs["osv/vulnerable-latest"]) != 0 {
		t.Fatal("stale OSV result used")
	}
	if percent(0.4) != "less than 1%" || percent(99.9) != "99%" {
		t.Fatal("percent")
	}
}

func TestScorecardAndBaseline(t *testing.T) {
	s := &connectors.Security{
		Scorecard: &connectors.Scorecard{Date: time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC), Checks: []connectors.ScorecardCheck{
			{Name: "Token-Permissions", Score: 0, Reason: "detected GitHub workflow tokens with excessive permissions", URL: "https://example.test/doc"},
			{Name: "Branch-Protection", Score: 0}, // covered by the baseline fact below
			{Name: "Fuzzing", Score: 7},
			{Name: "SAST", Score: -1},
			{Name: "Contributors", Score: 0},
			{Name: "Dangerous-Workflow", Score: 0},
		}},
		Baseline: &connectors.Baseline{SecurityPolicy: b(false), PrivateVulnReporting: b(true), DefaultBranchProtected: b(false), DefaultBranch: "main"},
	}
	fs := Check(Input{Repo: "o/r", Listings: []Listing{listing("github", "o/r", "v1", s)}})
	got := map[string]string{}
	for _, f := range fs {
		got[f.Rule] = f.Severity
	}
	want := map[string]string{
		"scorecard/token-permissions": Medium, "scorecard/dangerous-workflow": High,
		"baseline/security-policy": Low, "baseline/branch-protection": Low,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for r, sev := range want {
		if got[r] != sev {
			t.Fatalf("%s: got %q want %q (all: %v)", r, got[r], sev, got)
		}
	}
	for _, f := range fs {
		if f.Rule == "scorecard/token-permissions" && (f.URL != "https://example.test/doc" || !strings.Contains(f.Advice.Text, "https://example.test/doc")) {
			t.Fatalf("%+v", f)
		}
	}
}

func TestMaintainersAdded(t *testing.T) {
	cur := &connectors.Security{Maintainers: []string{"alice", "mallory"}}
	fs := Check(Input{Listings: []Listing{
		listing("npm", "p", "1", cur, &connectors.Security{Maintainers: []string{"alice"}}, &connectors.Security{Maintainers: []string{"alice", "mallory"}}),
		// No earlier state: nothing to compare with.
		listing("npm", "new", "1", cur),
		// PyPI organization (members not public) earlier: still nothing.
		listing("pypi", "org", "1", cur, &connectors.Security{}),
	}})
	if len(fs) != 1 || fs[0].Key != "mallory" || !fs[0].Alert || fs[0].Fingerprint() != "security:maintainers/added:npm:p:mallory" {
		t.Fatalf("%+v", fs)
	}
}

func TestTagRepointed(t *testing.T) {
	cur := &connectors.Security{TagDigests: map[string]string{"v1.0.0": "sha256:new", "v1.1.0": "sha256:b"}}
	fs := Check(Input{Listings: []Listing{
		listing("dockerhub", "o/i", "v1.1.0", cur, &connectors.Security{TagDigests: map[string]string{"v1.0.0": "sha256:old"}},
			&connectors.Security{TagDigests: map[string]string{"v1.0.0": "sha256:new", "v1.1.0": "sha256:b"}}),
	}})
	if len(fs) != 1 || fs[0].Key != "v1.0.0" || fs[0].Evidence[0] != "before: sha256:old" {
		t.Fatalf("%+v", fs)
	}
}

func TestNoSecurityFactsNoFindings(t *testing.T) {
	if fs := Check(Input{Listings: []Listing{{Registry: "npm", Identifier: "x", Current: connectors.Listing{LatestVersion: "1"}}}}); len(fs) != 0 {
		t.Fatal(fs)
	}
}

func TestPublisherAccounts(t *testing.T) {
	few := &connectors.Security{Maintainers: []string{"a", "b", "c", "d", "e"}}
	many := &connectors.Security{Maintainers: []string{"a", "b", "c", "d", "e", "f"}}
	fs := byRule(Check(Input{Repo: "o/r", Listings: []Listing{
		listing("npm", "few", "1.0.0", few),
		listing("crates", "many", "1.0.0", many),
		listing("dockerhub", "image", "1.0.0", many),
	}}))
	got := fs["publishers/many"]
	if len(got) != 1 || got[0].Identifier != "many" || got[0].Severity != Low || got[0].Alert || got[0].Advice.Title == "" {
		t.Fatalf("%+v", got)
	}
	// A new crates.io owner is an alert, like on npm and PyPI.
	fs = byRule(Check(Input{Repo: "o/r", Listings: []Listing{
		listing("crates", "c", "1.0.0", &connectors.Security{Maintainers: []string{"alice", "mallory"}}, &connectors.Security{Maintainers: []string{"alice"}}),
	}}))
	if a := fs["maintainers/added"]; len(a) != 1 || a[0].Key != "mallory" || !a[0].Alert {
		t.Fatalf("%+v", a)
	}
}

func TestLookalikes(t *testing.T) {
	fs := byRule(Check(Input{Repo: "acme/widget", Listings: []Listing{
		listing("npm", "widget-mcp", "1.0.0", &connectors.Security{Lookalikes: []connectors.Lookalike{
			{Name: "widgte-mcp"}, {Name: "widget-mcp-server", Repository: "https://github.com/someone/else"},
		}}),
		// Checked and none found, or never checked: no finding.
		listing("pypi", "widget-mcp", "1.0.0", &connectors.Security{Lookalikes: []connectors.Lookalike{}}),
		listing("crates", "widget", "1.0.0", &connectors.Security{}),
	}}))
	got := fs["lookalikes/found"]
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got[0].Severity != Medium || got[0].Key != "widgte-mcp" || got[0].Alert {
		t.Fatalf("a look-alike without a repository is medium and never an alert: %+v", got[0])
	}
	if got[1].Severity != Low || !strings.Contains(got[1].Evidence[0], "someone/else") {
		t.Fatalf("%+v", got[1])
	}
	if got[0].Advice.ID != "lookalike-package" || !strings.Contains(got[0].Advice.Text, "widgte-mcp") || got[0].Fingerprint() == got[1].Fingerprint() {
		t.Fatalf("%+v", got[0].Advice)
	}
}
