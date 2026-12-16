// SPDX-License-Identifier: AGPL-3.0-only

// Package role names the workspace roles and their ordering. It is a package
// of its own so config, storage and authn can share it without import
// cycles.
package role

import "fmt"

// Role is a workspace member's role. Roles are ordered: every role can do
// what the roles below it can.
type Role string

const (
	// Viewer reads projects, metrics and findings.
	Viewer Role = "viewer"
	// Maintainer also manages projects, distributions, annotations and
	// API keys.
	Maintainer Role = "maintainer"
	// Owner also manages members, credentials, ownership verification,
	// project visibility and telemetry settings.
	Owner Role = "owner"
)

var rank = map[Role]int{Viewer: 1, Maintainer: 2, Owner: 3}

// All lists the roles from least to most privileged.
func All() []Role { return []Role{Viewer, Maintainer, Owner} }

// Known reports whether r is a role liftoss defines.
func Known(r Role) bool { _, ok := rank[r]; return ok }

// Parse validates s as a role.
func Parse(s string) (Role, error) {
	r := Role(s)
	if !Known(r) {
		return "", fmt.Errorf("role: unknown role %q (want viewer, maintainer or owner)", s)
	}
	return r, nil
}

// AtLeast reports whether r grants everything min grants. An unknown role
// grants nothing.
func (r Role) AtLeast(min Role) bool {
	have, ok := rank[r]
	return ok && have >= rank[min]
}

// Min returns the less privileged of a and b. It is how an API key's scopes
// cap the role of the member who created it.
func Min(a, b Role) Role {
	if rank[a] <= rank[b] {
		return a
	}
	return b
}
