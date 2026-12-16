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

// Credential is a stored credential's metadata. The sealed secret is only
// ever read through SealedCredential, by the worker.
type Credential struct {
	ID         uuid.UUID  `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// Sealed is an envelope-encrypted secret (see internal/secrets).
type Sealed struct {
	KeyID      string
	WrappedKey []byte
	Ciphertext []byte
}

const credentialColumns = `id, kind, name, scopes, created_by, created_at, expires_at, last_used_at`

func scanCredential(r pgx.Row) (Credential, error) {
	var c Credential
	err := r.Scan(&c.ID, &c.Kind, &c.Name, &c.Scopes, &c.CreatedBy, &c.CreatedAt, &c.ExpiresAt, &c.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrNotFound
	}
	return c, err
}

// CreateCredential stores a sealed credential. Owners only.
func (s *Store) CreateCredential(ctx context.Context, sc WorkspaceScope, c Credential, sealed Sealed) (Credential, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Credential{}, err
	}
	out, err := scanCredential(s.pool.QueryRow(ctx, `
		INSERT INTO credentials (workspace_id, kind, name, scopes, key_id, wrapped_key, ciphertext, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+credentialColumns,
		sc.workspaceID, c.Kind, c.Name, c.Scopes, sealed.KeyID, sealed.WrappedKey, sealed.Ciphertext, sc.actor, c.ExpiresAt))
	if err != nil {
		return Credential{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "credential.create", "credential", out.ID.String(), map[string]any{"kind": out.Kind, "name": out.Name})
}

// ListCredentials lists credential metadata. Owners only.
func (s *Store) ListCredentials(ctx context.Context, sc WorkspaceScope) ([]Credential, error) {
	if err := sc.Require(role.Owner); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+credentialColumns+` FROM credentials WHERE workspace_id = $1 ORDER BY created_at DESC`, sc.workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Credential, error) { return scanCredential(r) })
}

// DeleteCredential deletes a credential (distributions using it fall back to
// public data). Owners only.
func (s *Store) DeleteCredential(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM credentials WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "credential.delete", "credential", id.String(), nil)
}

// SealedCredential loads a credential's sealed secret and records its use.
// Only the worker calls it; the API never does.
func (s *Store) SealedCredential(ctx context.Context, sc WorkspaceScope, id uuid.UUID) (Credential, Sealed, error) {
	if err := sc.valid(); err != nil {
		return Credential{}, Sealed{}, err
	}
	var c Credential
	var sealed Sealed
	err := s.pool.QueryRow(ctx, `
		UPDATE credentials SET last_used_at = now() WHERE workspace_id = $1 AND id = $2
		RETURNING `+credentialColumns+`, key_id, wrapped_key, ciphertext`, sc.workspaceID, id).
		Scan(&c.ID, &c.Kind, &c.Name, &c.Scopes, &c.CreatedBy, &c.CreatedAt, &c.ExpiresAt, &c.LastUsedAt,
			&sealed.KeyID, &sealed.WrappedKey, &sealed.Ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, Sealed{}, ErrNotFound
	}
	return c, sealed, err
}
