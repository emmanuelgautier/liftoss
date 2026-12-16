// SPDX-License-Identifier: AGPL-3.0-only

package github

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// ErrNeedsToken means an endpoint that GitHub only serves to authenticated
// callers (code search) was asked without collectors.github.token.
var ErrNeedsToken = errors.New("GitHub code search needs collectors.github.token")

// HasToken reports whether an instance-wide token is configured.
func (c *Client) HasToken() bool { return c.token != "" }

// maxTreeEntries bounds the repository tree kept in memory.
const maxTreeEntries = 100_000

// Tree lists the file paths of the default branch (one request). truncated
// is true when GitHub cut the tree (very large repositories): a file that
// is not in it may still exist.
func (c *Client) Tree(ctx context.Context, repo string) (paths []string, truncated bool, err error) {
	base, err := c.repoURL(repo)
	if err != nil {
		return nil, false, err
	}
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	if err := connectors.GetJSON(ctx, c.http, base+"/git/trees/HEAD?recursive=1", c.header(c.token), &tree); err != nil {
		return nil, false, err
	}
	for _, e := range tree.Tree {
		if e.Type == "blob" && len(paths) < maxTreeEntries {
			paths = append(paths, e.Path)
		}
	}
	return paths, tree.Truncated || len(tree.Tree) > maxTreeEntries, nil
}

// searchInterval spaces code searches: GitHub allows 10 a minute to
// authenticated callers.
const searchInterval = 6500 * time.Millisecond

type searchGate struct {
	mu   sync.Mutex
	last time.Time
	gap  time.Duration
}

// wait blocks until a search may run, or ctx is done.
func (g *searchGate) wait(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d := time.Until(g.last.Add(g.gap)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	g.last = time.Now()
	return nil
}

// SetSearchInterval changes the pause between code searches (tests).
func (c *Client) SetSearchInterval(d time.Duration) { c.gate.gap = d }

// CodeSearch is the result of one code search.
type CodeSearch struct {
	// Total is the number of matching files GitHub reports.
	Total int
	// Files is how many of them the first page lists (at most 100).
	Files int
	// Repos are the distinct repositories (lowercase owner/name) of the
	// listed files.
	Repos []string
	// Incomplete is GitHub's own flag: the search timed out and the result
	// is partial.
	Incomplete bool
}

// SearchCode runs a code search and returns its first page. GitHub's code
// search is incomplete (it indexes a subset of files) and capped, so the
// numbers are estimates, never exact counts.
func (c *Client) SearchCode(ctx context.Context, q string) (CodeSearch, error) {
	if c.token == "" {
		return CodeSearch{}, ErrNeedsToken
	}
	if err := c.gate.wait(ctx); err != nil {
		return CodeSearch{}, err
	}
	var res struct {
		Total      int  `json:"total_count"`
		Incomplete bool `json:"incomplete_results"`
		Items      []struct {
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		} `json:"items"`
	}
	u := c.api + "/search/code?per_page=100&q=" + url.QueryEscape(q)
	if err := connectors.GetJSON(ctx, c.http, u, c.header(c.token), &res); err != nil {
		if httpx.IsNotFound(err) {
			return CodeSearch{}, nil
		}
		return CodeSearch{}, err
	}
	out := CodeSearch{Total: res.Total, Files: len(res.Items), Incomplete: res.Incomplete}
	seen := map[string]bool{}
	for _, it := range res.Items {
		n := strings.ToLower(it.Repository.FullName)
		if n != "" && !seen[n] {
			seen[n] = true
			out.Repos = append(out.Repos, n)
		}
	}
	return out, nil
}
