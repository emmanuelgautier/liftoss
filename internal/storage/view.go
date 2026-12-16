// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ProjectView reads one project's collected data. The API (WorkspaceScope)
// and the public server (PublicScope) both implement it, so dashboards,
// badges and MCP tools share the same computations (internal/insights)
// without the public side ever holding a WorkspaceScope.
type ProjectView interface {
	Distributions(ctx context.Context) ([]Distribution, error)
	LatestSnapshots(ctx context.Context) (map[uuid.UUID][]Snapshot, error)
	DailyTotals(ctx context.Context, metric string) (map[uuid.UUID]DailyTotal, error)
	DailySeries(ctx context.Context, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error)
	LatestListings(ctx context.Context) ([]Listing, error)
	// IncludesOwnerOnly reports whether owner-only metrics may be shown.
	IncludesOwnerOnly() bool
}

// ProjectView returns a workspace-scoped view of a project.
func (s *Store) ProjectView(sc WorkspaceScope, projectID uuid.UUID) ProjectView {
	return scopedView{s: s, sc: sc, id: projectID}
}

type scopedView struct {
	s  *Store
	sc WorkspaceScope
	id uuid.UUID
}

func (v scopedView) Distributions(ctx context.Context) ([]Distribution, error) {
	return v.s.ListDistributions(ctx, v.sc, v.id)
}

func (v scopedView) LatestSnapshots(ctx context.Context) (map[uuid.UUID][]Snapshot, error) {
	return v.s.LatestSnapshots(ctx, v.sc, v.id)
}

func (v scopedView) DailyTotals(ctx context.Context, metric string) (map[uuid.UUID]DailyTotal, error) {
	return v.s.DailyTotals(ctx, v.sc, v.id, metric)
}

func (v scopedView) DailySeries(ctx context.Context, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error) {
	return v.s.DailySeries(ctx, v.sc, v.id, metric, from, to)
}

func (v scopedView) LatestListings(ctx context.Context) ([]Listing, error) {
	return v.s.LatestListings(ctx, v.sc, v.id)
}

func (v scopedView) IncludesOwnerOnly() bool { return true }

// ProjectView returns the public view of a public project.
func (p *PublicStore) ProjectView(ps PublicScope) ProjectView { return publicView{p: p, ps: ps} }

type publicView struct {
	p  *PublicStore
	ps PublicScope
}

func (v publicView) Distributions(ctx context.Context) ([]Distribution, error) {
	return v.p.Distributions(ctx, v.ps)
}

func (v publicView) LatestSnapshots(ctx context.Context) (map[uuid.UUID][]Snapshot, error) {
	return v.p.LatestSnapshots(ctx, v.ps)
}

func (v publicView) DailyTotals(ctx context.Context, metric string) (map[uuid.UUID]DailyTotal, error) {
	return v.p.DailyTotals(ctx, v.ps, metric)
}

func (v publicView) DailySeries(ctx context.Context, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error) {
	return v.p.DailySeries(ctx, v.ps, metric, from, to)
}

func (v publicView) LatestListings(ctx context.Context) ([]Listing, error) {
	return v.p.LatestListings(ctx, v.ps)
}

func (v publicView) IncludesOwnerOnly() bool { return false }
