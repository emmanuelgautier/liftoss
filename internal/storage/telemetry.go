// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Telemetry kinds (telemetry_daily.kind).
const (
	TelemetryPixel    = "pixel"
	TelemetryBeacon   = "beacon"
	TelemetryRedirect = "redirect"
	// TelemetryClient counts the AI clients (Claude, Cursor, VS Code…) an MCP
	// server reports, by name.
	TelemetryClient = "client"
)

// TelemetryScope is what the public server counts telemetry with: one
// project whose telemetry is turned on, resolved from its public telemetry
// ID by PublicStore.ResolveTelemetry. Its fields are unexported, so the
// only write the public server can make is adding counters to that project.
type TelemetryScope struct {
	workspaceID uuid.UUID
	projectID   uuid.UUID
}

// Valid reports whether the scope may count (telemetry was on when the
// project was resolved).
func (t TelemetryScope) Valid() bool { return t.workspaceID != uuid.Nil && t.projectID != uuid.Nil }

// TelemetryProject is what the public server knows about a project behind
// a telemetry ID: enough to redirect and to describe what is measured,
// nothing else.
type TelemetryProject struct {
	// Scope is valid only when telemetry is enabled.
	Scope     TelemetryScope
	Enabled   bool
	Verified  bool
	Name      string
	RepoURL   string
	RepoOwner string
	RepoName  string
	// Links are the named download links (name → https URL).
	Links map[string]string
}

// TelemetryCount is one counter increment, aggregated in memory before it
// is written. DimKey and DimValue are both empty for the total.
type TelemetryCount struct {
	Scope    TelemetryScope
	Kind     string
	Day      time.Time
	DimKey   string
	DimValue string
	Count    int64
}

// TelemetryRow is a stored daily counter.
type TelemetryRow struct {
	Kind     string    `json:"kind"`
	Day      time.Time `json:"day"`
	DimKey   string    `json:"dim_key"`
	DimValue string    `json:"dim_value"`
	Count    int64     `json:"count"`
}

// TelemetryLink is a named download link.
type TelemetryLink struct {
	Name      string    `json:"name"`
	TargetURL string    `json:"target_url"`
	CreatedAt time.Time `json:"created_at"`
}

// ResolveTelemetry finds the project behind a public telemetry ID, in an
// active workspace, whether or not its telemetry is on (a download link
// keeps redirecting after telemetry is turned off; it is just not counted).
// Visibility does not matter: the ID is already published by the maintainer
// and reveals only the repository, which is public on GitHub.
func (p *PublicStore) ResolveTelemetry(ctx context.Context, telemetryID string) (TelemetryProject, error) {
	var wid, pid uuid.UUID
	var tp TelemetryProject
	var verifiedAt *time.Time
	err := p.pool.QueryRow(ctx, `
		SELECT p.workspace_id, p.id, p.telemetry_enabled, p.ownership_verified_at, p.name, p.repo_url, p.repo_owner, p.repo_name
		FROM projects p JOIN workspaces w ON w.id = p.workspace_id
		WHERE p.telemetry_id = $1 AND w.status = 'active'`, telemetryID).
		Scan(&wid, &pid, &tp.Enabled, &verifiedAt, &tp.Name, &tp.RepoURL, &tp.RepoOwner, &tp.RepoName)
	if errors.Is(err, pgx.ErrNoRows) {
		return TelemetryProject{}, ErrNotFound
	}
	if err != nil {
		return TelemetryProject{}, err
	}
	tp.Verified = verifiedAt != nil
	if tp.Enabled {
		tp.Scope = TelemetryScope{workspaceID: wid, projectID: pid}
	}
	rows, err := p.pool.Query(ctx, `SELECT name, target_url FROM telemetry_links WHERE workspace_id = $1 AND project_id = $2`, wid, pid)
	if err != nil {
		return TelemetryProject{}, err
	}
	defer rows.Close()
	tp.Links = map[string]string{}
	for rows.Next() {
		var name, target string
		if err := rows.Scan(&name, &target); err != nil {
			return TelemetryProject{}, err
		}
		tp.Links[name] = target
	}
	return tp, rows.Err()
}

// AddTelemetry adds counters (upserts into telemetry_daily). Counts with an
// invalid scope are skipped.
func (p *PublicStore) AddTelemetry(ctx context.Context, counts []TelemetryCount) error {
	batch := &pgx.Batch{}
	for _, c := range counts {
		if !c.Scope.Valid() || c.Count <= 0 {
			continue
		}
		batch.Queue(`
			INSERT INTO telemetry_daily (workspace_id, project_id, kind, day, dim_key, dim_value, count)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (project_id, kind, day, dim_key, dim_value) DO UPDATE SET count = telemetry_daily.count + EXCLUDED.count`,
			c.Scope.workspaceID, c.Scope.projectID, c.Kind, c.Day.UTC().Format(time.DateOnly), c.DimKey, c.DimValue, c.Count)
	}
	if batch.Len() == 0 {
		return nil
	}
	return mapErr(p.pool.SendBatch(ctx, batch).Close())
}

// TelemetryTotal is the all-time total of one telemetry kind (the "views"
// badge).
func (p *PublicStore) TelemetryTotal(ctx context.Context, sc TelemetryScope, kind string) (int64, error) {
	if !sc.Valid() {
		return 0, ErrNotFound
	}
	var n int64
	err := p.pool.QueryRow(ctx, `SELECT coalesce(sum(count), 0) FROM telemetry_daily
		WHERE workspace_id = $1 AND project_id = $2 AND kind = $3 AND dim_key = ''`, sc.workspaceID, sc.projectID, kind).Scan(&n)
	return n, err
}

// TelemetryDaily returns a project's telemetry counters between from and to
// (inclusive).
func (s *Store) TelemetryDaily(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, from, to time.Time) ([]TelemetryRow, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT kind, day, dim_key, dim_value, count FROM telemetry_daily
		WHERE workspace_id = $1 AND project_id = $2 AND day BETWEEN $3::date AND $4::date
		ORDER BY kind, day, dim_key, dim_value`, sc.workspaceID, projectID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TelemetryRow, error) {
		var t TelemetryRow
		err := r.Scan(&t.Kind, &t.Day, &t.DimKey, &t.DimValue, &t.Count)
		return t, err
	})
}

// RotateTelemetryID gives a project a new public telemetry ID: URLs with the
// old ID stop counting and redirecting. Owners only.
func (s *Store) RotateTelemetryID(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, newID string) (Project, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Project{}, err
	}
	out, err := scanProject(s.pool.QueryRow(ctx, `
		UPDATE projects SET telemetry_id = $3, updated_at = now() WHERE workspace_id = $1 AND id = $2
		RETURNING `+projectColumns, sc.workspaceID, projectID, newID))
	if err != nil {
		return Project{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "telemetry.rotate_id", "project", projectID.String(), nil)
}

// ListTelemetryLinks lists a project's named download links.
func (s *Store) ListTelemetryLinks(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) ([]TelemetryLink, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT name, target_url, created_at FROM telemetry_links
		WHERE workspace_id = $1 AND project_id = $2 ORDER BY name`, sc.workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TelemetryLink, error) {
		var l TelemetryLink
		err := r.Scan(&l.Name, &l.TargetURL, &l.CreatedAt)
		return l, err
	})
}

// maxTelemetryLinks bounds the links of one project.
const maxTelemetryLinks = 100

// PutTelemetryLink creates or replaces a named download link. Owners only:
// a link is a redirect served under liftoss's domain.
func (s *Store) PutTelemetryLink(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, l TelemetryLink) (TelemetryLink, error) {
	if err := sc.Require(role.Owner); err != nil {
		return TelemetryLink{}, err
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM telemetry_links WHERE workspace_id = $1 AND project_id = $2 AND name <> $3`,
		sc.workspaceID, projectID, l.Name).Scan(&n); err != nil {
		return TelemetryLink{}, err
	}
	if n >= maxTelemetryLinks {
		return TelemetryLink{}, ErrConflict
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO telemetry_links (workspace_id, project_id, name, target_url) VALUES ($1, $2, $3, $4)
		ON CONFLICT (project_id, name) DO UPDATE SET target_url = EXCLUDED.target_url
		RETURNING name, target_url, created_at`, sc.workspaceID, projectID, l.Name, l.TargetURL).Scan(&l.Name, &l.TargetURL, &l.CreatedAt)
	if err != nil {
		return TelemetryLink{}, mapErr(err)
	}
	return l, s.Audit(ctx, sc, "telemetry.link_put", "project", projectID.String(), map[string]any{"link": l.Name, "target_url": l.TargetURL})
}

// DeleteTelemetryLink deletes a named download link. Owners only.
func (s *Store) DeleteTelemetryLink(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, name string) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM telemetry_links WHERE workspace_id = $1 AND project_id = $2 AND name = $3`,
		sc.workspaceID, projectID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "telemetry.link_delete", "project", projectID.String(), map[string]any{"link": name})
}
