// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// ReachFor fetches what the checklist reads for one project and builds it.
// The API and the MCP server both call it, so they always agree. It takes a
// Store and a WorkspaceScope, never a ProjectView: findings and checklist
// state must not be reachable from the public server.
func ReachFor(ctx context.Context, s *storage.Store, sc storage.WorkspaceScope, p storage.Project) (Reach, error) {
	ds, err := s.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		return Reach{}, err
	}
	ls, err := s.LatestListings(ctx, sc, p.ID)
	if err != nil {
		return Reach{}, err
	}
	fs, err := s.ListFindings(ctx, sc, p.ID, "lint", "")
	if err != nil {
		return Reach{}, err
	}
	state, err := s.ListReachState(ctx, sc, p.ID)
	if err != nil {
		return Reach{}, err
	}
	cov, err := BuildCoverage(ctx, s.ProjectView(sc, p.ID))
	if err != nil {
		return Reach{}, err
	}
	in, _ := lint.FromStored(p.RepoOwner+"/"+p.RepoName, ds, ls)
	ri := ReachInput{
		Findings: fs, Distributions: ds, Coverage: cov, Checklist: lint.BuildKit(in).Checklist, State: state, Now: time.Now(),
	}
	if in.Reach != nil {
		ri.Types, ri.Skip = in.Reach.Types, in.Reach.Skip
	}
	return BuildReach(ri), nil
}
