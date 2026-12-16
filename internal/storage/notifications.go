// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Channel is a notification channel's metadata. The sealed target (URL and
// signing secret) is only ever read through SealedChannels, by the worker.
type Channel struct {
	ID     uuid.UUID `json:"id"`
	Kind   string    `json:"kind"`
	Name   string    `json:"name"`
	Host   string    `json:"host"`
	Events []string  `json:"events"`
	// ProjectIDs limits the channel to these projects (empty: all).
	ProjectIDs    []uuid.UUID `json:"projects"`
	Enabled       bool        `json:"enabled"`
	CreatedBy     string      `json:"created_by"`
	CreatedAt     time.Time   `json:"created_at"`
	LastAttemptAt *time.Time  `json:"last_attempt_at"`
	LastStatus    string      `json:"last_status"`
}

const channelColumns = `id, kind, name, host, events, project_ids, enabled, created_by, created_at, last_attempt_at, last_status`

func scanChannel(r pgx.Row) (Channel, error) {
	var c Channel
	err := r.Scan(&c.ID, &c.Kind, &c.Name, &c.Host, &c.Events, &c.ProjectIDs, &c.Enabled, &c.CreatedBy, &c.CreatedAt, &c.LastAttemptAt, &c.LastStatus)
	if c.ProjectIDs == nil {
		c.ProjectIDs = []uuid.UUID{}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	return c, err
}

// CreateChannel stores a channel with its sealed target. Owners only.
func (s *Store) CreateChannel(ctx context.Context, sc WorkspaceScope, c Channel, sealed Sealed) (Channel, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Channel{}, err
	}
	out, err := scanChannel(s.pool.QueryRow(ctx, `
		INSERT INTO notification_channels (workspace_id, kind, name, host, events, project_ids, key_id, wrapped_key, ciphertext, created_by)
		VALUES ($1, $2, $3, $4, $5, $10, $6, $7, $8, $9)
		RETURNING `+channelColumns,
		sc.workspaceID, c.Kind, c.Name, c.Host, c.Events, sealed.KeyID, sealed.WrappedKey, sealed.Ciphertext, sc.actor, nonNil(c.ProjectIDs)))
	if err != nil {
		return Channel{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "notification_channel.create", "notification_channel", out.ID.String(),
		map[string]any{"kind": out.Kind, "name": out.Name, "host": out.Host, "events": out.Events, "projects": len(out.ProjectIDs)})
}

// ListChannels lists channels. Owners only (they are where alerts go).
func (s *Store) ListChannels(ctx context.Context, sc WorkspaceScope) ([]Channel, error) {
	if err := sc.Require(role.Owner); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+channelColumns+` FROM notification_channels WHERE workspace_id = $1 ORDER BY created_at`, sc.workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Channel, error) { return scanChannel(r) })
}

// ChannelPatch holds the fields of a channel that can change; nil leaves a
// field unchanged. An empty ProjectIDs (not nil) means every project.
type ChannelPatch struct {
	Enabled    *bool
	Events     []string
	ProjectIDs *[]uuid.UUID
}

// UpdateChannel changes a channel's state, events or projects. Owners only.
func (s *Store) UpdateChannel(ctx context.Context, sc WorkspaceScope, id uuid.UUID, p ChannelPatch) (Channel, error) {
	if err := sc.Require(role.Owner); err != nil {
		return Channel{}, err
	}
	var projects []uuid.UUID
	if p.ProjectIDs != nil {
		projects = nonNil(*p.ProjectIDs)
	}
	out, err := scanChannel(s.pool.QueryRow(ctx, `
		UPDATE notification_channels SET enabled = COALESCE($3, enabled), events = COALESCE($4, events), project_ids = COALESCE($5, project_ids)
		WHERE workspace_id = $1 AND id = $2 RETURNING `+channelColumns, sc.workspaceID, id, p.Enabled, p.Events, projects))
	if err != nil {
		return Channel{}, mapErr(err)
	}
	return out, s.Audit(ctx, sc, "notification_channel.update", "notification_channel", id.String(),
		map[string]any{"enabled": out.Enabled, "events": out.Events, "projects": len(out.ProjectIDs)})
}

func nonNil(v []uuid.UUID) []uuid.UUID {
	if v == nil {
		return []uuid.UUID{}
	}
	return v
}

// DeleteChannel removes a channel. Owners only.
func (s *Store) DeleteChannel(ctx context.Context, sc WorkspaceScope, id uuid.UUID) error {
	if err := sc.Require(role.Owner); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM notification_channels WHERE workspace_id = $1 AND id = $2`, sc.workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.Audit(ctx, sc, "notification_channel.delete", "notification_channel", id.String(), nil)
}

// SealedChannel is a channel with its sealed target, for the worker.
type SealedChannel struct {
	Channel
	Sealed Sealed
}

// SealedChannels returns the enabled channels that receive event for
// project (any project when project is nil; a channel limited to other
// projects is left out). With id, it returns that channel whatever its
// subscriptions, to test it. Only the worker calls it; the API never does.
func (s *Store) SealedChannels(ctx context.Context, sc WorkspaceScope, event string, id, project *uuid.UUID) ([]SealedChannel, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+channelColumns+`, key_id, wrapped_key, ciphertext FROM notification_channels
		WHERE workspace_id = $1 AND ($2::uuid IS NULL OR id = $2)
		  AND ($2::uuid IS NOT NULL OR (enabled AND $3 = ANY(events)
		       AND ($4::uuid IS NULL OR cardinality(project_ids) = 0 OR $4 = ANY(project_ids))))
		ORDER BY created_at`, sc.workspaceID, id, event, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SealedChannel, error) {
		var c SealedChannel
		err := r.Scan(&c.ID, &c.Kind, &c.Name, &c.Host, &c.Events, &c.ProjectIDs, &c.Enabled, &c.CreatedBy, &c.CreatedAt, &c.LastAttemptAt, &c.LastStatus,
			&c.Sealed.KeyID, &c.Sealed.WrappedKey, &c.Sealed.Ciphertext)
		return c, err
	})
}

// RecordChannelAttempt stores the outcome of the last delivery: a short,
// safe status ("ok", "HTTP 404"), never a URL.
func (s *Store) RecordChannelAttempt(ctx context.Context, sc WorkspaceScope, id uuid.UUID, status string) error {
	if err := sc.valid(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE notification_channels SET last_attempt_at = now(), last_status = $3 WHERE workspace_id = $1 AND id = $2`,
		sc.workspaceID, id, truncate(status, 100))
	return err
}

// ProjectEvent is something that happened to a project and was recorded
// once: a milestone crossed, a security alert opened.
type ProjectEvent struct {
	ID         int64           `json:"id"`
	Key        string          `json:"key"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	Detail     json.RawMessage `json:"detail"`
	OccurredAt time.Time       `json:"occurred_at"`
	// Announced is false for events recorded silently.
	Announced bool `json:"announced"`
}

// RecordProjectEvent records an event once. It returns true when the event
// is new (so the caller announces it), false when the key already exists.
func (s *Store) RecordProjectEvent(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, key, kind, title string, detail any, announced bool) (bool, error) {
	if err := sc.valid(); err != nil {
		return false, err
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO project_events (workspace_id, project_id, key, kind, title, detail, announced)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (project_id, key) DO NOTHING`,
		sc.workspaceID, projectID, key, kind, truncate(title, 300), b, announced)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

// ListProjectEvents lists a project's announced events, newest first.
func (s *Store) ListProjectEvents(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, limit int) ([]ProjectEvent, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	limit = max(1, min(limit, 200))
	rows, err := s.pool.Query(ctx, `
		SELECT id, key, kind, title, detail, occurred_at, announced FROM project_events
		WHERE workspace_id = $1 AND project_id = $2 AND announced ORDER BY occurred_at DESC, id DESC LIMIT $3`, sc.workspaceID, projectID, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProjectEvent, error) {
		var e ProjectEvent
		err := r.Scan(&e.ID, &e.Key, &e.Kind, &e.Title, &e.Detail, &e.OccurredAt, &e.Announced)
		return e, err
	})
	if out == nil {
		out = []ProjectEvent{}
	}
	return out, err
}

// ClaimNotificationRun records that a scheduled run (a digest, a health
// check) is being done for the workspace. It returns false when it already
// was: a run happens once per key, even when its job is queued twice.
func (s *Store) ClaimNotificationRun(ctx context.Context, sc WorkspaceScope, key string) (bool, error) {
	if err := sc.valid(); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO notification_runs (workspace_id, key) VALUES ($1, $2) ON CONFLICT DO NOTHING`, sc.workspaceID, key)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// FailingDistribution is a distribution that could not be collected for a
// while.
type FailingDistribution struct {
	ProjectID uuid.UUID
	Distribution
	// Since is the last successful collection, or the day it was added.
	Since time.Time
}

// ListFailingDistributions lists the enabled distributions whose last
// collection failed and whose last success (or creation) is older than
// since.
func (s *Store) ListFailingDistributions(ctx context.Context, sc WorkspaceScope, since time.Time) ([]FailingDistribution, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+distributionColumns+`, COALESCE(last_collected_at, created_at)
		FROM distributions
		WHERE workspace_id = $1 AND enabled AND last_error <> '' AND COALESCE(last_collected_at, created_at) < $2
		ORDER BY project_id, registry, identifier`, sc.workspaceID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FailingDistribution, error) {
		var f FailingDistribution
		d := &f.Distribution
		err := r.Scan(&d.ID, &d.ProjectID, &d.Registry, &d.Identifier, &d.DiscoveredFrom, &d.Confidence, &d.Enabled, &d.CredentialID,
			&d.NextCollectAt, &d.LastCollectedAt, &d.LastError, &d.BackfilledAt, &d.CreatedAt, &f.Since)
		f.ProjectID = d.ProjectID
		return f, err
	})
}
