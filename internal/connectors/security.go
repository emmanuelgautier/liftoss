// SPDX-License-Identifier: AGPL-3.0-only

package connectors

import "time"

// Security holds the public facts the security rules need
// (internal/security). Connectors fill what their registry publishes and
// leave the rest nil: nil always means "not known", never "no".
type Security struct {
	// Provenance records whether recent versions carry a publish
	// attestation, newest first (bounded per connector).
	Provenance []VersionProvenance `json:"provenance,omitempty"`
	// Maintainers are the accounts that can publish (npm maintainers,
	// PyPI roles), sorted. Nil when the registry does not say.
	Maintainers []string `json:"maintainers,omitempty"`
	// TagDigests maps release tags to the digest they point at (images).
	TagDigests map[string]string `json:"tag_digests,omitempty"`
	// LatestDigest is the digest of the latest release tag (images).
	LatestDigest string `json:"latest_digest,omitempty"`
	// LatestSigned says whether a cosign signature or attestation exists
	// for LatestDigest.
	LatestSigned *bool `json:"latest_signed,omitempty"`
	// VersionDownloads are downloads per version over DownloadsPeriod
	// (npm publishes the last 7 days).
	VersionDownloads map[string]int64 `json:"version_downloads,omitempty"`
	DownloadsPeriod  string           `json:"downloads_period,omitempty"`
	// OSV is the result of the OSV lookup, nil when it was not run.
	OSV *OSVResult `json:"osv,omitempty"`
	// Scorecard is the OpenSSF Scorecard result of a GitHub repository.
	Scorecard *Scorecard `json:"scorecard,omitempty"`
	// Baseline holds OSPS Baseline facts of a GitHub repository.
	Baseline *Baseline `json:"baseline,omitempty"`
	// ReleaseAttestations covers the latest GitHub release's assets.
	ReleaseAttestations *ReleaseAttestations `json:"release_attestations,omitempty"`
	// Lookalikes are packages on the same registry with a name close to
	// this one that are not the project's (typosquatting candidates). Nil
	// when the check was not run; an empty list means none was found.
	Lookalikes []Lookalike `json:"lookalikes,omitempty"`
	// LookalikesCheckedAt is when the candidates were last looked up (the
	// check is weekly).
	LookalikesCheckedAt *time.Time `json:"lookalikes_checked_at,omitempty"`
}

// Lookalike is a package whose name is close to the project's.
type Lookalike struct {
	Name string `json:"name"`
	// Repository is the source repository the package declares, "" if none.
	Repository string `json:"repository,omitempty"`
}

// VersionProvenance says whether one version has a publish attestation.
type VersionProvenance struct {
	Version     string     `json:"version"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Attested    bool       `json:"attested"`
}

// OSVResult is what OSV knows about a package's versions.
type OSVResult struct {
	// Version is the version Vulnerabilities apply to (the latest).
	Version         string          `json:"version"`
	Vulnerabilities []Vulnerability `json:"vulnerabilities"`
	// VulnerableVersions maps versions found in VersionDownloads to the
	// IDs of the vulnerabilities affecting them.
	VulnerableVersions map[string][]string `json:"vulnerable_versions,omitempty"`
}

// Vulnerability is one OSV entry affecting a version.
type Vulnerability struct {
	ID      string   `json:"id"`
	Aliases []string `json:"aliases,omitempty"`
	Summary string   `json:"summary,omitempty"`
	// Severity is critical, high, medium, low or unknown: the advisory's
	// own rating, else computed from its CVSS v3 vector.
	Severity string `json:"severity"`
	// Fixed lists the versions that fix it, when OSV says.
	Fixed []string `json:"fixed,omitempty"`
	URL   string   `json:"url"`
}

// Scorecard is an OpenSSF Scorecard result.
type Scorecard struct {
	Date  time.Time `json:"date"`
	Score float64   `json:"score"`
	// Checks lists every check; a score of -1 means "not applicable".
	Checks []ScorecardCheck `json:"checks"`
}

// ScorecardCheck is one Scorecard check.
type ScorecardCheck struct {
	Name   string `json:"name"`
	Score  int    `json:"score"`
	Reason string `json:"reason,omitempty"`
	URL    string `json:"url,omitempty"`
}

// Baseline holds OSPS Baseline level 1 facts computable from public data.
// A nil field could not be checked.
type Baseline struct {
	SecurityPolicy         *bool  `json:"security_policy,omitempty"`
	CodeOwners             *bool  `json:"code_owners,omitempty"`
	PrivateVulnReporting   *bool  `json:"private_vulnerability_reporting,omitempty"`
	DefaultBranchProtected *bool  `json:"default_branch_protected,omitempty"`
	DefaultBranch          string `json:"default_branch,omitempty"`
}

// ReleaseAttestations counts GitHub artifact attestations on the latest
// release's assets (signature and checksum side files excluded).
type ReleaseAttestations struct {
	Release  string `json:"release"`
	Checked  int    `json:"checked"`
	Attested int    `json:"attested"`
	// Unattested lists the checked asset names without an attestation.
	Unattested []string `json:"unattested,omitempty"`
	// Signatures lists signature side files (.sig, .sigstore.json…)
	// published with the release, e.g. a cosign-signed checksums file.
	Signatures []string `json:"signatures,omitempty"`
}

// Bool returns a pointer to b, for the optional facts above.
func Bool(b bool) *bool { return &b }
