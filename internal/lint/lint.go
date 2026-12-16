// SPDX-License-Identifier: AGPL-3.0-only

// Package lint checks a repository's listings: `.liftoss.yaml` against its
// schema (Manifest), and every registry listing against the manifest's
// listing section or the GitHub repository (Listings). The worker, `liftoss
// lint` and the GitHub Action run the same rules (docs/listing-consistency.md).
package lint

import (
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

// Severity of a finding.
type Severity string

// Severities.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Annotation is the GitHub Actions workflow command for the severity.
func (s Severity) Annotation() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	}
	return "notice"
}

// FindingSeverity maps a lint severity onto the findings table's scale.
func (s Severity) FindingSeverity() string {
	switch s {
	case SeverityError:
		return "high"
	case SeverityWarning:
		return "medium"
	}
	return "info"
}

// Finding is one problem.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Path     string   `json:"path,omitempty"`
	Message  string   `json:"message"`
}

// Report is the result of linting one file: problems in the manifest
// itself, and listing problems on the registries.
type Report struct {
	File     string           `json:"file"`
	Findings []Finding        `json:"findings"`
	Listings []ListingFinding `json:"listings"`
}

// CountAtLeast counts findings at sev or more severe.
func (r Report) CountAtLeast(sev Severity) int {
	n := 0
	for _, f := range r.Findings {
		if severityRank(f.Severity) <= severityRank(sev) {
			n++
		}
	}
	for _, f := range r.Listings {
		if severityRank(f.Severity) <= severityRank(sev) {
			n++
		}
	}
	return n
}

// Failed reports whether any finding is an error.
func (r Report) Failed() bool {
	for _, f := range r.Findings {
		if f.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Manifest validates a `.liftoss.yaml`.
func Manifest(file string, b []byte) Report {
	r := Report{File: file, Findings: []Finding{}, Listings: []ListingFinding{}}
	_, issues, err := manifest.Parse(b)
	if err != nil {
		r.Findings = append(r.Findings, Finding{Rule: "manifest/syntax", Severity: SeverityError, Message: err.Error()})
		return r
	}
	for _, i := range issues {
		msg := i.Message
		if i.Path != "" {
			msg = i.Path + ": " + msg
		}
		r.Findings = append(r.Findings, Finding{Rule: "manifest/schema", Severity: SeverityError, Path: i.Path, Message: msg})
	}
	return r
}
