// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Needles are the names a project is referenced by in agent configuration:
// what a client would run (npx, uvx, docker run), and its repository.
type Needles struct {
	// Repo is "owner/name".
	Repo string
	// NPM, PyPI and Images are the package names and image references of
	// the project's MCP server, in order of preference.
	NPM, PyPI, Images []string
	// Skills are the folder names of the skills the repository ships.
	Skills []string
	// Kinds are the project's kinds (mcp, skill, plugin).
	Kinds []string
}

// maxConfigNeedles bounds the package names searched in client configs: a
// code search costs 6.5 seconds of the rate limit.
const maxConfigNeedles = 2

// maxSkillNeedles bounds the skill names searched.
const maxSkillNeedles = 2

// Query is one code search.
type Query struct {
	Metric string
	Q      string
}

// configFiles are the client configuration files that start an MCP server.
// GitHub's code search has no OR: one search per file name. "mcp.json" also
// matches .cursor/mcp.json and .vscode/mcp.json.
var configFiles = []string{".mcp.json", "mcp.json", "claude_desktop_config.json"}

// instructionFiles are the files agents read project instructions from.
var instructionFiles = []string{"AGENTS.md", "CLAUDE.md"}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, "") + `"` }

// Queries lists the code searches for a project.
func Queries(n Needles) []Query {
	var out []Query
	has := func(k string) bool {
		for _, x := range n.Kinds {
			if x == k {
				return true
			}
		}
		return false
	}
	if has(KindMCP) {
		var needles []string
		needles = append(needles, n.NPM...)
		needles = append(needles, n.PyPI...)
		needles = append(needles, n.Images...)
		if len(needles) > maxConfigNeedles {
			needles = needles[:maxConfigNeedles]
		}
		for _, needle := range needles {
			for _, f := range configFiles {
				out = append(out, Query{metric.AgentConfigRepos, quote(needle) + " filename:" + f})
			}
		}
	}
	if has(KindSkill) {
		for i, s := range n.Skills {
			if i == maxSkillNeedles {
				break
			}
			out = append(out, Query{metric.AgentSkillRepos, quote("name: "+s) + " path:.claude/skills filename:SKILL.md"})
		}
	}
	if has(KindPlugin) && n.Repo != "" {
		out = append(out, Query{metric.AgentMarketplaceRepos, quote(n.Repo) + " filename:marketplace.json"})
	}
	if len(n.Kinds) > 0 && n.Repo != "" {
		// The first name an agent instruction would use for the project.
		needle := n.Repo
		if len(n.NPM) > 0 {
			needle = n.NPM[0]
		} else if len(n.PyPI) > 0 {
			needle = n.PyPI[0]
		}
		for _, f := range instructionFiles {
			out = append(out, Query{metric.AgentInstructionRepos, quote(needle) + " filename:" + f})
		}
	}
	return out
}

// Count is the repositories one metric found.
type Count struct {
	Metric  string
	Value   int64
	Quality storage.Quality
	Note    string
}

// searcher is what Usage needs of the GitHub client.
type searcher interface {
	SearchCode(ctx context.Context, q string) (github.CodeSearch, error)
}

// Usage runs the project's code searches and returns one count per metric
// with at least one successful search. A failed search leaves its metric out
// (unavailable), it never counts as zero. Every count is partial or
// estimated: GitHub's code search indexes a subset of files and lists at
// most 100 per search.
func (c *Client) Usage(ctx context.Context, n Needles) ([]Count, []string, error) {
	if !c.UsageEnabled() {
		return nil, nil, nil
	}
	return usage(ctx, c.gh, n)
}

func usage(ctx context.Context, s searcher, n Needles) ([]Count, []string, error) {
	own := strings.ToLower(n.Repo)
	type acc struct {
		repos      map[string]bool
		estimate   float64
		exact      bool
		searched   int
		failed     int
		incomplete bool
	}
	by := map[string]*acc{}
	var order []string
	var notes []string
	for _, q := range Queries(n) {
		a := by[q.Metric]
		if a == nil {
			a = &acc{repos: map[string]bool{}, exact: true}
			by[q.Metric] = a
			order = append(order, q.Metric)
		}
		res, err := s.SearchCode(ctx, q.Q)
		if err != nil {
			if errors.Is(err, github.ErrNeedsToken) || ctx.Err() != nil {
				return nil, notes, err
			}
			a.failed++
			continue
		}
		a.searched++
		a.incomplete = a.incomplete || res.Incomplete
		var others []string
		for _, r := range res.Repos {
			if r != own {
				others = append(others, r)
			}
		}
		for _, r := range others {
			a.repos[r] = true
		}
		if res.Total > res.Files {
			// Only the first page is listed: scale the share of distinct
			// repositories to the total.
			a.exact = false
			if res.Files > 0 {
				a.estimate += float64(res.Total) * float64(len(others)) / float64(res.Files)
			}
		} else {
			a.estimate += float64(len(others))
		}
	}
	var out []Count
	for _, m := range order {
		a := by[m]
		if a.searched == 0 || a.failed > 0 {
			notes = append(notes, fmt.Sprintf("%s: %d of %d code searches failed, so it is not shown", m, a.failed, a.failed+a.searched))
			continue
		}
		c := Count{Metric: m}
		switch {
		case a.exact && !a.incomplete:
			c.Value, c.Quality = int64(len(a.repos)), storage.QualityPartial
			c.Note = "repositories found by GitHub code search, which indexes a subset of files: at least this many"
		default:
			c.Value, c.Quality = int64(math.Round(a.estimate)), storage.QualityEstimated
			c.Note = "estimated from GitHub code search: only the first 100 files of each search are listed and a repository can match several searches"
		}
		out = append(out, c)
	}
	return out, notes, nil
}

// Snapshots turns counts into snapshots stamped at the time of the search.
func Snapshots(counts []Count, at time.Time) []storage.Snapshot {
	out := make([]storage.Snapshot, 0, len(counts))
	for _, c := range counts {
		out = append(out, storage.Snapshot{Metric: c.Metric, Value: c.Value, FetchedAt: at, Quality: c.Quality})
	}
	return out
}
