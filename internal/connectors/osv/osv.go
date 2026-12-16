// SPDX-License-Identifier: AGPL-3.0-only

// Package osv looks up known vulnerabilities of published versions in the
// OSV database (api.osv.dev). It is not a registry connector: the worker
// calls it after collecting an npm, PyPI, crates.io or Go distribution.
// See docs/connectors/osv.md.
package osv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// DefaultURL is the OSV API.
const DefaultURL = "https://api.osv.dev"

// Bounds on one lookup: versions queried in one batch and vulnerabilities
// fetched in detail (only those of the latest version are).
const (
	maxVersions = 200
	maxDetails  = 25
)

// Client queries OSV.
type Client struct {
	http *httpx.Client
	base string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/")}
}

// Hosts lists the hosts the client calls.
func Hosts() []string { return []string{"api.osv.dev"} }

// Ecosystem returns OSV's ecosystem name for a registry.
func Ecosystem(r connectors.Registry) (string, bool) {
	switch r {
	case connectors.NPM:
		return "npm", true
	case connectors.PyPI:
		return "PyPI", true
	case connectors.Crates:
		return "crates.io", true
	case connectors.Go:
		return "Go", true
	}
	return "", false
}

type query struct {
	Package struct {
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
	} `json:"package"`
	Version string `json:"version"`
}

type batchResponse struct {
	Results []struct {
		Vulns []struct {
			ID string `json:"id"`
		} `json:"vulns"`
	} `json:"results"`
}

type entry struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Aliases  []string `json:"aliases"`
	Severity []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	DatabaseSpecific struct {
		Severity string `json:"severity"`
	} `json:"database_specific"`
	Affected []struct {
		Package struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Events []struct {
				Fixed string `json:"fixed"`
			} `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
}

// Check looks up the latest version and the other given versions (e.g.
// the ones downloaded recently) of a package. Only the latest version's
// vulnerabilities are fetched in detail; for the others only the IDs are
// kept.
func (c *Client) Check(ctx context.Context, reg connectors.Registry, name, latest string, versions []string) (*connectors.OSVResult, error) {
	eco, ok := Ecosystem(reg)
	if !ok {
		return nil, fmt.Errorf("osv: no ecosystem for %s", reg)
	}
	all := []string{latest}
	seen := map[string]bool{latest: true}
	for _, v := range versions {
		if !seen[v] && len(all) < maxVersions {
			seen[v] = true
			all = append(all, v)
		}
	}
	qs := make([]query, len(all))
	for i, v := range all {
		qs[i].Package.Ecosystem, qs[i].Package.Name, qs[i].Version = eco, name, v
	}
	var br batchResponse
	if err := c.postJSON(ctx, "/v1/querybatch", map[string]any{"queries": qs}, &br); err != nil {
		return nil, err
	}
	if len(br.Results) != len(all) {
		return nil, errors.New("osv: unexpected number of results")
	}
	res := &connectors.OSVResult{Version: latest, Vulnerabilities: []connectors.Vulnerability{}}
	for i, v := range all {
		if i == 0 || len(br.Results[i].Vulns) == 0 {
			continue
		}
		if res.VulnerableVersions == nil {
			res.VulnerableVersions = map[string][]string{}
		}
		for _, vu := range br.Results[i].Vulns {
			res.VulnerableVersions[v] = append(res.VulnerableVersions[v], vu.ID)
		}
	}
	for i, vu := range br.Results[0].Vulns {
		if i == maxDetails {
			break
		}
		var e entry
		if err := connectors.GetJSON(ctx, c.http, c.base+"/v1/vulns/"+url.PathEscape(vu.ID), nil, &e); err != nil {
			return nil, err
		}
		res.Vulnerabilities = append(res.Vulnerabilities, toVulnerability(e, eco, name))
	}
	if len(br.Results[0].Vulns) > 0 {
		if res.VulnerableVersions == nil {
			res.VulnerableVersions = map[string][]string{}
		}
		for _, vu := range br.Results[0].Vulns {
			res.VulnerableVersions[latest] = append(res.VulnerableVersions[latest], vu.ID)
		}
	}
	return res, nil
}

func toVulnerability(e entry, eco, name string) connectors.Vulnerability {
	v := connectors.Vulnerability{ID: e.ID, Aliases: e.Aliases, Summary: e.Summary, Severity: severity(e),
		URL: "https://osv.dev/vulnerability/" + url.PathEscape(e.ID)}
	fixed := map[string]bool{}
	for _, a := range e.Affected {
		if a.Package.Ecosystem != eco || !strings.EqualFold(a.Package.Name, name) {
			continue
		}
		for _, r := range a.Ranges {
			for _, ev := range r.Events {
				if ev.Fixed != "" && !fixed[ev.Fixed] {
					fixed[ev.Fixed] = true
					v.Fixed = append(v.Fixed, ev.Fixed)
				}
			}
		}
	}
	sort.Strings(v.Fixed)
	return v
}

// severity is the advisory's own rating (GitHub advisories carry one),
// else the rating of its CVSS v3 base score, else "unknown".
func severity(e entry) string {
	switch strings.ToUpper(e.DatabaseSpecific.Severity) {
	case "CRITICAL":
		return "critical"
	case "HIGH":
		return "high"
	case "MODERATE", "MEDIUM":
		return "medium"
	case "LOW":
		return "low"
	}
	for _, s := range e.Severity {
		if s.Type != "CVSS_V3" {
			continue
		}
		if score, err := CVSS3BaseScore(s.Score); err == nil {
			return Rating(score)
		}
	}
	return "unknown"
}

func (c *Client) postJSON(ctx context.Context, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(ctx, http.MethodPost, c.base+path, http.Header{"Content-Type": {"application/json"}}, b)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("osv: decode response: %w", err)
	}
	return nil
}
