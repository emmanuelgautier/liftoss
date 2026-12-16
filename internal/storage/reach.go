// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Limits on what a maintainer can store for a checklist item.
const (
	maxReachKey  = 200
	maxReachNote = 500
)

// ReachState is a maintainer's decision about one item of a project's
// reach checklist: done by hand, or not applicable.
type ReachState struct {
	ItemKey   string    `json:"item_key"`
	Status    string    `json:"status"`
	Note      string    `json:"note"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListReachState lists the decisions recorded for a project.
func (s *Store) ListReachState(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) ([]ReachState, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT item_key, status, note, updated_at FROM reach_state
		WHERE workspace_id = $1 AND project_id = $2 ORDER BY item_key`, sc.workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ReachState, error) {
		var st ReachState
		err := r.Scan(&st.ItemKey, &st.Status, &st.Note, &st.UpdatedAt)
		return st, err
	})
}

// SetReachState records that an item is done or not applicable, replacing
// any earlier decision. Maintainers and owners.
func (s *Store) SetReachState(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, key, status, note string) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	if (status != "done" && status != "dismissed") || key == "" || len(key) > maxReachKey || len(note) > maxReachNote {
		return ErrInvalid
	}
	// The update applies only inside the caller's workspace: a conflicting
	// row of another workspace is left alone and counts as "not found".
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO reach_state (workspace_id, project_id, item_key, status, note, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project_id, item_key) DO UPDATE
		SET status = EXCLUDED.status, note = EXCLUDED.note, updated_by = EXCLUDED.updated_by, updated_at = now()
		WHERE reach_state.workspace_id = EXCLUDED.workspace_id`,
		sc.workspaceID, projectID, key, status, note, sc.actor)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "reach."+status, "reach_item", key, map[string]any{"project_id": projectID.String()})
}

// ClearReachState forgets the decision about an item, so it is open again.
// Maintainers and owners.
func (s *Store) ClearReachState(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, key string) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM reach_state WHERE workspace_id = $1 AND project_id = $2 AND item_key = $3`,
		sc.workspaceID, projectID, key)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "reach.reopened", "reach_item", key, map[string]any{"project_id": projectID.String()})
}
