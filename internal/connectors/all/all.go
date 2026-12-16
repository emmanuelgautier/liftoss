// SPDX-License-Identifier: AGPL-3.0-only

// Package all wires every connector to one shared outbound client whose
// allowlist is exactly the hosts those connectors need.
package all

import (
	"log/slog"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/agent"
	"github.com/emmanuelgautier/liftoss/internal/connectors/chocolatey"
	"github.com/emmanuelgautier/liftoss/internal/connectors/crates"
	"github.com/emmanuelgautier/liftoss/internal/connectors/dockerhub"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ghcr"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/connectors/gomod"
	"github.com/emmanuelgautier/liftoss/internal/connectors/homebrew"
	"github.com/emmanuelgautier/liftoss/internal/connectors/mcp"
	"github.com/emmanuelgautier/liftoss/internal/connectors/npm"
	"github.com/emmanuelgautier/liftoss/internal/connectors/nuget"
	"github.com/emmanuelgautier/liftoss/internal/connectors/osv"
	"github.com/emmanuelgautier/liftoss/internal/connectors/pypi"
	"github.com/emmanuelgautier/liftoss/internal/connectors/scoop"
	"github.com/emmanuelgautier/liftoss/internal/connectors/scorecard"
	"github.com/emmanuelgautier/liftoss/internal/connectors/smithery"
	"github.com/emmanuelgautier/liftoss/internal/connectors/snapcraft"
	"github.com/emmanuelgautier/liftoss/internal/connectors/winget"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// Set holds one client per registry.
type Set struct {
	HTTP       *httpx.Client
	GitHub     *github.Client
	NPM        *npm.Client
	PyPI       *pypi.Client
	DockerHub  *dockerhub.Client
	Go         *gomod.Client
	GHCR       *ghcr.Client
	Homebrew   *homebrew.Client
	Crates     *crates.Client
	Snapcraft  *snapcraft.Client
	Chocolatey *chocolatey.Client
	NuGet      *nuget.Client
	Winget     *winget.Client
	Scoop      *scoop.Client
	MCP        *mcp.Client
	GitHubMCP  *mcp.Client
	Smithery   *smithery.Client
	// Ecosystems is nil when collectors.ecosystems.enabled is false.
	Ecosystems *ecosystems.Client
	// OSV and Scorecard feed the security rules; nil when disabled.
	OSV       *osv.Client
	Scorecard *scorecard.Client
	// Agent checks AI-agent channels; nil when collectors.agent.enabled is
	// false.
	Agent *agent.Client
}

// New builds the shared client and the connectors.
func New(cfg config.CollectorsConfig, log *slog.Logger) *Set {
	hosts := append([]string{}, github.Hosts(cfg.GitHub.APIURL)...)
	hosts = append(hosts, npm.Hosts()...)
	hosts = append(hosts, pypi.Hosts()...)
	hosts = append(hosts, dockerhub.Hosts()...)
	hosts = append(hosts, gomod.Hosts()...)
	hosts = append(hosts, ghcr.Hosts()...)
	hosts = append(hosts, homebrew.Hosts()...)
	hosts = append(hosts, crates.Hosts()...)
	hosts = append(hosts, snapcraft.Hosts()...)
	hosts = append(hosts, chocolatey.Hosts()...)
	hosts = append(hosts, nuget.Hosts()...)
	hosts = append(hosts, mcp.Hosts()...)
	hosts = append(hosts, smithery.Hosts()...)
	if cfg.Ecosystems.Enabled {
		hosts = append(hosts, ecosystems.Hosts(cfg.Ecosystems.PackagesURL)...)
	}
	if cfg.OSV.Enabled {
		hosts = append(hosts, osv.Hosts()...)
	}
	if cfg.Scorecard.Enabled {
		hosts = append(hosts, scorecard.Hosts()...)
	}
	if cfg.Agent.Enabled {
		hosts = append(hosts, agent.Hosts("")...)
	}
	hosts = append(hosts, cfg.ExtraAllowedHosts...)

	c := httpx.New(httpx.Options{
		UserAgent: cfg.UserAgent, Timeout: cfg.Timeout, MaxBodyBytes: cfg.MaxResponseBytes, MaxRetries: cfg.MaxRetries,
		AllowedHosts: hosts, AllowPrivateIPs: cfg.AllowPrivateIPs, Logger: log,
	})
	// Per-host limits, below each service's documented or observed limits
	// (docs/connectors/*.md).
	for _, h := range github.Hosts(cfg.GitHub.APIURL) {
		c.SetHostLimit(h, 1, 10)
	}
	c.SetHostLimit("registry.npmjs.org", 5, 10)
	c.SetHostLimit("api.npmjs.org", 2, 5)
	c.SetHostLimit("pypi.org", 5, 10)
	c.SetHostLimit("pypistats.org", 0.5, 2) // documented: be gentle, data changes daily
	c.SetHostLimit("hub.docker.com", 180.0/3600, 10)
	c.SetHostLimit("registry-1.docker.io", 1, 3)
	c.SetHostLimit("auth.docker.io", 1, 3)
	c.SetHostLimit("production.cloudfront.docker.com", 1, 3)
	c.SetHostLimit("production.cloudflare.docker.com", 1, 3)
	c.SetHostLimit("api.osv.dev", 5, 10)
	c.SetHostLimit("api.scorecard.dev", 2, 5)
	c.SetHostLimit("proxy.golang.org", 5, 10)
	c.SetHostLimit("ghcr.io", 2, 10)
	c.SetHostLimit("pkg-containers.githubusercontent.com", 2, 10)
	c.SetHostLimit("formulae.brew.sh", 2, 5)
	c.SetHostLimit("crates.io", 1, 1) // crates.io crawler policy: at most 1 request per second
	c.SetHostLimit("api.snapcraft.io", 2, 5)
	c.SetHostLimit("dashboard.snapcraft.io", 1, 3)
	c.SetHostLimit("community.chocolatey.org", 1, 3)
	c.SetHostLimit("azuresearch-usnc.nuget.org", 2, 5)
	c.SetHostLimit("api.nuget.org", 5, 10)
	c.SetHostLimit("registry.modelcontextprotocol.io", 2, 5)
	c.SetHostLimit("api.mcp.github.com", 2, 5)
	c.SetHostLimit("registry.smithery.ai", 1, 3)
	c.SetHostLimit("context7.com", 1, 3)

	gh := github.New(c, cfg.GitHub.APIURL, cfg.GitHub.Token)
	s := &Set{
		HTTP:       c,
		GitHub:     gh,
		GHCR:       ghcr.New(c, ""),
		Homebrew:   homebrew.New(c, "", gh),
		Crates:     crates.New(c, ""),
		Snapcraft:  snapcraft.New(c, ""),
		Chocolatey: chocolatey.New(c, ""),
		NuGet:      nuget.New(c, ""),
		Winget:     winget.New(gh),
		Scoop:      scoop.New(gh),
		MCP:        mcp.New(c, ""),
		GitHubMCP:  mcp.NewGitHub(c, ""),
		Smithery:   smithery.New(c, ""),
		NPM:        npm.New(c, "", ""),
		PyPI:       pypi.New(c, "", "", cfg.PyPIStats.IncludeMirrors),
		DockerHub:  dockerhub.New(c, ""),
		Go:         gomod.New(c, ""),
	}
	if cfg.Ecosystems.Enabled {
		for _, h := range ecosystems.Hosts(cfg.Ecosystems.PackagesURL) {
			c.SetHostLimit(h, cfg.Ecosystems.RequestsPerHour/3600, 5)
		}
		s.Ecosystems = ecosystems.New(c, cfg.Ecosystems.PackagesURL)
	}
	if cfg.OSV.Enabled {
		s.OSV = osv.New(c, "")
	}
	if cfg.Scorecard.Enabled {
		s.Scorecard = scorecard.New(c, "")
	}
	if cfg.Agent.Enabled {
		s.Agent = agent.New(gh, c, agent.Config{Lists: agentLists(cfg.Agent.ExtraLists), Usage: cfg.Agent.UsageSearch})
	}
	return s
}

// Get returns the connector of a registry, or nil (also when that client
// is not set, so callers never get a nil pointer inside an interface).
func (s *Set) Get(r connectors.Registry) connectors.Connector {
	pick := func(c connectors.Connector, isNil bool) connectors.Connector {
		if isNil {
			return nil
		}
		return c
	}
	switch r {
	case connectors.GitHub:
		return pick(s.GitHub, s.GitHub == nil)
	case connectors.NPM:
		return pick(s.NPM, s.NPM == nil)
	case connectors.PyPI:
		return pick(s.PyPI, s.PyPI == nil)
	case connectors.DockerHub:
		return pick(s.DockerHub, s.DockerHub == nil)
	case connectors.Go:
		return pick(s.Go, s.Go == nil)
	case connectors.GHCR:
		return pick(s.GHCR, s.GHCR == nil)
	case connectors.Homebrew:
		return pick(s.Homebrew, s.Homebrew == nil)
	case connectors.Crates:
		return pick(s.Crates, s.Crates == nil)
	case connectors.Snapcraft:
		return pick(s.Snapcraft, s.Snapcraft == nil)
	case connectors.Chocolatey:
		return pick(s.Chocolatey, s.Chocolatey == nil)
	case connectors.NuGet:
		return pick(s.NuGet, s.NuGet == nil)
	case connectors.Winget:
		return pick(s.Winget, s.Winget == nil)
	case connectors.Scoop:
		return pick(s.Scoop, s.Scoop == nil)
	case connectors.MCP:
		return pick(s.MCP, s.MCP == nil)
	case connectors.GitHubMCP:
		return pick(s.GitHubMCP, s.GitHubMCP == nil)
	case connectors.Smithery:
		return pick(s.Smithery, s.Smithery == nil)
	}
	return nil
}

// agentLists are the built-in curated lists plus the operator's.
func agentLists(extra []string) []agent.List {
	lists := agent.DefaultLists()
	for _, e := range extra {
		l, err := config.ParseAgentList(e) // validated at startup
		if err != nil {
			continue
		}
		lists = append(lists, agent.List{Name: l.Repo, Repo: l.Repo, Path: l.Path, Kinds: l.Kinds})
	}
	return lists
}
