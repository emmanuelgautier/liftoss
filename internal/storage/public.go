// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emmanuelgautier/liftoss/internal/metric"
)

// PublicStore is the public server's entire read path. Every method takes a
// PublicScope, which only ResolvePublicProject hands out, and only for a
// project whose visibility is 'public' in an active workspace.
type PublicStore struct{ pool *pgxpool.Pool }

// NewPublicStore wraps a pool.
func NewPublicStore(pool *pgxpool.Pool) *PublicStore { return &PublicStore{pool: pool} }

// Ping checks the database connection.
func (p *PublicStore) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

// ResolvePublicProject finds a public project by workspace and project slug.
// A private or missing project is ErrNotFound: the public server never
// distinguishes the two.
func (p *PublicStore) ResolvePublicProject(ctx context.Context, workspaceSlug, projectSlug string) (PublicScope, Project, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT p.workspace_id, `+prefixed("p", projectColumns)+`
		FROM projects p JOIN workspaces w ON w.id = p.workspace_id
		WHERE w.slug = $1 AND p.slug = $2 AND p.visibility = 'public' AND w.status = 'active'`, workspaceSlug, projectSlug)
	var wid uuid.UUID
	var pr Project
	err := row.Scan(&wid, &pr.ID, &pr.Slug, &pr.Name, &pr.Description, &pr.RepoURL, &pr.RepoOwner, &pr.RepoName, &pr.Visibility,
		&pr.VerificationToken, &pr.VerificationMethod, &pr.VerificationDomain, &pr.OwnershipVerifiedAt, &pr.TelemetryEnabled,
		&pr.TelemetryID, &pr.CreatedAt, &pr.UpdatedAt)
	if err == pgx.ErrNoRows {
		return PublicScope{}, Project{}, ErrNotFound
	}
	if err != nil {
		return PublicScope{}, Project{}, err
	}
	pr.VerificationToken = ""
	return PublicScope{workspaceID: wid, projectID: pr.ID}, pr, nil
}

// Distributions lists the public project's enabled distributions.
func (p *PublicStore) Distributions(ctx context.Context, ps PublicScope) ([]Distribution, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+distributionColumns+` FROM distributions
		WHERE workspace_id = $1 AND project_id = $2 AND enabled ORDER BY registry, identifier`, ps.workspaceID, ps.projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Distribution, error) { return scanDistribution(r) })
}

// LatestSnapshots is Store.LatestSnapshots for a public project. Owner-only
// metrics (GitHub traffic) are left out.
func (p *PublicStore) LatestSnapshots(ctx context.Context, ps PublicScope) (map[uuid.UUID][]Snapshot, error) {
	all, err := latestSnapshots(ctx, p.pool, ps.workspaceID, ps.projectID)
	if err != nil {
		return nil, err
	}
	for id, snaps := range all {
		kept := snaps[:0]
		for _, s := range snaps {
			if !OwnerOnlyMetric(s.Metric) {
				kept = append(kept, s)
			}
		}
		all[id] = kept
	}
	return all, nil
}

// DailyTotals is Store.DailyTotals for a public project.
func (p *PublicStore) DailyTotals(ctx context.Context, ps PublicScope, metric string) (map[uuid.UUID]DailyTotal, error) {
	if OwnerOnlyMetric(metric) {
		return map[uuid.UUID]DailyTotal{}, nil
	}
	return dailyTotals(ctx, p.pool, ps.workspaceID, ps.projectID, metric)
}

// DailySeries is Store.DailySeries for a public project.
func (p *PublicStore) DailySeries(ctx context.Context, ps PublicScope, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error) {
	if OwnerOnlyMetric(metric) {
		return map[uuid.UUID][]DailyPoint{}, nil
	}
	return dailySeries(ctx, p.pool, ps.workspaceID, ps.projectID, metric, from, to)
}

// LatestListings is Store.LatestListings for a public project.
func (p *PublicStore) LatestListings(ctx context.Context, ps PublicScope) ([]Listing, error) {
	return latestListings(ctx, p.pool, ps.workspaceID, ps.projectID)
}

// OwnerOnlyMetric reports whether a metric must never be published.
func OwnerOnlyMetric(m string) bool { return metric.OwnerOnly(m) }

func prefixed(alias, cols string) string {
	out := ""
	for i, c := range splitCols(cols) {
		if i > 0 {
			out += ", "
		}
		out += alias + "." + c
	}
	return out
}

func splitCols(cols string) []string {
	var out []string
	cur := ""
	for _, r := range cols {
		switch r {
		case ',':
			out = append(out, cur)
			cur = ""
		case ' ', '\n', '\t':
		default:
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
