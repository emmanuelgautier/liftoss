// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/agent"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/lookalike"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// mcpRegistries are the channels that list MCP servers.
func isMCPRegistry(r string) bool {
	switch connectors.Registry(r) {
	case connectors.MCP, connectors.GitHubMCP, connectors.Smithery:
		return true
	}
	return false
}

// readMCPManifest keeps the manifest's mcp section in the GitHub listing
// (the install kit reads it) and parses the tools file it points to.
func (c *Collector) readMCPManifest(ctx context.Context, repo string, m *manifest.MCP, l *connectors.Listing) {
	l.Extra["manifest_mcp"] = m
	delete(l.Extra, "mcp_tools")
	delete(l.Extra, "mcp_tools_error")
	if m.ToolsFile == "" {
		return
	}
	b, err := c.Set.GitHub.ReadFile(ctx, repo, m.ToolsFile)
	if err != nil {
		if errors.Is(err, connectors.ErrNotFound) {
			l.Extra["mcp_tools_error"] = "mcp.tools_file " + m.ToolsFile + " does not exist in the repository"
		} else {
			c.Log.Warn("read tools file", "repo", repo, "error", err)
		}
		return
	}
	tools, err := mcptools.Parse(b)
	if err != nil {
		l.Extra["mcp_tools_error"] = "mcp.tools_file " + m.ToolsFile + ": " + err.Error()
		return
	}
	l.Extra["mcp_tools"] = tools
}

// agentData adds the agent checks to a collected GitHub listing: the files
// the repository ships for agents, the curated lists and Context7, and the
// usage snapshots (repositories referencing the project in agent
// configuration). Like the other enrichments it never fails the collection:
// a failure leaves the data out, shown as unavailable.
func (c *Collector) agentData(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, res *connectors.Result, log *slog.Logger) {
	if c.Set.Agent == nil || res.Listing == nil {
		return
	}
	l := res.Listing
	if l.Extra == nil {
		l.Extra = map[string]any{}
	}
	ds, err := c.Store.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		log.Warn("agent checks: list distributions", "error", err)
		return
	}
	in := agent.Input{Repo: p.RepoOwner + "/" + p.RepoName}
	needles := agent.Needles{Repo: in.Repo}
	for _, d := range ds {
		if !d.Enabled {
			continue
		}
		switch connectors.Registry(d.Registry) {
		case connectors.NPM:
			needles.NPM = append(needles.NPM, d.Identifier)
		case connectors.PyPI:
			needles.PyPI = append(needles.PyPI, d.Identifier)
		case connectors.GHCR:
			needles.Images = append(needles.Images, "ghcr.io/"+d.Identifier)
		case connectors.DockerHub:
			needles.Images = append(needles.Images, d.Identifier)
		default:
			if isMCPRegistry(d.Registry) {
				in.MCPListed = true
			}
		}
	}
	facts, ok, err := c.Set.Agent.Probe(ctx, in)
	if err != nil {
		log.Warn("agent checks failed", "error", err)
		return
	}
	if !ok {
		return
	}
	l.Extra["agent"] = facts
	needles.Skills, needles.Kinds = facts.SkillNames, facts.Kinds
	counts, notes, err := c.Set.Agent.Usage(ctx, needles)
	if err != nil {
		log.Warn("agent usage search failed", "error", err)
	}
	if len(counts) > 0 {
		res.Snapshots = append(res.Snapshots, agent.Snapshots(counts, c.Now().UTC())...)
	}
	for _, n := range notes {
		log.Info("agent usage", "note", strings.TrimSpace(n))
	}
}

// delisted announces a directory entry that used to be listed and is not
// found any more. A distribution that never was listed is not an alert: the
// maintainer may simply not have published yet.
func (c *Collector) delisted(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, log *slog.Logger) {
	if c.Notifier == nil || !isMCPRegistry(d.Registry) {
		return
	}
	ls, err := c.Store.LatestListings(ctx, sc, p.ID)
	if err != nil {
		log.Warn("delisting check failed", "error", err)
		return
	}
	for _, l := range ls {
		if l.DistributionID == d.ID {
			if err := c.Notifier.AnnounceDelisted(ctx, sc, p, d, l.FetchedAt); err != nil {
				log.Warn("announce delisting failed", "error", err)
			}
			return
		}
	}
}

// lookalikeInterval is how often the look-alike names of a package are
// looked up again: a registration is rare and each check costs up to 40
// requests.
const lookalikeInterval = 7 * 24 * time.Hour

// repoOwner returns the owner of a GitHub repository URL or "owner/name".
func repoOwner(u string) string {
	owner, _, err := github.ParseRepoURL(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(owner)
}

// lookalikes looks for packages with a name close to an npm or PyPI
// package of an MCP project (typosquatting candidates). The result is
// stored in the listing's security facts; the lookup is weekly, between
// two lookups the previous result is carried over. A package declaring the
// project's own owner is not a look-alike. A failed lookup of one name only
// leaves that name out; the check is skipped when the registry is
// unreachable.
func (c *Collector) lookalikes(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, res *connectors.Result, log *slog.Logger) {
	if c.Set.Agent == nil || res.Listing == nil {
		return
	}
	reg := connectors.Registry(d.Registry)
	if reg != connectors.NPM && reg != connectors.PyPI {
		return
	}
	ds, err := c.Store.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		return
	}
	mcp := false
	for _, x := range ds {
		mcp = mcp || x.Enabled && isMCPRegistry(x.Registry)
	}
	if !mcp {
		return
	}
	if res.Listing.Security == nil {
		res.Listing.Security = &connectors.Security{}
	}
	sec := res.Listing.Security
	// Carry the previous result over until the next lookup is due.
	if ls, err := c.Store.LatestListings(ctx, sc, p.ID); err == nil {
		for _, l := range ls {
			if l.DistributionID != d.ID {
				continue
			}
			var prev connectors.Listing
			if json.Unmarshal(l.Data, &prev) == nil && prev.Security != nil && prev.Security.LookalikesCheckedAt != nil &&
				c.Now().Sub(*prev.Security.LookalikesCheckedAt) < lookalikeInterval {
				sec.Lookalikes, sec.LookalikesCheckedAt = prev.Security.Lookalikes, prev.Security.LookalikesCheckedAt
				return
			}
		}
	}
	repo := func(ctx context.Context, name string) (string, error) {
		if reg == connectors.NPM {
			return c.Set.NPM.Repository(ctx, name)
		}
		return c.Set.PyPI.Repository(ctx, name)
	}
	own := strings.ToLower(p.RepoOwner)
	found := []connectors.Lookalike{}
	for _, cand := range lookalike.Candidates(reg, d.Identifier) {
		u, err := repo(ctx, cand)
		switch {
		case errors.Is(err, connectors.ErrNotFound):
			continue
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			log.Warn("lookalike lookup failed", "registry", d.Registry, "error", err)
			continue
		}
		if o := repoOwner(u); o != "" && o == own {
			continue // the project's own package under another name
		}
		found = append(found, connectors.Lookalike{Name: cand, Repository: u})
	}
	now := c.Now().UTC()
	sec.Lookalikes, sec.LookalikesCheckedAt = found, &now
}
