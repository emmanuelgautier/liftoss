// SPDX-License-Identifier: AGPL-3.0-only

// Package metric names the metrics liftoss collects, so connectors, storage,
// the API, badges and the MCP server agree on them.
package metric

// Snapshot metrics (point-in-time values; cumulative counters stay
// cumulative).
const (
	Stars            = "stars"
	Forks            = "forks"
	Watchers         = "watchers"
	OpenIssues       = "open_issues"
	DownloadsTotal   = "downloads_total" // cumulative: Docker pulls, GitHub release asset downloads
	Versions         = "versions"
	DependentPkgs    = "dependent_packages"
	DependentRepos   = "dependent_repos"
	Maintainers      = "maintainers"
	Downloads30dHint = "downloads_last_month" // source-reported rolling total (pypistats recent)
	// Source-reported rolling install counts (Homebrew analytics). They
	// are windows, not running totals: no daily values are derived.
	Installs30d  = "installs_30d"
	Installs90d  = "installs_90d"
	Installs365d = "installs_365d"
	// Uses is a directory's own usage counter (Smithery's use count): a
	// running total of how often the listed server was used there, not
	// downloads. No daily values are derived and it is never added to the
	// download totals.
	Uses = "uses_total"
)

// Agent usage in repositories (GitHub code search): how many repositories
// reference the project in the configuration files AI agents read. They are
// estimates (code search is incomplete and capped), never exact counts.
const (
	// AgentConfigRepos counts repositories whose MCP client configuration
	// (.mcp.json, .cursor/mcp.json, claude_desktop_config.json…) starts the
	// project's server.
	AgentConfigRepos = "agent_config_repos"
	// AgentSkillRepos counts repositories holding a copy of the project's
	// skill under .claude/skills/.
	AgentSkillRepos = "agent_skill_repos"
	// AgentMarketplaceRepos counts plugin marketplaces (marketplace.json)
	// that point to the project's repository.
	AgentMarketplaceRepos = "agent_marketplace_repos"
	// AgentInstructionRepos counts repositories whose agent instructions
	// (AGENTS.md, CLAUDE.md, .cursorrules) mention the project.
	AgentInstructionRepos = "agent_instruction_repos"
)

// AgentUsage lists the agent usage metrics in display order.
var AgentUsage = []string{AgentConfigRepos, AgentSkillRepos, AgentMarketplaceRepos, AgentInstructionRepos}

// Daily metrics.
const (
	Downloads      = "downloads"   // per day: native (npm, pypistats) or derived from DownloadsTotal
	StarsDelta     = "stars_delta" // per day, derived from Stars
	Views          = "views"       // GitHub traffic, owner only
	UniqueVisitors = "unique_visitors"
	Clones         = "clones"
	UniqueCloners  = "unique_cloners"
	// ActiveInstalls is the publisher-reported installed base (devices
	// with the package installed that day): Snap Store publisher metrics.
	ActiveInstalls = "active_installs"
)

// Derived maps a cumulative snapshot metric to the daily metric computed
// from its deltas.
var Derived = map[string]string{
	DownloadsTotal: Downloads,
	Stars:          StarsDelta,
}

// OwnerOnly reports whether a metric can only be collected with an owner's
// credential on a verified project, and so must never be published.
func OwnerOnly(m string) bool {
	switch m {
	case Views, UniqueVisitors, Clones, UniqueCloners, ActiveInstalls:
		return true
	}
	return false
}
