// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// WorkspaceScope is the only thing a Store method accepts as "which
// workspace". Its fields are unexported, so the only way to get one is
// NewWorkspaceScope, which is called exactly once per request right after
// authentication resolves the caller's membership (internal/authn), or by
// the worker after claiming a job. Forgetting to scope a query is a compile
// error rather than a data leak.
//
// The scope also carries the caller's role, so write methods can refuse a
// viewer even if a handler forgot to check, and the actor, which goes into
// the audit log.
type WorkspaceScope struct {
	workspaceID uuid.UUID
	role        role.Role
	actor       string
}

// NewWorkspaceScope validates its inputs and returns a scope.
func NewWorkspaceScope(workspaceID uuid.UUID, r role.Role, actor string) (WorkspaceScope, error) {
	if workspaceID == uuid.Nil {
		return WorkspaceScope{}, errors.New("storage: workspace scope requires a non-nil workspace id")
	}
	if !role.Known(r) {
		return WorkspaceScope{}, fmt.Errorf("storage: workspace scope requires a known role, got %q", r)
	}
	if actor == "" {
		return WorkspaceScope{}, errors.New("storage: workspace scope requires an actor")
	}
	return WorkspaceScope{workspaceID: workspaceID, role: r, actor: actor}, nil
}

// WorkspaceID is the scoped workspace.
func (s WorkspaceScope) WorkspaceID() uuid.UUID { return s.workspaceID }

// Role is the caller's role in the workspace.
func (s WorkspaceScope) Role() role.Role { return s.role }

// Actor identifies the caller in the audit log ("oidc:<issuer>|<sub>",
// "apikey:<id>", "system:worker").
func (s WorkspaceScope) Actor() string { return s.actor }

// Require returns ErrForbidden unless the scope's role is at least min.
func (s WorkspaceScope) Require(min role.Role) error {
	if s.workspaceID == uuid.Nil {
		return errors.New("storage: zero WorkspaceScope")
	}
	if !s.role.AtLeast(min) {
		return fmt.Errorf("%w: requires %s, caller is %s", ErrForbidden, min, s.role)
	}
	return nil
}

// valid guards read methods against a zero-value scope.
func (s WorkspaceScope) valid() error {
	if s.workspaceID == uuid.Nil {
		return errors.New("storage: zero WorkspaceScope")
	}
	return nil
}

// PublicScope is what the internet-facing public server works with: one
// project that was marked public when ResolvePublicProject ran. Methods that
// take it can only read that project's public data.
type PublicScope struct {
	workspaceID uuid.UUID
	projectID   uuid.UUID
}

// ProjectID is the public project.
func (p PublicScope) ProjectID() uuid.UUID { return p.projectID }
