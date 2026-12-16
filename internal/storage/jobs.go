// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Job kinds.
const (
	JobCollect  = "collect"  // payload: {"distribution_id"}
	JobBackfill = "backfill" // payload: {"distribution_id"}
	JobVerify   = "verify"   // payload: {"project_id"}
	// JobNotifyTest sends a test message to a channel; payload: {"channel_id"}.
	JobNotifyTest = "notify_test"
	// JobNotifyRun is a scheduled notification run; payload: {"event","key"}.
	JobNotifyRun = "notify_run"
)

// Job is a unit of worker work.
type Job struct {
	ID          int64           `json:"id"`
	WorkspaceID uuid.UUID       `json:"workspace_id"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"max_attempts"`
}

// Enqueue adds a job to the scoped workspace. With a dedupe key, a job is
// not added while another with the same key is queued or running; the
// returned bool says whether it was added.
func (s *Store) Enqueue(ctx context.Context, sc WorkspaceScope, kind string, payload any, dedupeKey string, runAt time.Time, maxAttempts int) (bool, error) {
	if err := sc.valid(); err != nil {
		return false, err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	var dk *string
	if dedupeKey != "" {
		dk = &dedupeKey
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO jobs (workspace_id, kind, payload, run_at, max_attempts, dedupe_key)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (dedupe_key) WHERE status IN ('queued', 'running') AND dedupe_key IS NOT NULL DO NOTHING`,
		sc.workspaceID, kind, b, runAt, maxAttempts, dk)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// JobQueue is the worker's cross-workspace view of the jobs table. Each job
// it hands out carries its workspace_id, from which the worker builds the
// WorkspaceScope that every other query of the job uses.
type JobQueue struct{ pool *pgxpool.Pool }

// NewJobQueue wraps a pool.
func NewJobQueue(pool *pgxpool.Pool) *JobQueue { return &JobQueue{pool: pool} }

// Claim locks up to n due jobs for workerID. A running job whose lock
// expired (crashed worker) is claimable again.
func (q *JobQueue) Claim(ctx context.Context, workerID string, n int, lockTTL time.Duration) ([]Job, error) {
	rows, err := q.pool.Query(ctx, `
		UPDATE jobs j SET status = 'running', locked_by = $1, locked_until = now() + $3::interval, attempts = j.attempts + 1
		FROM (
			SELECT jobs.id FROM jobs JOIN workspaces w ON w.id = jobs.workspace_id
			WHERE w.status = 'active' AND jobs.run_at <= now()
			  AND (jobs.status = 'queued' OR (jobs.status = 'running' AND jobs.locked_until < now()))
			ORDER BY jobs.run_at
			LIMIT $2
			FOR UPDATE OF jobs SKIP LOCKED
		) due
		WHERE j.id = due.id
		RETURNING j.id, j.workspace_id, j.kind, j.payload, j.attempts, j.max_attempts`,
		workerID, n, lockTTL.String())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) {
		var j Job
		err := r.Scan(&j.ID, &j.WorkspaceID, &j.Kind, &j.Payload, &j.Attempts, &j.MaxAttempts)
		return j, err
	})
}

// Complete marks a job done.
func (q *JobQueue) Complete(ctx context.Context, id int64, workerID string) error {
	_, err := q.pool.Exec(ctx, `UPDATE jobs SET status = 'done', finished_at = now(), locked_until = NULL, last_error = ''
		WHERE id = $1 AND locked_by = $2`, id, workerID)
	return err
}

// Fail records an error. The job is retried at retryAt unless it has used
// its attempts, in which case it is marked failed.
func (q *JobQueue) Fail(ctx context.Context, id int64, workerID, msg string, retryAt time.Time) error {
	_, err := q.pool.Exec(ctx, `
		UPDATE jobs SET last_error = $3, locked_until = NULL,
			status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
			finished_at = CASE WHEN attempts >= max_attempts THEN now() ELSE NULL END,
			run_at = $4
		WHERE id = $1 AND locked_by = $2`, id, workerID, truncate(msg, 1000), retryAt)
	return err
}

// EnqueueDueCollections queues a collect job for every enabled distribution
// whose next_collect_at has passed, and a backfill job for each one that
// supports backfill and has none yet. It returns how many jobs were added.
func (q *JobQueue) EnqueueDueCollections(ctx context.Context, maxAttempts int, backfillRegistries []string) (int64, error) {
	tag, err := q.pool.Exec(ctx, `
		INSERT INTO jobs (workspace_id, kind, payload, max_attempts, dedupe_key)
		SELECT d.workspace_id, 'collect', jsonb_build_object('distribution_id', d.id), $1, 'collect:' || d.id
		FROM distributions d JOIN workspaces w ON w.id = d.workspace_id
		WHERE d.enabled AND d.next_collect_at <= now() AND w.status = 'active'
		ON CONFLICT (dedupe_key) WHERE status IN ('queued', 'running') AND dedupe_key IS NOT NULL DO NOTHING`, maxAttempts)
	if err != nil {
		return 0, err
	}
	n := tag.RowsAffected()
	tag, err = q.pool.Exec(ctx, `
		INSERT INTO jobs (workspace_id, kind, payload, max_attempts, dedupe_key)
		SELECT d.workspace_id, 'backfill', jsonb_build_object('distribution_id', d.id), $1, 'backfill:' || d.id
		FROM distributions d JOIN workspaces w ON w.id = d.workspace_id
		WHERE d.enabled AND d.backfilled_at IS NULL AND d.registry = ANY($2) AND w.status = 'active'
		  AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.dedupe_key = 'backfill:' || d.id AND j.status = 'failed')
		ON CONFLICT (dedupe_key) WHERE status IN ('queued', 'running') AND dedupe_key IS NOT NULL DO NOTHING`,
		maxAttempts, backfillRegistries)
	if err != nil {
		return n, err
	}
	return n + tag.RowsAffected(), nil
}

// EnqueueNotificationRun queues a scheduled notification run (kind
// notify_run) for every active workspace that has an enabled channel
// subscribed to event and has not done the run identified by key yet.
func (q *JobQueue) EnqueueNotificationRun(ctx context.Context, event, key string) (int64, error) {
	tag, err := q.pool.Exec(ctx, `
		INSERT INTO jobs (workspace_id, kind, payload, max_attempts, dedupe_key)
		SELECT DISTINCT c.workspace_id, 'notify_run', jsonb_build_object('event', $1::text, 'key', $2::text), 2, 'notify_run:' || c.workspace_id || ':' || $2::text
		FROM notification_channels c JOIN workspaces w ON w.id = c.workspace_id
		WHERE c.enabled AND w.status = 'active' AND $1 = ANY(c.events)
		  AND NOT EXISTS (SELECT 1 FROM notification_runs r WHERE r.workspace_id = c.workspace_id AND r.key = $2)
		ON CONFLICT (dedupe_key) WHERE status IN ('queued', 'running') AND dedupe_key IS NOT NULL DO NOTHING`, event, key)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// PruneFinished deletes finished jobs older than age.
func (q *JobQueue) PruneFinished(ctx context.Context, age time.Duration) (int64, error) {
	tag, err := q.pool.Exec(ctx, `DELETE FROM jobs WHERE status IN ('done', 'failed') AND finished_at < now() - $1::interval`, age.String())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// FailNow marks a job failed regardless of attempts left (permanent errors).
func (q *JobQueue) FailNow(ctx context.Context, id int64, workerID string) error {
	_, err := q.pool.Exec(ctx, `UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1 AND locked_by = $2`, id, workerID)
	return err
}
