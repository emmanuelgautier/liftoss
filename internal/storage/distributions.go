// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Distribution is one channel a project ships through.
type Distribution struct {
	ID              uuid.UUID  `json:"id"`
	ProjectID       uuid.UUID  `json:"project_id"`
	Registry        string     `json:"registry"`
	Identifier      string     `json:"identifier"`
	DiscoveredFrom  string     `json:"discovered_from"`
	Confidence      float32    `json:"confidence"`
	Enabled         bool       `json:"enabled"`
	CredentialID    *uuid.UUID `json:"credential_id"`
	NextCollectAt   time.Time  `json:"next_collect_at"`
	LastCollectedAt *time.Time `json:"last_collected_at"`
	LastError       string     `json:"last_error"`
	BackfilledAt    *time.Time `json:"backfilled_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

// DistributionPatch holds the fields an update may change; nil means unchanged.
type DistributionPatch struct {
	Enabled *bool
	// CredentialID sets the credential; ClearCredential removes it.
	CredentialID    *uuid.UUID
	ClearCredential bool
}

const distributionColumns = `id, project_id, registry, identifier, discovered_from, confidence, enabled, credential_id,
	next_collect_at, last_collected_at, last_error, backfilled_at, created_at`

func scanDistribution(r pgx.Row) (Distribution, error) {
	var d Distribution
	err := r.Scan(&d.ID, &d.ProjectID, &d.Registry, &d.Identifier, &d.DiscoveredFrom, &d.Confidence, &d.Enabled,
		&d.CredentialID, &d.NextCollectAt, &d.LastCollectedAt, &d.LastError, &d.BackfilledAt, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Distribution{}, ErrNotFound
	}
	return d, err
}

// ListDistributions lists a project's distributions.
func (s *Store) ListDistributions(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) ([]Distribution, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+distributionColumns+` FROM distributions
		WHERE workspace_id = $1 AND project_id = $2 ORDER BY registry, identifier`, sc.workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Distribution, error) { return scanDistribution(r) })
}

// GetDistribution finds one distribution.
func (s *Store) GetDistribution(ctx context.Context, sc WorkspaceScope, id uuid.UUID) (Distribution, error) {
	if err := sc.valid(); err != nil {
		return Distribution{}, err
	}
	return scanDistribution(s.pool.QueryRow(ctx, `SELECT `+distributionColumns+` FROM distributions
		WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id))
}

// CreateDistribution adds a distribution to a project. Maintainers and owners.
func (s *Store) CreateDistribution(ctx context.Context, sc WorkspaceScope, d Distribution) (Distribution, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return Distribution{}, err
	}
	if d.DiscoveredFrom == "" {
		d.DiscoveredFrom = "manual"
	}
	if d.Confidence == 0 {
		d.Confidence = 1
	}
	out, err := scanDistribution(s.pool.QueryRow(ctx, `
		INSERT INTO distributions (workspace_id, project_id, registry, identifier, discovered_from, confidence, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+distributionColumns,
		sc.workspaceID, d.ProjectID, d.Registry, d.Identifier, d.DiscoveredFrom, d.Confidence, d.Enabled))
	if err != nil {
		return Distribution{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "distribution.create", "distribution", out.ID.String(),
		map[string]any{"registry": out.Registry, "identifier": out.Identifier})
}

// UpdateDistribution applies a patch. Attaching a credential is owner only.
func (s *Store) UpdateDistribution(ctx context.Context, sc WorkspaceScope, id uuid.UUID, p DistributionPatch) (Distribution, error) {
	need := role.Maintainer
	if p.CredentialID != nil || p.ClearCredential {
		need = role.Owner
	}
	if err := sc.Require(need); err != nil {
		return Distribution{}, err
	}
	out, err := scanDistribution(s.pool.QueryRow(ctx, `
		UPDATE distributions SET
			enabled = coalesce($3, enabled),
			credential_id = CASE WHEN $5 THEN NULL ELSE coalesce($4, credential_id) END,
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING `+distributionColumns, sc.workspaceID, id, p.Enabled, p.CredentialID, p.ClearCredential))
	if err != nil {
		return Distribution{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "distribution.update", "distribution", id.String(), nil)
}

// DeleteDistribution removes a distribution and its data. The GitHub
// distribution that anchors a project cannot be removed (disable it instead).
func (s *Store) DeleteDistribution(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM distributions WHERE workspace_id = $1 AND id = $2 AND discovered_from <> 'project'`,
		sc.workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "distribution.delete", "distribution", id.String(), nil)
}

// MarkCollected records the outcome of a collection and schedules the next.
func (s *Store) MarkCollected(ctx context.Context, sc WorkspaceScope, id uuid.UUID, next time.Time, lastErr string) error {
	if err := sc.valid(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE distributions SET next_collect_at = $3, last_error = $4,
			last_collected_at = CASE WHEN $4 = '' THEN now() ELSE last_collected_at END
		WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id, next, truncate(lastErr, 500))
	return err
}

// MarkBackfilled records that history was backfilled.
func (s *Store) MarkBackfilled(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.valid(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE distributions SET backfilled_at = now() WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id)
	return err
}

// RequestCollection makes a distribution due now.
func (s *Store) RequestCollection(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE distributions SET next_collect_at = now() WHERE workspace_id = $1 AND project_id = $2 AND enabled`,
		sc.workspaceID, projectID)
	return err
}

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
