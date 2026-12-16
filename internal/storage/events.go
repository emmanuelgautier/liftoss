// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Event is a timeline marker.
type Event struct {
	ID             int64      `json:"id"`
	ProjectID      uuid.UUID  `json:"project_id"`
	DistributionID *uuid.UUID `json:"distribution_id"`
	Kind           string     `json:"kind"`
	OccurredAt     time.Time  `json:"occurred_at"`
	Title          string     `json:"title"`
	Version        string     `json:"version"`
	URL            string     `json:"url"`
	CreatedBy      string     `json:"created_by"`
}

// Event kinds.
const (
	EventRelease    = "release"
	EventAnnotation = "annotation"
)

const eventColumns = `id, project_id, distribution_id, kind, occurred_at, title, version, url, created_by`

func scanEvent(r pgx.Row) (Event, error) {
	var e Event
	err := r.Scan(&e.ID, &e.ProjectID, &e.DistributionID, &e.Kind, &e.OccurredAt, &e.Title, &e.Version, &e.URL, &e.CreatedBy)
	return e, err
}

// UpsertReleases records release markers found by a collector (idempotent).
func (s *Store) UpsertReleases(ctx context.Context, sc WorkspaceScope, projectID, distributionID uuid.UUID, registry string, releases []Event) error {
	if err := sc.valid(); err != nil {
		return err
	}
	if len(releases) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, e := range releases {
		batch.Queue(`
			INSERT INTO events (workspace_id, project_id, distribution_id, kind, occurred_at, title, version, url, created_by, dedupe_key)
			VALUES ($1, $2, $3, 'release', $4, $5, $6, $7, 'collector', $8)
			ON CONFLICT (project_id, dedupe_key) DO UPDATE SET occurred_at = EXCLUDED.occurred_at, title = EXCLUDED.title, url = EXCLUDED.url`,
			sc.workspaceID, projectID, distributionID, e.OccurredAt, truncate(e.Title, 300), e.Version, e.URL,
			"release:"+registry+":"+distributionID.String()+":"+e.Version)
	}
	return mapErr(s.pool.SendBatch(ctx, batch).Close())
}

// CreateAnnotation adds a manual event. Maintainers and owners.
func (s *Store) CreateAnnotation(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, occurredAt time.Time, title, url string) (Event, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return Event{}, err
	}
	e, err := scanEvent(s.pool.QueryRow(ctx, `
		INSERT INTO events (workspace_id, project_id, kind, occurred_at, title, url, created_by, dedupe_key)
		VALUES ($1, $2, 'annotation', $3, $4, $5, $6, 'annotation:' || gen_random_uuid())
		RETURNING `+eventColumns, sc.workspaceID, projectID, occurredAt, title, url, sc.actor))
	return e, mapErr(err)
}

// DeleteAnnotation removes a manual event (release markers cannot be deleted).
func (s *Store) DeleteAnnotation(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, id int64) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM events WHERE workspace_id = $1 AND project_id = $2 AND id = $3 AND kind = 'annotation'`,
		sc.workspaceID, projectID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListEvents lists a project's events between from and to.
func (s *Store) ListEvents(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, from, to time.Time) ([]Event, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+eventColumns+` FROM events
		WHERE workspace_id = $1 AND project_id = $2 AND occurred_at BETWEEN $3 AND $4
		ORDER BY occurred_at`, sc.workspaceID, projectID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) { return scanEvent(r) })
}
