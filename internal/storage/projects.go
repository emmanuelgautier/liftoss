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

// Project is one repository plus its distributions.
type Project struct {
	ID                  uuid.UUID  `json:"id"`
	Slug                string     `json:"slug"`
	Name                string     `json:"name"`
	Description         string     `json:"description"`
	RepoURL             string     `json:"repo_url"`
	RepoOwner           string     `json:"repo_owner"`
	RepoName            string     `json:"repo_name"`
	Visibility          string     `json:"visibility"`
	VerificationToken   string     `json:"-"`
	VerificationMethod  *string    `json:"verification_method"`
	VerificationDomain  *string    `json:"verification_domain"`
	OwnershipVerifiedAt *time.Time `json:"ownership_verified_at"`
	TelemetryEnabled    bool       `json:"telemetry_enabled"`
	// TelemetryID is the public ID in telemetry URLs, set the first time
	// telemetry is turned on.
	TelemetryID *string   `json:"telemetry_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Verified reports whether ownership was proven.
func (p Project) Verified() bool { return p.OwnershipVerifiedAt != nil }

// Visibility values.
const (
	VisibilityPrivate = "private"
	VisibilityPublic  = "public"
)

// ProjectPatch holds the fields an update may change; nil means unchanged.
type ProjectPatch struct {
	Name             *string
	Description      *string
	Visibility       *string
	TelemetryEnabled *bool
	// TelemetryID is stored only if the project has none yet (pass a fresh
	// ID when turning telemetry on).
	TelemetryID *string
}

const projectColumns = `id, slug, name, description, repo_url, repo_owner, repo_name, visibility, verification_token,
	verification_method, verification_domain, ownership_verified_at, telemetry_enabled, telemetry_id, created_at, updated_at`

func scanProject(r pgx.Row) (Project, error) {
	var p Project
	err := r.Scan(&p.ID, &p.Slug, &p.Name, &p.Description, &p.RepoURL, &p.RepoOwner, &p.RepoName, &p.Visibility,
		&p.VerificationToken, &p.VerificationMethod, &p.VerificationDomain, &p.OwnershipVerifiedAt, &p.TelemetryEnabled,
		&p.TelemetryID, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// ListProjects lists the workspace's projects.
func (s *Store) ListProjects(ctx context.Context, sc WorkspaceScope) ([]Project, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+projectColumns+` FROM projects WHERE workspace_id = $1 ORDER BY slug`, sc.workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Project, error) { return scanProject(r) })
}

// GetProject finds a project by slug.
func (s *Store) GetProject(ctx context.Context, sc WorkspaceScope, slug string) (Project, error) {
	if err := sc.valid(); err != nil {
		return Project{}, err
	}
	return scanProject(s.pool.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects WHERE workspace_id = $1 AND slug = $2`,
		sc.workspaceID, slug))
}

// GetProjectByID finds a project by ID.
func (s *Store) GetProjectByID(ctx context.Context, sc WorkspaceScope, id uuid.UUID) (Project, error) {
	if err := sc.valid(); err != nil {
		return Project{}, err
	}
	return scanProject(s.pool.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects WHERE workspace_id = $1 AND id = $2`,
		sc.workspaceID, id))
}

// CreateProject creates a project and its GitHub distribution (GitHub is the
// anchor of every project). Maintainers and owners.
func (s *Store) CreateProject(ctx context.Context, sc WorkspaceScope, p Project) (Project, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return Project{}, err
	}
	if p.Visibility == "" {
		p.Visibility = VisibilityPrivate
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	out, err := scanProject(tx.QueryRow(ctx, `
		INSERT INTO projects (workspace_id, slug, name, description, repo_url, repo_owner, repo_name, visibility, verification_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+projectColumns,
		sc.workspaceID, p.Slug, p.Name, p.Description, p.RepoURL, p.RepoOwner, p.RepoName, p.Visibility, p.VerificationToken))
	if err != nil {
		return Project{}, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO distributions (workspace_id, project_id, registry, identifier, discovered_from)
		VALUES ($1, $2, 'github', $3, 'project')`, sc.workspaceID, out.ID, out.RepoOwner+"/"+out.RepoName); err != nil {
		return Project{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Project{}, err
	}
	return out, s.Audit(ctx, sc, "project.create", "project", out.ID.String(), map[string]any{"slug": out.Slug})
}

// UpdateProject applies a patch. Visibility and telemetry changes are owner
// only; the rest needs maintainer.
func (s *Store) UpdateProject(ctx context.Context, sc WorkspaceScope, id uuid.UUID, patch ProjectPatch) (Project, error) {
	need := role.Maintainer
	if patch.Visibility != nil || patch.TelemetryEnabled != nil {
		need = role.Owner
	}
	if err := sc.Require(need); err != nil {
		return Project{}, err
	}
	out, err := scanProject(s.pool.QueryRow(ctx, `
		UPDATE projects SET
			name = coalesce($3, name),
			description = coalesce($4, description),
			visibility = coalesce($5, visibility),
			telemetry_enabled = coalesce($6, telemetry_enabled),
			telemetry_id = coalesce(telemetry_id, $7),
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING `+projectColumns, sc.workspaceID, id, patch.Name, patch.Description, patch.Visibility, patch.TelemetryEnabled,
		patch.TelemetryID))
	if err != nil {
		return Project{}, mapErr(err)
	}
	meta := map[string]any{}
	if patch.Visibility != nil {
		meta["visibility"] = *patch.Visibility
	}
	if patch.TelemetryEnabled != nil {
		meta["telemetry_enabled"] = *patch.TelemetryEnabled
	}
	return out, s.Audit(ctx, sc, "project.update", "project", id.String(), meta)
}

// DeleteProject deletes a project and everything collected for it. Owners only.
func (s *Store) DeleteProject(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM projects WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "project.delete", "project", id.String(), nil)
}

// MarkProjectVerified records proven ownership. Owners only (or the worker,
// which runs as owner of the job's workspace).
func (s *Store) MarkProjectVerified(ctx context.Context, sc WorkspaceScope, id uuid.UUID, method, domain string) (Project, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Project{}, err
	}
	var dom *string
	if domain != "" {
		dom = &domain
	}
	out, err := scanProject(s.pool.QueryRow(ctx, `
		UPDATE projects SET ownership_verified_at = now(), verification_method = $3, verification_domain = $4, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING `+projectColumns, sc.workspaceID, id, method, dom))
	if err != nil {
		return Project{}, err
	}
	return out, s.Audit(ctx, sc, "project.verify", "project", id.String(), map[string]any{"method": method, "domain": domain})
}
