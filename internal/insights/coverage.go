// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Kinds of artifact a project is inferred to ship, from what is tracked.
const (
	KindBinary    = "binary"     // installable program: release binaries or a system package manager
	KindContainer = "container"  // container image
	KindMCPServer = "mcp-server" // listed in an MCP registry or directory
)

// Gap priorities.
const (
	PriorityRecommended = "recommended"
	PriorityOptional    = "optional"
)

// Gap is a channel the project is not tracked on and probably should be.
type Gap struct {
	Registry string `json:"registry"`
	Priority string `json:"priority"`
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
}

// Coverage says where a project is distributed and where it is not. The
// kinds are inferred from the channels tracked, never declared: the
// evidence behind each one is listed, so a wrong inference is visible.
type Coverage struct {
	Kinds    []string `json:"kinds"`
	Evidence []string `json:"evidence"`
	Present  []string `json:"present"`
	Gaps     []Gap    `json:"gaps"`
	Note     string   `json:"note"`
}

// binaryChannels are the channels that mean "people install a program":
// the gap analysis suggests the ones a project is missing.
var binaryChannels = []struct {
	registry connectors.Registry
	priority string
	why      string
}{
	{connectors.Homebrew, PriorityRecommended, "the default way to install a CLI on macOS and Linux"},
	{connectors.Winget, PriorityRecommended, "built into Windows 10 and 11"},
	{connectors.Scoop, PriorityOptional, "popular with developers on Windows"},
	{connectors.Chocolatey, PriorityOptional, "widely used on Windows, especially in CI"},
	{connectors.Snapcraft, PriorityOptional, "reaches Linux desktops and servers with snapd"},
}

// mcpChannels are the directories an MCP server is expected to be in.
var mcpChannels = []struct {
	registry connectors.Registry
	priority string
	why      string
}{
	{connectors.MCP, PriorityRecommended, "the official registry other directories and clients read from"},
	{connectors.GitHubMCP, PriorityOptional, "where GitHub Copilot and VS Code find servers (it follows the official registry)"},
	{connectors.Smithery, PriorityOptional, "a directory with hosted servers and use counts"},
}

// BuildCoverage computes the distribution gap analysis.
func BuildCoverage(ctx context.Context, v storage.ProjectView) (Coverage, error) {
	dists, err := v.Distributions(ctx)
	if err != nil {
		return Coverage{}, err
	}
	snaps, err := v.LatestSnapshots(ctx)
	if err != nil {
		return Coverage{}, err
	}
	return coverageOf(dists, snaps), nil
}

func coverageOf(dists []storage.Distribution, snaps map[uuid.UUID][]storage.Snapshot) Coverage {
	out := Coverage{Kinds: []string{}, Evidence: []string{}, Present: []string{}, Gaps: []Gap{}}
	has := map[connectors.Registry]bool{}
	var releaseDownloads bool
	for _, d := range dists {
		if !d.Enabled {
			continue
		}
		r := connectors.Registry(d.Registry)
		if !has[r] {
			out.Present = append(out.Present, d.Registry)
		}
		has[r] = true
		if r == connectors.GitHub {
			for _, s := range snaps[d.ID] {
				if s.Metric == metric.DownloadsTotal && s.Value > 0 {
					releaseDownloads = true
				}
			}
		}
	}

	binary := releaseDownloads
	if releaseDownloads {
		out.Evidence = append(out.Evidence, "GitHub releases have downloadable assets")
	}
	for _, c := range binaryChannels {
		if has[c.registry] {
			binary = true
			out.Evidence = append(out.Evidence, "tracked on "+string(c.registry))
		}
	}
	if binary {
		out.Kinds = append(out.Kinds, KindBinary)
		for _, c := range binaryChannels {
			if !has[c.registry] {
				out.Gaps = append(out.Gaps, Gap{Registry: string(c.registry), Priority: c.priority, Kind: KindBinary,
					Reason: "this looks like an installable program, and " + string(c.registry) + " is " + c.why})
			}
		}
	}

	switch {
	case has[connectors.DockerHub] && !has[connectors.GHCR]:
		out.Kinds = append(out.Kinds, KindContainer)
		out.Evidence = append(out.Evidence, "tracked on dockerhub")
		out.Gaps = append(out.Gaps, Gap{Registry: string(connectors.GHCR), Priority: PriorityOptional, Kind: KindContainer,
			Reason: "the image is on Docker Hub only; ghcr.io has no pull rate limit for public images and sits next to the source"})
	case has[connectors.GHCR] && !has[connectors.DockerHub]:
		out.Kinds = append(out.Kinds, KindContainer)
		out.Evidence = append(out.Evidence, "tracked on ghcr")
		out.Gaps = append(out.Gaps, Gap{Registry: string(connectors.DockerHub), Priority: PriorityOptional, Kind: KindContainer,
			Reason: "the image is on ghcr.io only; Docker Hub is where most people search for images"})
	case has[connectors.DockerHub] && has[connectors.GHCR]:
		out.Kinds = append(out.Kinds, KindContainer)
		out.Evidence = append(out.Evidence, "tracked on dockerhub and ghcr")
	}

	if has[connectors.MCP] || has[connectors.GitHubMCP] || has[connectors.Smithery] {
		out.Kinds = append(out.Kinds, KindMCPServer)
		for _, r := range []connectors.Registry{connectors.MCP, connectors.GitHubMCP, connectors.Smithery} {
			if has[r] {
				out.Evidence = append(out.Evidence, "tracked on "+string(r))
			}
		}
		for _, c := range mcpChannels {
			if !has[c.registry] {
				out.Gaps = append(out.Gaps, Gap{Registry: string(c.registry), Priority: c.priority, Kind: KindMCPServer,
					Reason: "this is an MCP server, and " + string(c.registry) + " is " + c.why})
			}
		}
	}

	switch {
	case len(out.Kinds) == 0:
		out.Note = "no gap can be inferred: nothing tracked says whether this is a program, a container or a library"
	case len(out.Gaps) == 0:
		out.Note = "no gap found for what this project appears to ship"
	default:
		out.Note = "inferred from the channels tracked; ignore a suggestion that does not apply to this project"
	}
	return out
}
