// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Finding is a lint or security finding.
type Finding struct {
	ID             int64           `json:"id"`
	ProjectID      uuid.UUID       `json:"project_id"`
	DistributionID *uuid.UUID      `json:"distribution_id"`
	Category       string          `json:"category"`
	Rule           string          `json:"rule"`
	Severity       string          `json:"severity"`
	Status         string          `json:"status"`
	Title          string          `json:"title"`
	Detail         json.RawMessage `json:"detail"`
	FirstSeenAt    time.Time       `json:"first_seen_at"`
	LastSeenAt     time.Time       `json:"last_seen_at"`
	ResolvedAt     *time.Time      `json:"resolved_at"`
}

// ListFindings lists a project's findings, optionally filtered by category
// and status ("" means any), most severe first.
func (s *Store) ListFindings(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, category, status string) ([]Finding, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, project_id, distribution_id, category, rule, severity, status, title, detail, first_seen_at, last_seen_at, resolved_at
		FROM findings
		WHERE workspace_id = $1 AND project_id = $2 AND ($3 = '' OR category = $3) AND ($4 = '' OR status = $4)
		ORDER BY array_position(ARRAY['critical','high','medium','low','info'], severity), last_seen_at DESC
		LIMIT 500`, sc.workspaceID, projectID, category, status)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Finding, error) {
		var f Finding
		err := r.Scan(&f.ID, &f.ProjectID, &f.DistributionID, &f.Category, &f.Rule, &f.Severity, &f.Status, &f.Title, &f.Detail,
			&f.FirstSeenAt, &f.LastSeenAt, &f.ResolvedAt)
		return f, err
	})
}

// FindingInput is a finding a check produced.
type FindingInput struct {
	DistributionID *uuid.UUID
	Rule           string
	Severity       string
	Title          string
	Detail         any
	Fingerprint    string
}

// SyncResult is what a SyncFindings run changed.
type SyncResult struct {
	// Opened are findings that are new, or reopened after being resolved.
	Opened []Finding
	// Resolved are findings that were open and that the run no longer
	// produced.
	Resolved []Finding
}

// SyncFindings records the complete result of one check run for a
// category: new findings are opened, findings seen again are updated (a
// resolved one reopens; a dismissed one stays dismissed), and open
// findings of the category that the run no longer produced are resolved.
func (s *Store) SyncFindings(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, category string, fs []FindingInput) error {
	_, err := s.SyncFindingsDiff(ctx, sc, projectID, category, fs)
	return err
}

// SyncFindingsDiff is SyncFindings that also reports what changed state:
// the findings it opened and the findings it resolved.
func (s *Store) SyncFindingsDiff(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, category string, fs []FindingInput) (SyncResult, error) {
	var res SyncResult
	if err := sc.valid(); err != nil {
		return res, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	prints := make([]string, 0, len(fs))
	for _, f := range fs {
		prints = append(prints, f.Fingerprint)
	}
	// What was there before, to tell opened from merely seen again.
	before := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT fingerprint, status FROM findings WHERE project_id = $1 AND workspace_id = $2 AND fingerprint = ANY($3)`,
		projectID, sc.workspaceID, prints)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var fp, st string
		if err := rows.Scan(&fp, &st); err != nil {
			rows.Close()
			return res, err
		}
		before[fp] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	for _, f := range fs {
		detail, err := json.Marshal(f.Detail)
		if err != nil {
			return res, err
		}
		var out Finding
		if err := tx.QueryRow(ctx, `
			INSERT INTO findings (workspace_id, project_id, distribution_id, category, rule, severity, title, detail, fingerprint)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (project_id, fingerprint) DO UPDATE SET
				severity = EXCLUDED.severity, title = EXCLUDED.title, detail = EXCLUDED.detail, last_seen_at = now(),
				status = CASE WHEN findings.status = 'resolved' THEN 'open' ELSE findings.status END,
				resolved_at = CASE WHEN findings.status = 'resolved' THEN NULL ELSE findings.resolved_at END
			RETURNING `+findingColumns,
			sc.workspaceID, projectID, f.DistributionID, category, f.Rule, f.Severity, truncate(f.Title, 300), detail, f.Fingerprint).
			Scan(findingDest(&out)...); err != nil {
			return res, mapErr(err)
		}
		if st, seen := before[f.Fingerprint]; !seen || st == "resolved" {
			res.Opened = append(res.Opened, out)
		}
	}
	rows, err = tx.Query(ctx, `
		UPDATE findings SET status = 'resolved', resolved_at = now()
		WHERE workspace_id = $1 AND project_id = $2 AND category = $3 AND status = 'open' AND NOT (fingerprint = ANY($4))
		RETURNING `+findingColumns, sc.workspaceID, projectID, category, prints)
	if err != nil {
		return res, err
	}
	res.Resolved, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Finding, error) {
		var f Finding
		err := r.Scan(findingDest(&f)...)
		return f, err
	})
	if err != nil {
		return res, err
	}
	return res, tx.Commit(ctx)
}

const findingColumns = `id, project_id, distribution_id, category, rule, severity, status, title, detail, first_seen_at, last_seen_at, resolved_at`

func findingDest(f *Finding) []any {
	return []any{&f.ID, &f.ProjectID, &f.DistributionID, &f.Category, &f.Rule, &f.Severity, &f.Status, &f.Title, &f.Detail,
		&f.FirstSeenAt, &f.LastSeenAt, &f.ResolvedAt}
}

// SetFindingStatus dismisses or reopens a finding. Maintainers and owners.
func (s *Store) SetFindingStatus(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, id int64, status string) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	if status != "open" && status != "dismissed" {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE findings SET status = $4 WHERE workspace_id = $1 AND project_id = $2 AND id = $3 AND status <> 'resolved'`,
		sc.workspaceID, projectID, id, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "finding."+status, "finding", fmt.Sprint(id), nil)
}
