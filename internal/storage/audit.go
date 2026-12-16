// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// sensitiveKeys are never written into audit metadata, whatever a caller
// passes: the audit log must not become a place where secrets leak.
var sensitiveKeys = []string{"secret", "token", "password", "key_hash", "ciphertext", "authorization"}

// Audit records an action in the scoped workspace's audit log.
func (s *Store) Audit(ctx context.Context, sc WorkspaceScope, action, targetType, targetID string, metadata map[string]any) error {
	if err := sc.valid(); err != nil {
		return err
	}
	b, err := json.Marshal(redact(metadata))
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO audit_log (workspace_id, actor, action, target_type, target_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6)`, sc.workspaceID, sc.actor, action, targetType, targetID, b)
	return err
}

func redact(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := strings.ToLower(k)
		drop := false
		for _, s := range sensitiveKeys {
			if strings.Contains(lk, s) {
				drop = true
				break
			}
		}
		if drop {
			out[k] = "[redacted]"
			continue
		}
		out[k] = v
	}
	return out
}

// metaRole is the audit metadata key that records a role.
const metaRole = "role"

// AuditEntry is a row of the audit log.
type AuditEntry struct {
	ID         int64          `json:"id"`
	Actor      string         `json:"actor"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id"`
	Metadata   map[string]any `json:"metadata"`
	CreatedAt  time.Time      `json:"created_at"`
}

// AuditFilter narrows an audit log listing. Empty fields match everything;
// Action matches exactly or, when it ends with ".", as a prefix
// ("project." matches "project.create").
type AuditFilter struct {
	Actor    string
	Action   string
	TargetID string
	// Before is the cursor: only entries with a smaller ID are returned.
	Before int64
	Limit  int
}

// MaxAuditPage is the most entries one listing returns.
const MaxAuditPage = 200

// ListAudit lists the workspace's audit log, newest first. Owners only: it
// names every member and every change.
func (s *Store) ListAudit(ctx context.Context, sc WorkspaceScope, f AuditFilter) ([]AuditEntry, error) {
	if err := sc.Require(role.Owner); err != nil {
		return nil, err
	}
	if f.Limit <= 0 || f.Limit > MaxAuditPage+1 {
		f.Limit = 50
	}
	var before any
	if f.Before > 0 {
		before = f.Before
	}
	prefix := ""
	exact := f.Action
	if strings.HasSuffix(f.Action, ".") {
		prefix, exact = f.Action, ""
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor, action, target_type, target_id, metadata, created_at
		FROM audit_log
		WHERE workspace_id = $1
		  AND ($2 = '' OR actor = $2)
		  AND ($3 = '' OR action = $3)
		  AND ($4 = '' OR starts_with(action, $4))
		  AND ($5 = '' OR target_id = $5)
		  AND ($6::bigint IS NULL OR id < $6)
		ORDER BY id DESC LIMIT $7`,
		sc.workspaceID, f.Actor, exact, prefix, f.TargetID, before, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditEntry, error) {
		var e AuditEntry
		var meta []byte
		if err := r.Scan(&e.ID, &e.Actor, &e.Action, &e.TargetType, &e.TargetID, &meta, &e.CreatedAt); err != nil {
			return e, err
		}
		_ = json.Unmarshal(meta, &e.Metadata)
		if e.Metadata == nil {
			e.Metadata = map[string]any{}
		}
		return e, nil
	})
}
