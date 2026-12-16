// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Workspace is a tenant.
type Workspace struct {
	ID        uuid.UUID `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

// StatusActive is the status of a workspace that may be used.
const StatusActive = "active"

// Membership is one workspace an identity belongs to, with its role.
type Membership struct {
	Workspace Workspace `json:"workspace"`
	Role      role.Role `json:"role"`
}

// Member is a row of workspace_members.
type Member struct {
	Issuer      string    `json:"issuer"`
	Subject     string    `json:"subject"`
	Role        role.Role `json:"role"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// APIKey is an API key's metadata. The key itself is never stored.
type APIKey struct {
	ID          uuid.UUID  `json:"id"`
	WorkspaceID uuid.UUID  `json:"-"`
	Name        string     `json:"name"`
	Prefix      string     `json:"prefix"`
	Scopes      []string   `json:"scopes"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
}

// Identity resolves credentials to workspaces. It is unscoped by nature: its
// results are what a WorkspaceScope is built from.
type Identity struct{ pool *pgxpool.Pool }

// NewIdentity wraps a pool.
func NewIdentity(pool *pgxpool.Pool) *Identity { return &Identity{pool: pool} }

// Memberships lists the active workspaces an OIDC identity belongs to.
func (i *Identity) Memberships(ctx context.Context, issuer, subject string) ([]Membership, error) {
	rows, err := i.pool.Query(ctx, `
		SELECT w.id, w.slug, w.name, w.status, w.created_at, m.role
		FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.issuer = $1 AND m.subject = $2 AND w.status = 'active'
		ORDER BY w.slug`, issuer, subject)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Membership, error) {
		var m Membership
		err := r.Scan(&m.Workspace.ID, &m.Workspace.Slug, &m.Workspace.Name, &m.Workspace.Status, &m.Workspace.CreatedAt, &m.Role)
		return m, err
	})
}

// ResolveAPIKey finds a live key by the SHA-256 of its full value.
func (i *Identity) ResolveAPIKey(ctx context.Context, hash []byte) (APIKey, Workspace, error) {
	var k APIKey
	var w Workspace
	err := i.pool.QueryRow(ctx, `
		SELECT k.id, k.workspace_id, k.name, k.prefix, k.scopes, k.created_by, k.created_at, k.expires_at, k.last_used_at, k.revoked_at,
		       w.id, w.slug, w.name, w.status, w.created_at
		FROM api_keys k JOIN workspaces w ON w.id = k.workspace_id
		WHERE k.key_hash = $1`, hash).Scan(
		&k.ID, &k.WorkspaceID, &k.Name, &k.Prefix, &k.Scopes, &k.CreatedBy, &k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt, &k.RevokedAt,
		&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return APIKey{}, Workspace{}, ErrNotFound
	}
	return k, w, err
}

// TouchAPIKey records a key's use, at most once a minute per key.
func (i *Identity) TouchAPIKey(ctx context.Context, id uuid.UUID) error {
	_, err := i.pool.Exec(ctx, `
		UPDATE api_keys SET last_used_at = now()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, id)
	return err
}

// Operator runs the operator CLI's cross-workspace commands. It must never be
// reachable from an HTTP handler.
type Operator struct{ pool *pgxpool.Pool }

// NewOperator wraps a pool.
func NewOperator(pool *pgxpool.Pool) *Operator { return &Operator{pool: pool} }

// CreateWorkspace creates a workspace.
func (o *Operator) CreateWorkspace(ctx context.Context, slug, name string) (Workspace, error) {
	var w Workspace
	err := o.pool.QueryRow(ctx, `
		INSERT INTO workspaces (slug, name) VALUES ($1, $2)
		RETURNING id, slug, name, status, created_at`, slug, name).
		Scan(&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt)
	return w, mapErr(err)
}

// EnsureWorkspace returns the workspace with slug, creating it if missing.
func (o *Operator) EnsureWorkspace(ctx context.Context, slug, name string) (Workspace, error) {
	w, err := o.WorkspaceBySlug(ctx, slug)
	if errors.Is(err, ErrNotFound) {
		return o.CreateWorkspace(ctx, slug, name)
	}
	return w, err
}

// WorkspaceBySlug finds a workspace.
func (o *Operator) WorkspaceBySlug(ctx context.Context, slug string) (Workspace, error) {
	var w Workspace
	err := o.pool.QueryRow(ctx, `SELECT id, slug, name, status, created_at FROM workspaces WHERE slug = $1`, slug).
		Scan(&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, ErrNotFound
	}
	return w, err
}

// ListWorkspaces lists every workspace.
func (o *Operator) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := o.pool.Query(ctx, `SELECT id, slug, name, status, created_at FROM workspaces ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Workspace, error) {
		var w Workspace
		err := r.Scan(&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt)
		return w, err
	})
}

// SetWorkspaceStatus suspends or reactivates a workspace.
func (o *Operator) SetWorkspaceStatus(ctx context.Context, id uuid.UUID, status string) error {
	tag, err := o.pool.Exec(ctx, `UPDATE workspaces SET status = $2, updated_at = now() WHERE id = $1`, id, status)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertMember adds a member or changes their role.
func (o *Operator) UpsertMember(ctx context.Context, workspaceID uuid.UUID, m Member) error {
	return upsertMember(ctx, o.pool, workspaceID, m)
}

// RemoveMember removes a member.
func (o *Operator) RemoveMember(ctx context.Context, workspaceID uuid.UUID, issuer, subject string) error {
	return removeMember(ctx, o.pool, workspaceID, issuer, subject)
}

// ListMembers lists a workspace's members.
func (o *Operator) ListMembers(ctx context.Context, workspaceID uuid.UUID) ([]Member, error) {
	return listMembers(ctx, o.pool, workspaceID)
}

// CreateAPIKey stores a new key's hash.
func (o *Operator) CreateAPIKey(ctx context.Context, workspaceID uuid.UUID, k APIKey, hash []byte) (APIKey, error) {
	return insertAPIKey(ctx, o.pool, workspaceID, k, hash)
}

// ListAPIKeys lists a workspace's keys.
func (o *Operator) ListAPIKeys(ctx context.Context, workspaceID uuid.UUID) ([]APIKey, error) {
	return listAPIKeys(ctx, o.pool, workspaceID)
}

// RevokeAPIKey revokes a key.
func (o *Operator) RevokeAPIKey(ctx context.Context, workspaceID, id uuid.UUID) error {
	return revokeAPIKey(ctx, o.pool, workspaceID, id)
}

// --- workspace-scoped equivalents, for the API -------------------------------

// Workspace returns the scoped workspace.
func (s *Store) Workspace(ctx context.Context, sc WorkspaceScope) (Workspace, error) {
	if err := sc.valid(); err != nil {
		return Workspace{}, err
	}
	var w Workspace
	err := s.pool.QueryRow(ctx, `SELECT id, slug, name, status, created_at FROM workspaces WHERE id = $1`, sc.workspaceID).
		Scan(&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, ErrNotFound
	}
	return w, err
}

// ListMembers lists the scoped workspace's members.
func (s *Store) ListMembers(ctx context.Context, sc WorkspaceScope) ([]Member, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	return listMembers(ctx, s.pool, sc.workspaceID)
}

// UpsertMember adds or updates a member. Owners only.
func (s *Store) UpsertMember(ctx context.Context, sc WorkspaceScope, m Member) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	if err := upsertMember(ctx, s.pool, sc.workspaceID, m); err != nil {
		return err
	}
	return s.Audit(ctx, sc, "member.upsert", "member", m.Issuer+"|"+m.Subject, map[string]any{metaRole: m.Role})
}

// RemoveMember removes a member. Owners only; the last owner cannot be removed.
func (s *Store) RemoveMember(ctx context.Context, sc WorkspaceScope, issuer, subject string) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	var owners int
	var isOwner bool
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE role = 'owner'),
		       coalesce(bool_or(role = 'owner' AND issuer = $2 AND subject = $3), false)
		FROM workspace_members WHERE workspace_id = $1`, sc.workspaceID, issuer, subject).Scan(&owners, &isOwner); err != nil {
		return err
	}
	if isOwner && owners <= 1 {
		return fmt.Errorf("%w: cannot remove the last owner", ErrForbidden)
	}
	if err := removeMember(ctx, s.pool, sc.workspaceID, issuer, subject); err != nil {
		return err
	}
	return s.Audit(ctx, sc, "member.remove", "member", issuer+"|"+subject, nil)
}

// CreateAPIKey stores a new key's hash. Maintainers and owners.
func (s *Store) CreateAPIKey(ctx context.Context, sc WorkspaceScope, k APIKey, hash []byte) (APIKey, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return APIKey{}, err
	}
	k.CreatedBy = sc.actor
	out, err := insertAPIKey(ctx, s.pool, sc.workspaceID, k, hash)
	if err != nil {
		return APIKey{}, err
	}
	return out, s.Audit(ctx, sc, "apikey.create", "api_key", out.ID.String(), map[string]any{"scopes": out.Scopes, "prefix": out.Prefix})
}

// ListAPIKeys lists the scoped workspace's keys.
func (s *Store) ListAPIKeys(ctx context.Context, sc WorkspaceScope) ([]APIKey, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return nil, err
	}
	return listAPIKeys(ctx, s.pool, sc.workspaceID)
}

// RevokeAPIKey revokes a key.
func (s *Store) RevokeAPIKey(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Maintainer); err != nil {
		return err
	}
	if err := revokeAPIKey(ctx, s.pool, sc.workspaceID, id); err != nil {
		return err
	}
	return s.Audit(ctx, sc, "apikey.revoke", "api_key", id.String(), nil)
}

// --- shared implementations --------------------------------------------------

func upsertMember(ctx context.Context, pool *pgxpool.Pool, workspaceID uuid.UUID, m Member) error {
	if !role.Known(m.Role) {
		return fmt.Errorf("storage: unknown role %q", m.Role)
	}
	if m.Issuer == "" || m.Subject == "" {
		return errors.New("storage: member needs issuer and subject")
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, issuer, subject, role, display_name)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (workspace_id, issuer, subject)
		DO UPDATE SET role = EXCLUDED.role,
		              display_name = CASE WHEN EXCLUDED.display_name = '' THEN workspace_members.display_name ELSE EXCLUDED.display_name END`,
		workspaceID, m.Issuer, m.Subject, string(m.Role), m.DisplayName)
	return mapErr(err)
}

func removeMember(ctx context.Context, pool *pgxpool.Pool, workspaceID uuid.UUID, issuer, subject string) error {
	tag, err := pool.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND issuer = $2 AND subject = $3`,
		workspaceID, issuer, subject)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func listMembers(ctx context.Context, pool *pgxpool.Pool, workspaceID uuid.UUID) ([]Member, error) {
	rows, err := pool.Query(ctx, `
		SELECT issuer, subject, role, display_name, created_at FROM workspace_members
		WHERE workspace_id = $1 ORDER BY created_at`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Member, error) {
		var m Member
		err := r.Scan(&m.Issuer, &m.Subject, &m.Role, &m.DisplayName, &m.CreatedAt)
		return m, err
	})
}

const apiKeyColumns = `id, workspace_id, name, prefix, scopes, created_by, created_at, expires_at, last_used_at, revoked_at`

func scanAPIKey(r pgx.Row) (APIKey, error) {
	var k APIKey
	err := r.Scan(&k.ID, &k.WorkspaceID, &k.Name, &k.Prefix, &k.Scopes, &k.CreatedBy, &k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt, &k.RevokedAt)
	return k, err
}

func insertAPIKey(ctx context.Context, pool *pgxpool.Pool, workspaceID uuid.UUID, k APIKey, hash []byte) (APIKey, error) {
	out, err := scanAPIKey(pool.QueryRow(ctx, `
		INSERT INTO api_keys (workspace_id, name, prefix, key_hash, scopes, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+apiKeyColumns, workspaceID, k.Name, k.Prefix, hash, k.Scopes, k.CreatedBy, k.ExpiresAt))
	return out, mapErr(err)
}

func listAPIKeys(ctx context.Context, pool *pgxpool.Pool, workspaceID uuid.UUID) ([]APIKey, error) {
	rows, err := pool.Query(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE workspace_id = $1 ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (APIKey, error) { return scanAPIKey(r) })
}

func revokeAPIKey(ctx context.Context, pool *pgxpool.Pool, workspaceID, id uuid.UUID) error {
	tag, err := pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`,
		workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- history backfill, for `liftoss pypi-backfill` -----------------------------

// operatorScope is the scope operator CLI commands act with: the operator
// runs them on the host, with the database credentials.
func (o *Operator) operatorScope(workspaceID uuid.UUID) WorkspaceScope {
	return WorkspaceScope{workspaceID: workspaceID, role: role.Owner, actor: "operator:cli"}
}

// DistributionsOf lists the distributions of a project, by slug, on one
// registry.
func (o *Operator) DistributionsOf(ctx context.Context, workspaceID uuid.UUID, projectSlug, registry string) ([]Distribution, error) {
	st, sc := NewStore(o.pool), o.operatorScope(workspaceID)
	p, err := st.GetProject(ctx, sc, projectSlug)
	if err != nil {
		return nil, err
	}
	ds, err := st.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		return nil, err
	}
	var out []Distribution
	for _, d := range ds {
		if d.Registry == registry {
			out = append(out, d)
		}
	}
	return out, nil
}

// EarliestDaily returns the first day a distribution has a value for a
// metric.
func (o *Operator) EarliestDaily(ctx context.Context, workspaceID, distributionID uuid.UUID, metric string) (time.Time, bool, error) {
	return NewStore(o.pool).EarliestDaily(ctx, o.operatorScope(workspaceID), distributionID, metric)
}

// BackfillDaily stores history for days that have no value yet, and
// records it in the audit log. See Store.InsertNativeDailyIfAbsent.
func (o *Operator) BackfillDaily(ctx context.Context, workspaceID, distributionID uuid.UUID, metric, source string, points []DailyPoint) (int, error) {
	return NewStore(o.pool).InsertNativeDailyIfAbsent(ctx, o.operatorScope(workspaceID), distributionID, metric, source, points)
}
