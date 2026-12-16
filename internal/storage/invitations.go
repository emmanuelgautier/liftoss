// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// InvitationTTL is how long an invitation can be accepted.
const InvitationTTL = 7 * 24 * time.Hour

// ErrInvitationInvalid is returned for an unknown, expired, revoked or
// already used invitation. The cases are not told apart on purpose.
var ErrInvitationInvalid = errors.New("storage: invitation is invalid or expired")

// Invitation is a pending (or finished) invitation. The token is never
// stored; it is shown once when the invitation is created.
type Invitation struct {
	ID         uuid.UUID  `json:"id"`
	Role       role.Role  `json:"role"`
	EmailHint  string     `json:"email_hint"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	AcceptedBy string     `json:"accepted_by"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

// Status is "pending", "accepted", "revoked" or "expired".
func (i Invitation) Status(now time.Time) string {
	switch {
	case i.AcceptedAt != nil:
		return "accepted"
	case i.RevokedAt != nil:
		return "revoked"
	case !i.ExpiresAt.After(now):
		return "expired"
	default:
		return "pending"
	}
}

const invitationColumns = `id, role, email_hint, created_by, created_at, expires_at, accepted_at, accepted_by, revoked_at`

func scanInvitation(r pgx.Row) (Invitation, error) {
	var i Invitation
	err := r.Scan(&i.ID, &i.Role, &i.EmailHint, &i.CreatedBy, &i.CreatedAt, &i.ExpiresAt, &i.AcceptedAt, &i.AcceptedBy, &i.RevokedAt)
	return i, err
}

// CreateInvitation stores an invitation by the SHA-256 of its token. Owners
// only.
func (s *Store) CreateInvitation(ctx context.Context, sc WorkspaceScope, r role.Role, emailHint string, tokenHash []byte) (Invitation, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Invitation{}, err
	}
	if !role.Known(r) {
		return Invitation{}, fmt.Errorf("storage: unknown role %q", r)
	}
	emailHint = strings.TrimSpace(emailHint)
	inv, err := scanInvitation(s.pool.QueryRow(ctx, `
		INSERT INTO invitations (workspace_id, role, email_hint, token_hash, expires_at, created_by)
		VALUES ($1, $2, $3, $4, now() + $5::interval, $6)
		RETURNING `+invitationColumns,
		sc.workspaceID, string(r), emailHint, tokenHash, fmt.Sprintf("%d seconds", int(InvitationTTL.Seconds())), sc.actor))
	if err != nil {
		return Invitation{}, mapErr(err)
	}
	return inv, s.Audit(ctx, sc, "invitation.create", "invitation", inv.ID.String(), map[string]any{metaRole: r})
}

// ListInvitations lists the workspace's invitations, newest first. Owners
// only.
func (s *Store) ListInvitations(ctx context.Context, sc WorkspaceScope) ([]Invitation, error) {
	if err := sc.Require(role.Owner); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+invitationColumns+` FROM invitations
		WHERE workspace_id = $1 ORDER BY created_at DESC LIMIT 200`, sc.workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invitation, error) { return scanInvitation(r) })
}

// RevokeInvitation cancels a pending invitation. Owners only.
func (s *Store) RevokeInvitation(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE invitations SET revoked_at = now()
		WHERE workspace_id = $1 AND id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`, sc.workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "invitation.revoke", "invitation", id.String(), nil)
}

// Accepted is what accepting an invitation resulted in.
type Accepted struct {
	Workspace Workspace `json:"workspace"`
	Role      role.Role `json:"role"`
}

// AcceptInvitation consumes an invitation for a verified OIDC identity and
// adds it to the workspace with the invited role. The invitation is
// single-use. An identity that is already a member keeps the higher of its
// current and invited role, so accepting never demotes anyone. Unscoped by
// nature (the caller has no membership yet), like the rest of Identity.
func (i *Identity) AcceptInvitation(ctx context.Context, tokenHash []byte, issuer, subject, displayName string) (Accepted, error) {
	if issuer == "" || subject == "" {
		return Accepted{}, errors.New("storage: accepting an invitation needs an OIDC identity")
	}
	tx, err := i.pool.Begin(ctx)
	if err != nil {
		return Accepted{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var invID, wsID uuid.UUID
	var invited role.Role
	err = tx.QueryRow(ctx, `
		UPDATE invitations SET accepted_at = now(), accepted_by = $2
		WHERE token_hash = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()
		RETURNING id, workspace_id, role`, tokenHash, "oidc:"+issuer+"|"+subject).Scan(&invID, &wsID, &invited)
	if errors.Is(err, pgx.ErrNoRows) {
		return Accepted{}, ErrInvitationInvalid
	}
	if err != nil {
		return Accepted{}, err
	}

	var w Workspace
	if err := tx.QueryRow(ctx, `SELECT id, slug, name, status, created_at FROM workspaces WHERE id = $1`, wsID).
		Scan(&w.ID, &w.Slug, &w.Name, &w.Status, &w.CreatedAt); err != nil {
		return Accepted{}, err
	}
	if w.Status != StatusActive {
		return Accepted{}, ErrInvitationInvalid
	}

	var final role.Role
	err = tx.QueryRow(ctx, `
		INSERT INTO workspace_members (workspace_id, issuer, subject, role, display_name)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (workspace_id, issuer, subject) DO UPDATE SET
			role = CASE WHEN (CASE workspace_members.role WHEN 'owner' THEN 3 WHEN 'maintainer' THEN 2 ELSE 1 END)
			                >= (CASE EXCLUDED.role WHEN 'owner' THEN 3 WHEN 'maintainer' THEN 2 ELSE 1 END)
			           THEN workspace_members.role ELSE EXCLUDED.role END,
			display_name = CASE WHEN EXCLUDED.display_name = '' THEN workspace_members.display_name ELSE EXCLUDED.display_name END
		RETURNING role`, wsID, issuer, subject, string(invited), displayName).Scan(&final)
	if err != nil {
		return Accepted{}, mapErr(err)
	}

	meta, _ := json.Marshal(map[string]any{metaRole: final, "invitation": invID})
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (workspace_id, actor, action, target_type, target_id, metadata)
		VALUES ($1, $2, 'invitation.accept', 'member', $3, $4)`,
		wsID, "oidc:"+issuer+"|"+subject, issuer+"|"+subject, meta); err != nil {
		return Accepted{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Accepted{}, err
	}
	return Accepted{Workspace: w, Role: final}, nil
}
