// SPDX-License-Identifier: AGPL-3.0-only

package security

import (
	"fmt"
	"sort"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

// packageProvenance: the latest npm or PyPI version has no publish
// attestation. When an earlier version had one, it is a regression: the
// usual CI path was bypassed, a possible account takeover.
func packageProvenance(_ Input, l Listing) []Finding {
	var rule, adviceID string
	switch connectors.Registry(l.Registry) {
	case connectors.NPM:
		rule, adviceID = "provenance/npm-missing", "npm-provenance"
	case connectors.PyPI:
		rule, adviceID = "provenance/pypi-missing", "pypi-trusted-publishing"
	default:
		return nil
	}
	p := l.Current.Security.Provenance
	if len(p) == 0 || p[0].Version != l.Current.LatestVersion || p[0].Attested {
		return nil
	}
	for _, older := range p[1:] {
		if older.Attested {
			f := newFinding(l, "provenance/regression", High,
				fmt.Sprintf("%s was published without provenance, but %s had it", p[0].Version, older.Version), "provenance-regression")
			f.Alert, f.Version = true, p[0].Version
			f.Evidence = []string{"latest version: " + p[0].Version + " (no attestation)", "last attested version: " + older.Version}
			return []Finding{f}
		}
	}
	f := newFinding(l, rule, Medium, fmt.Sprintf("%s has no provenance attestation", p[0].Version), adviceID)
	f.Version = p[0].Version
	return []Finding{f}
}

// imageSignature: the latest image has no cosign signature or sigstore
// attestation. When the image of an earlier collection was signed, it is
// a regression.
func imageSignature(_ Input, l Listing) []Finding {
	s := l.Current.Security
	if !isImage(l.Registry) || s.LatestSigned == nil || *s.LatestSigned {
		return nil
	}
	for i := len(l.History) - 1; i >= 0; i-- {
		h := l.History[i].Security
		if h != nil && h.LatestSigned != nil && *h.LatestSigned && h.LatestDigest != s.LatestDigest {
			f := newFinding(l, "provenance/regression", High,
				fmt.Sprintf("%s is not signed, but the previous image (%s) was", l.Current.LatestVersion, l.History[i].LatestVersion), "image-regression")
			f.Alert, f.Version = true, l.Current.LatestVersion
			f.Evidence = []string{"unsigned digest: " + s.LatestDigest, "previous signed digest: " + h.LatestDigest}
			return []Finding{f}
		}
	}
	f := newFinding(l, "provenance/image-unsigned", Medium,
		fmt.Sprintf("%s has no cosign signature or attestation", l.Current.LatestVersion), "image-signing")
	f.Version = l.Current.LatestVersion
	f.Evidence = []string{"digest: " + s.LatestDigest}
	return []Finding{f}
}

// releaseAttestations: none of the checked assets of the latest GitHub
// release has an artifact attestation. A release that ships signature
// files is only reported as information.
func releaseAttestations(_ Input, l Listing) []Finding {
	ra := l.Current.Security.ReleaseAttestations
	if l.Registry != string(connectors.GitHub) || ra == nil || ra.Checked == 0 || ra.Attested > 0 {
		return nil
	}
	sev, title := Low, fmt.Sprintf("Release %s has no GitHub artifact attestation", ra.Release)
	if len(ra.Signatures) > 0 {
		sev = Info
		title = fmt.Sprintf("Release %s is signed but has no GitHub artifact attestation", ra.Release)
	}
	f := newFinding(l, "provenance/release-unattested", sev, title, "release-attestations")
	f.Version = ra.Release
	f.Evidence = []string{"assets checked without attestation: " + joinMax(ra.Unattested, 5)}
	if len(ra.Signatures) > 0 {
		f.Evidence = append(f.Evidence, "signature files: "+joinMax(ra.Signatures, 5))
	}
	return []Finding{f}
}

// vulnerableLatest: OSV lists vulnerabilities affecting the latest
// version. The finding takes the highest severity among them; an advisory
// without any rating counts as medium.
func vulnerableLatest(_ Input, l Listing) []Finding {
	o := l.Current.Security.OSV
	if o == nil || o.Version != l.Current.LatestVersion || len(o.Vulnerabilities) == 0 {
		return nil
	}
	sev := Low
	var ev []string
	for _, v := range o.Vulnerabilities {
		s := v.Severity
		if s == "unknown" || s == "" {
			s = Medium
		}
		if Higher(s, sev) {
			sev = s
		}
		line := v.ID + " (" + v.Severity + ")"
		if v.Summary != "" {
			line += ": " + v.Summary
		}
		if len(v.Fixed) > 0 {
			line += "; fixed in " + strings.Join(v.Fixed, ", ")
		}
		ev = append(ev, line)
	}
	n := len(o.VulnerableVersions[o.Version])
	if n < len(o.Vulnerabilities) {
		n = len(o.Vulnerabilities)
	}
	f := newFinding(l, "osv/vulnerable-latest", sev, fmt.Sprintf("%s has %d known %s", o.Version, n, plural(n, "vulnerability", "vulnerabilities")), "osv-vulnerable-latest")
	f.Version, f.Evidence, f.Source, f.URL = o.Version, ev, "OSV", o.Vulnerabilities[0].URL
	return []Finding{f}
}

// vulnerableDownloads: the share of recent downloads (per-version counts,
// npm only today) going to versions OSV lists as vulnerable.
func vulnerableDownloads(_ Input, l Listing) []Finding {
	s := l.Current.Security
	if s.OSV == nil || len(s.VersionDownloads) == 0 || len(s.OSV.VulnerableVersions) == 0 {
		return nil
	}
	var total, vulnerable int64
	type vd struct {
		version string
		n       int64
	}
	var hits []vd
	for v, n := range s.VersionDownloads {
		total += n
		if len(s.OSV.VulnerableVersions[v]) > 0 {
			vulnerable += n
			hits = append(hits, vd{v, n})
		}
	}
	if total == 0 || vulnerable == 0 {
		return nil
	}
	share := float64(vulnerable) / float64(total) * 100
	var sev string
	switch {
	case share >= 50:
		sev = High
	case share >= 20:
		sev = Medium
	case share >= 5:
		sev = Low
	default:
		sev = Info
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].n > hits[j].n })
	f := newFinding(l, "osv/vulnerable-downloads", sev,
		fmt.Sprintf("%s of %s downloads are of versions with known vulnerabilities", percent(share), periodLabel(s.DownloadsPeriod)), "osv-vulnerable-downloads")
	for i, h := range hits {
		if i == 5 {
			break
		}
		f.Evidence = append(f.Evidence, fmt.Sprintf("%s: %d downloads (%s)", h.version, h.n, joinMax(s.OSV.VulnerableVersions[h.version], 3)))
	}
	if len(s.VersionDownloads) > 200 {
		f.Evidence = append(f.Evidence, "only the 200 most downloaded versions were checked: the share is a lower bound")
	}
	f.Source = "OSV"
	return []Finding{f}
}

// scorecardRisk maps Scorecard checks to finding severities, one step
// below Scorecard's own risk level (Critical → high, High → medium,
// Medium → low, Low → info): these are hygiene gaps, not incidents.
// Contributors is left out: it is not something a maintainer can fix.
var scorecardRisk = map[string]string{
	"Dangerous-Workflow": High, "Webhooks": High,
	"Binary-Artifacts": Medium, "Branch-Protection": Medium, "Code-Review": Medium, "Dependency-Update-Tool": Medium,
	"Maintained": Medium, "Signed-Releases": Medium, "Token-Permissions": Medium, "Vulnerabilities": Medium,
	"Fuzzing": Low, "Packaging": Low, "Pinned-Dependencies": Low, "SAST": Low, "Security-Policy": Low,
	"CI-Tests": Info, "CII-Best-Practices": Info, "License": Info, "SBOM": Info,
}

// scorecardThreshold: checks scoring below it are reported.
const scorecardThreshold = 5

// scorecardChecks: OpenSSF Scorecard checks scoring below 5/10 (-1 means
// not applicable). Branch protection and the security policy are left to
// the baseline rules when those facts are known, to avoid duplicates.
func scorecardChecks(_ Input, l Listing) []Finding {
	s := l.Current.Security
	if l.Registry != string(connectors.GitHub) || s.Scorecard == nil {
		return nil
	}
	var out []Finding
	for _, ch := range s.Scorecard.Checks {
		sev, ok := scorecardRisk[ch.Name]
		if !ok || ch.Score < 0 || ch.Score >= scorecardThreshold {
			continue
		}
		if b := s.Baseline; b != nil && (ch.Name == "Branch-Protection" && b.DefaultBranchProtected != nil ||
			ch.Name == "Security-Policy" && b.SecurityPolicy != nil) {
			continue
		}
		f := newFinding(l, "scorecard/"+strings.ToLower(ch.Name), sev, fmt.Sprintf("Scorecard %s: %d/10", ch.Name, ch.Score), "scorecard")
		f.Key, f.Source, f.URL = ch.Name, "OpenSSF Scorecard", ch.URL
		if ch.Reason != "" {
			f.Evidence = []string{ch.Reason}
		}
		f.Evidence = append(f.Evidence, "scanned "+s.Scorecard.Date.Format("2006-01-02"))
		out = append(out, f)
	}
	return out
}

// baselineControls: OSPS Baseline level 1 controls computable from public
// data.
func baselineControls(_ Input, l Listing) []Finding {
	b := l.Current.Security.Baseline
	if l.Registry != string(connectors.GitHub) || b == nil {
		return nil
	}
	var out []Finding
	add := func(fact *bool, rule, sev, title, adviceID string) {
		if fact != nil && !*fact {
			out = append(out, newFinding(l, rule, sev, title, adviceID))
		}
	}
	add(b.SecurityPolicy, "baseline/security-policy", Low, "No security policy (SECURITY.md)", "security-policy")
	add(b.PrivateVulnReporting, "baseline/private-vulnerability-reporting", Low, "Private vulnerability reporting is disabled", "private-vulnerability-reporting")
	add(b.DefaultBranchProtected, "baseline/branch-protection", Low, fmt.Sprintf("The default branch (%s) is not protected", b.DefaultBranch), "branch-protection")
	add(b.CodeOwners, "baseline/codeowners", Info, "No CODEOWNERS file", "codeowners")
	return out
}

// maintainersAdded: an account that can publish appeared since the start
// of the history window. The finding stays while the window covers the
// change (30 days), unless dismissed.
func maintainersAdded(_ Input, l Listing) []Finding {
	cur := l.Current.Security.Maintainers
	if cur == nil || !hasPublishers(l.Registry) {
		return nil
	}
	var before []string
	found := false
	for _, h := range l.History {
		if h.Security != nil && h.Security.Maintainers != nil {
			before, found = h.Security.Maintainers, true
			break
		}
	}
	if !found {
		return nil
	}
	known := map[string]bool{}
	for _, m := range before {
		known[m] = true
	}
	var out []Finding
	for _, m := range cur {
		if known[m] {
			continue
		}
		f := newFinding(l, "maintainers/added", High, fmt.Sprintf("%s can now publish %s", m, l.Identifier), "maintainer-added")
		f.Alert, f.Key = true, m
		f.Evidence = []string{"previous maintainers: " + joinMax(before, 10), "current maintainers: " + joinMax(cur, 10)}
		out = append(out, f)
	}
	return out
}

// hasPublishers: the registries that say who can publish a package.
func hasPublishers(registry string) bool {
	switch connectors.Registry(registry) {
	case connectors.NPM, connectors.PyPI, connectors.Crates, connectors.NuGet:
		return true
	}
	return false
}

// maxPublishers is the number of accounts with publish rights above which
// the list is worth reviewing: every account is a way to take the package.
const maxPublishers = 5

// publisherAccounts: many accounts can publish the package. A low
// finding, not an alert: it asks for a review of who still needs the
// right, and for 2FA on every account (which the registries enforce
// per account, not per package, so liftoss cannot see it).
func publisherAccounts(_ Input, l Listing) []Finding {
	m := l.Current.Security.Maintainers
	if !hasPublishers(l.Registry) || len(m) <= maxPublishers {
		return nil
	}
	f := newFinding(l, "publishers/many", Low, fmt.Sprintf("%d accounts can publish %s", len(m), l.Identifier), "publisher-accounts")
	f.Evidence = []string{"accounts: " + joinMax(m, 10)}
	return []Finding{f}
}

// tagRepointed: a release tag now points at a different image than it did
// earlier in the history window. Release tags are expected to be
// immutable; a re-push can be a fix, or someone replacing the image.
func tagRepointed(_ Input, l Listing) []Finding {
	cur := l.Current.Security.TagDigests
	if len(cur) == 0 || l.Registry != string(connectors.DockerHub) {
		return nil
	}
	tags := make([]string, 0, len(cur))
	for t := range cur {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	var out []Finding
	for _, tag := range tags {
		for _, h := range l.History {
			if h.Security == nil {
				continue
			}
			if old := h.Security.TagDigests[tag]; old != "" && old != cur[tag] {
				f := newFinding(l, "docker/tag-repointed", High, fmt.Sprintf("Tag %s now points to a different image", tag), "tag-repointed")
				f.Alert, f.Key, f.Version = true, tag, tag
				f.Evidence = []string{"before: " + old, "now: " + cur[tag]}
				out = append(out, f)
				break
			}
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func percent(p float64) string {
	if p < 1 {
		return "less than 1%"
	}
	return fmt.Sprintf("%d%%", int(p)) // rounded down: never overstate
}

func periodLabel(p string) string {
	if p == "last-week" {
		return "last week's"
	}
	return "recent"
}

// lookalikesFound: a package with a name close to the project's exists on
// the registry and is not the project's. A medium finding when it declares
// no repository (typosquats usually hide), low otherwise. Never an alert: a
// close name is often an unrelated project.
func lookalikesFound(_ Input, l Listing) []Finding {
	var out []Finding
	for _, la := range l.Current.Security.Lookalikes {
		sev, ev := Medium, "declares no source repository"
		if la.Repository != "" {
			sev, ev = Low, "declares the repository "+la.Repository
		}
		f := newFinding(l, "lookalikes/found", sev, fmt.Sprintf("%s on %s has a name close to %s", la.Name, l.Registry, l.Identifier), "lookalike-package")
		f.Key = la.Name
		f.Evidence = []string{la.Name + " " + ev, "the weekly check looks up names made by a dropped, doubled or swapped letter, another separator, a look-alike character or a common affix"}
		f.Source = l.Registry
		out = append(out, f)
	}
	return out
}
