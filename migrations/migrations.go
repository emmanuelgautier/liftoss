// SPDX-License-Identifier: AGPL-3.0-only

// Package migrations embeds the SQL migration files so `liftoss migrate` can
// run them without the golang-migrate CLI or the repository on disk (e.g.
// from inside a container image).
package migrations

import "embed"

// FS holds every *.sql migration.
//
//go:embed *.sql
var FS embed.FS
