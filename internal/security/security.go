// SPDX-License-Identifier: AGPL-3.0-only

// Package security turns the public facts connectors collect
// (connectors.Security) into findings with advice: missing provenance,
// known vulnerabilities, OpenSSF Scorecard and OSPS Baseline gaps, and
// signs of an account takeover (provenance regression, new maintainer,
// re-pointed image tag).
//
// Rules are pure functions over stored listings: they never fetch
// anything, so they are deterministic and tested with fixtures. Missing
// facts (nil) never produce a finding. See docs/security-advice.md.
package security

import (
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/security/advice"
)

// Severities, the same values as the findings table.
const (
	Critical = "critical"
	High     = "high"
	Medium   = "medium"
	Low      = "low"
	Info     = "info"
)

var severityRank = map[string]int{Critical: 0, High: 1, Medium: 2, Low: 3, Info: 4}

// Higher reports whether severity a is more severe than b.
func Higher(a, b string) bool {
	ra, ok := severityRank[a]
	if !ok {
		ra = 9
	}
	rb, ok := severityRank[b]
	if !ok {
		rb = 9
	}
	return ra < rb
}

// Listing is one distribution's latest listing, with its recent history
// (oldest first, ending before Current) for the rules that compare states.
type Listing struct {
	Registry   string
	Identifier string
	Current    connectors.Listing
	History    []connectors.Listing
}

// Input is everything the rules look at for one project.
type Input struct {
	// Repo is the project's GitHub repository, "owner/name".
	Repo     string
	Listings []Listing
}

// Finding is one security issue, stored as a finding's detail.
type Finding struct {
	Rule       string `json:"rule"`
	Severity   string `json:"severity"`
	Registry   string `json:"registry"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	// Alert marks possible account-takeover signals, shown at the top of
	// the Security tab.
	Alert bool `json:"alert,omitempty"`
	// Key distinguishes several findings of one rule on one distribution
	// (a maintainer, a tag, a Scorecard check).
	Key      string   `json:"key,omitempty"`
	Version  string   `json:"version,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	// Source names where the data comes from (osv.dev, OpenSSF Scorecard…).
	Source string        `json:"source,omitempty"`
	URL    string        `json:"url,omitempty"`
	Advice advice.Advice `json:"advice"`
}

// Fingerprint identifies a finding across runs. It ignores the version on
// purpose: a problem that persists across releases stays one finding.
func (f Finding) Fingerprint() string {
	fp := "security:" + f.Rule + ":" + f.Registry + ":" + f.Identifier
	if f.Key != "" {
		fp += ":" + f.Key
	}
	return fp
}

// Check runs every rule.
func Check(in Input) []Finding {
	var out []Finding
	for _, l := range in.Listings {
		if l.Current.Security == nil {
			continue
		}
		for _, rule := range rules {
			out = append(out, rule(in, l)...)
		}
	}
	for i := range out {
		f := &out[i]
		f.Advice = advice.Render(f.Advice.ID, advice.Data{
			Name: f.Identifier, Repo: in.Repo, Registry: f.Registry, Version: f.Version, Key: f.Key, URL: f.URL,
		})
	}
	return out
}

type rule func(in Input, l Listing) []Finding

var rules = []rule{
	packageProvenance,
	imageSignature,
	releaseAttestations,
	vulnerableLatest,
	vulnerableDownloads,
	scorecardChecks,
	baselineControls,
	maintainersAdded,
	publisherAccounts,
	tagRepointed,
	lookalikesFound,
}

func newFinding(l Listing, rule, severity, title, adviceID string) Finding {
	return Finding{Rule: rule, Severity: severity, Registry: l.Registry, Identifier: l.Identifier, Title: title,
		Advice: advice.Advice{ID: adviceID}}
}

func isImage(registry string) bool {
	return registry == string(connectors.DockerHub) || registry == string(connectors.GHCR)
}

func joinMax(items []string, max int) string {
	if len(items) > max {
		return strings.Join(items[:max], ", ") + "…"
	}
	return strings.Join(items, ", ")
}
