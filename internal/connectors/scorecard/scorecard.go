// SPDX-License-Identifier: AGPL-3.0-only

// Package scorecard reads OpenSSF Scorecard results (api.scorecard.dev)
// of GitHub repositories. Scorecard scans about a million popular
// repositories weekly; a repository outside that set answers 404, which
// liftoss reports as unavailable, never as a pass or a fail. See
// docs/connectors/scorecard.md.
package scorecard

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// DefaultURL is the Scorecard API.
const DefaultURL = "https://api.scorecard.dev"

// Client reads Scorecard results.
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
func Hosts() []string { return []string{"api.scorecard.dev"} }

type result struct {
	Date   time.Time `json:"date"`
	Score  float64   `json:"score"`
	Checks []struct {
		Name          string `json:"name"`
		Score         int    `json:"score"`
		Reason        string `json:"reason"`
		Documentation struct {
			URL string `json:"url"`
		} `json:"documentation"`
	} `json:"checks"`
}

// Get returns the latest result for a GitHub repository ("owner/name"),
// or connectors.ErrNotFound when Scorecard has not scanned it.
func (c *Client) Get(ctx context.Context, repo string) (*connectors.Scorecard, error) {
	repo, err := connectors.NormalizeIdentifier(connectors.GitHub, repo)
	if err != nil {
		return nil, err
	}
	owner, name, _ := strings.Cut(repo, "/")
	var r result
	if err := connectors.GetJSON(ctx, c.http, c.base+"/projects/github.com/"+url.PathEscape(owner)+"/"+url.PathEscape(name), nil, &r); err != nil {
		return nil, err
	}
	out := &connectors.Scorecard{Date: r.Date, Score: r.Score, Checks: []connectors.ScorecardCheck{}}
	for _, ch := range r.Checks {
		out.Checks = append(out.Checks, connectors.ScorecardCheck{Name: ch.Name, Score: ch.Score, Reason: ch.Reason, URL: ch.Documentation.URL})
	}
	return out, nil
}
