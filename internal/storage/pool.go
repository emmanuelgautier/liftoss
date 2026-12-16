// SPDX-License-Identifier: AGPL-3.0-only

// Package storage is liftoss's Postgres layer (pgx v5).
//
// Tenant isolation is structural: every request-path query is a method that
// takes a WorkspaceScope (or, on the public server, a PublicScope), and
// neither can be built from unvalidated input. The only queries that run
// without one are, by design:
//
//   - Identity: resolves an API key or OIDC identity to its workspace(s);
//     it is how a WorkspaceScope gets built in the first place.
//   - JobQueue: claims due jobs across workspaces for the worker, which then
//     builds a WorkspaceScope from the claimed job's workspace_id.
//   - Operator: the operator CLI (workspace, member, apikey commands).
//   - ResolvePublicProject: finds a project marked public and returns the
//     PublicScope the public server is restricted to.
package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emmanuelgautier/liftoss/internal/config"
)

// Sentinel errors returned by query methods.
var (
	ErrNotFound  = errors.New("storage: not found")
	ErrConflict  = errors.New("storage: already exists")
	ErrForbidden = errors.New("storage: role does not allow this")
	// ErrInvalid is a value the schema rejects (check constraint).
	ErrInvalid = errors.New("storage: invalid value")
)

// NewPool opens a pgx pool. Each long-lived process opens its own (see
// docs/architecture.md), named by app so it shows up in pg_stat_activity.
func NewPool(ctx context.Context, dsn string, pc config.PoolConfig, app string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: parse dsn: %w", err)
	}
	cfg.MaxConns = pc.MaxConns
	cfg.MinConns = pc.MinConns
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "liftoss-" + app
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("storage: open pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: ping: %w", err)
	}
	return pool, nil
}

// Store runs workspace-scoped queries. Every exported method takes a
// WorkspaceScope.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore wraps a pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Ping checks the database connection (used by /healthz).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// mapErr turns well-known Postgres errors into the package sentinels.
func mapErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return fmt.Errorf("%w: %s", ErrConflict, pgErr.ConstraintName)
		case "23503": // foreign_key_violation
			return fmt.Errorf("%w: %s", ErrNotFound, pgErr.ConstraintName)
		case "23514": // check_violation
			return fmt.Errorf("%w: %s", ErrInvalid, pgErr.ConstraintName)
		}
	}
	return err
}
