// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emmanuelgautier/liftoss/internal/role"
)

// Quality says how much a number can be trusted.
type Quality string

// Quality values (see docs/architecture.md, "Data quality").
const (
	QualityComplete    Quality = "complete"
	QualityPartial     Quality = "partial"
	QualityEstimated   Quality = "estimated"
	QualityUnavailable Quality = "unavailable"
)

// Snapshot is one fetched value.
type Snapshot struct {
	Metric    string    `json:"metric"`
	Value     int64     `json:"value"`
	FetchedAt time.Time `json:"fetched_at"`
	Quality   Quality   `json:"quality"`
	// Source is "registry" or "ecosystems".
	Source string `json:"source"`
}

// DailyPoint is one day's value of a metric.
type DailyPoint struct {
	Day     time.Time `json:"day"`
	Value   int64     `json:"value"`
	Quality Quality   `json:"quality"`
}

// Listing is a distribution's normalized metadata at one point in time.
type Listing struct {
	DistributionID  uuid.UUID       `json:"distribution_id"`
	FetchedAt       time.Time       `json:"fetched_at"`
	LatestVersion   string          `json:"latest_version"`
	LatestVersionAt *time.Time      `json:"latest_version_at"`
	Data            json.RawMessage `json:"data"`
}

// InsertSnapshots stores fetched values for a distribution.
func (s *Store) InsertSnapshots(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, snaps []Snapshot) error {
	if err := sc.valid(); err != nil {
		return err
	}
	if len(snaps) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, sn := range snaps {
		if sn.Source == "" {
			sn.Source = "registry"
		}
		at := sn.FetchedAt
		if at.IsZero() {
			at = time.Now()
		}
		batch.Queue(`INSERT INTO snapshots (workspace_id, distribution_id, metric, value, fetched_at, quality, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, sc.workspaceID, distributionID, sn.Metric, sn.Value, at, string(sn.Quality), sn.Source)
	}
	return mapErr(s.pool.SendBatch(ctx, batch).Close())
}

// UpsertNativeDaily stores per-day values published by a source (npm,
// pypistats, GitHub traffic). Native values replace derived ones.
func (s *Store) UpsertNativeDaily(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, metric string, points []DailyPoint) error {
	if err := sc.valid(); err != nil {
		return err
	}
	if len(points) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, p := range points {
		batch.Queue(`
			INSERT INTO daily_metrics (workspace_id, distribution_id, metric, day, value, quality, source)
			VALUES ($1, $2, $3, $4, $5, $6, 'native')
			ON CONFLICT (distribution_id, metric, day) DO UPDATE
			SET value = EXCLUDED.value, quality = EXCLUDED.quality, source = 'native', updated_at = now()`,
			sc.workspaceID, distributionID, metric, p.Day.UTC().Format(time.DateOnly), p.Value, string(p.Quality))
	}
	return mapErr(s.pool.SendBatch(ctx, batch).Close())
}

// InsertNativeDailyIfAbsent stores history for days that have no value yet
// and never changes a day that has one: a backfill from a second source must
// not overwrite what the registry itself published. It returns how many days
// were added. Maintainers and owners; the write is audited.
func (s *Store) InsertNativeDailyIfAbsent(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, metric, source string, points []DailyPoint) (int, error) {
	if err := sc.Require(role.Maintainer); err != nil {
		return 0, err
	}
	if len(points) == 0 {
		return 0, nil
	}
	batch := &pgx.Batch{}
	for _, p := range points {
		batch.Queue(`
			INSERT INTO daily_metrics (workspace_id, distribution_id, metric, day, value, quality, source)
			SELECT $1, d.id, $3, $4, $5, $6, 'native' FROM distributions d WHERE d.id = $2 AND d.workspace_id = $1
			ON CONFLICT (distribution_id, metric, day) DO NOTHING`,
			sc.workspaceID, distributionID, metric, p.Day.UTC().Format(time.DateOnly), p.Value, string(p.Quality))
	}
	res := s.pool.SendBatch(ctx, batch)
	added := 0
	for range points {
		tag, err := res.Exec()
		if err != nil {
			_ = res.Close()
			return 0, mapErr(err)
		}
		added += int(tag.RowsAffected())
	}
	if err := res.Close(); err != nil {
		return 0, mapErr(err)
	}
	return added, s.Audit(ctx, sc, "backfill."+source, "distribution", distributionID.String(), map[string]any{"metric": metric, "days_added": added})
}

// EarliestDaily returns the first day a distribution has a value for a
// metric.
func (s *Store) EarliestDaily(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, metric string) (time.Time, bool, error) {
	if err := sc.valid(); err != nil {
		return time.Time{}, false, err
	}
	var d *time.Time
	err := s.pool.QueryRow(ctx, `SELECT min(day) FROM daily_metrics WHERE workspace_id = $1 AND distribution_id = $2 AND metric = $3`,
		sc.workspaceID, distributionID, metric).Scan(&d)
	if err != nil || d == nil {
		return time.Time{}, false, err
	}
	return *d, true, nil
}

// DeriveDaily turns a cumulative counter's snapshots into daily deltas
// (stored under dailyMetric), from the last snapshot of each UTC day. A delta
// spanning several days (missed collections) lands on the later day as
// "partial"; a negative delta (counter reset, deleted release asset) is
// stored as 0 and "estimated". Native values are never overwritten.
func (s *Store) DeriveDaily(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, cumulativeMetric, dailyMetric string, since time.Time) error {
	if err := sc.valid(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		WITH last_per_day AS (
			SELECT DISTINCT ON (day) day, value
			FROM (
				SELECT (fetched_at AT TIME ZONE 'UTC')::date AS day, value, fetched_at
				FROM snapshots
				WHERE workspace_id = $1 AND distribution_id = $2 AND metric = $3
				  AND quality <> 'unavailable' AND fetched_at >= $5::timestamptz - interval '2 days'
			) s
			ORDER BY day, fetched_at DESC
		), deltas AS (
			SELECT day, value - lag(value) OVER w AS delta, day - lag(day) OVER w AS gap
			FROM last_per_day WINDOW w AS (ORDER BY day)
		)
		INSERT INTO daily_metrics (workspace_id, distribution_id, metric, day, value, quality, source)
		SELECT $1, $2, $4, day, greatest(delta, 0),
		       CASE WHEN delta < 0 THEN 'estimated' WHEN gap = 1 THEN 'complete' ELSE 'partial' END,
		       'derived'
		FROM deltas WHERE delta IS NOT NULL AND day >= $5::date
		ON CONFLICT (distribution_id, metric, day) DO UPDATE
		SET value = EXCLUDED.value, quality = EXCLUDED.quality, updated_at = now()
		WHERE daily_metrics.source = 'derived'`,
		sc.workspaceID, distributionID, cumulativeMetric, dailyMetric, since)
	return err
}

// LatestSnapshots returns the newest snapshot of every metric of every
// distribution of a project, keyed by distribution.
func (s *Store) LatestSnapshots(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) (map[uuid.UUID][]Snapshot, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	return latestSnapshots(ctx, s.pool, sc.workspaceID, projectID)
}

func latestSnapshots(ctx context.Context, q pgxQuerier, workspaceID, projectID uuid.UUID) (map[uuid.UUID][]Snapshot, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (s.distribution_id, s.metric, s.source)
		       s.distribution_id, s.metric, s.value, s.fetched_at, s.quality, s.source
		FROM snapshots s JOIN distributions d ON d.id = s.distribution_id AND d.workspace_id = s.workspace_id
		WHERE s.workspace_id = $1 AND d.project_id = $2
		ORDER BY s.distribution_id, s.metric, s.source, s.fetched_at DESC`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]Snapshot{}
	for rows.Next() {
		var id uuid.UUID
		var sn Snapshot
		if err := rows.Scan(&id, &sn.Metric, &sn.Value, &sn.FetchedAt, &sn.Quality, &sn.Source); err != nil {
			return nil, err
		}
		out[id] = append(out[id], sn)
	}
	return out, rows.Err()
}

// DailySeries returns a metric's daily values for every distribution of a
// project between from and to (inclusive), keyed by distribution.
func (s *Store) DailySeries(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	return dailySeries(ctx, s.pool, sc.workspaceID, projectID, metric, from, to)
}

func dailySeries(ctx context.Context, q pgxQuerier, workspaceID, projectID uuid.UUID, metric string, from, to time.Time) (map[uuid.UUID][]DailyPoint, error) {
	rows, err := q.Query(ctx, `
		SELECT m.distribution_id, m.day, m.value, m.quality
		FROM daily_metrics m JOIN distributions d ON d.id = m.distribution_id AND d.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND d.project_id = $2 AND m.metric = $3 AND m.day BETWEEN $4::date AND $5::date
		ORDER BY m.distribution_id, m.day`, workspaceID, projectID, metric, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]DailyPoint{}
	for rows.Next() {
		var id uuid.UUID
		var p DailyPoint
		if err := rows.Scan(&id, &p.Day, &p.Value, &p.Quality); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// DailyTotal is the sum of a distribution's daily values and the first day
// they cover.
type DailyTotal struct {
	Sum      int64     `json:"sum"`
	Since    time.Time `json:"since"`
	Days     int       `json:"days"`
	Complete bool      `json:"complete"`
}

// DailyTotals sums a metric's daily values per distribution of a project.
func (s *Store) DailyTotals(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, metric string) (map[uuid.UUID]DailyTotal, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	return dailyTotals(ctx, s.pool, sc.workspaceID, projectID, metric)
}

func dailyTotals(ctx context.Context, q pgxQuerier, workspaceID, projectID uuid.UUID, metric string) (map[uuid.UUID]DailyTotal, error) {
	rows, err := q.Query(ctx, `
		SELECT m.distribution_id, sum(m.value), min(m.day), count(*), bool_and(m.quality = 'complete')
		FROM daily_metrics m JOIN distributions d ON d.id = m.distribution_id AND d.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND d.project_id = $2 AND m.metric = $3
		GROUP BY m.distribution_id`, workspaceID, projectID, metric)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]DailyTotal{}
	for rows.Next() {
		var id uuid.UUID
		var t DailyTotal
		if err := rows.Scan(&id, &t.Sum, &t.Since, &t.Days, &t.Complete); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// RecordListing stores a distribution's normalized metadata if it changed
// since the last stored listing. It reports whether a row was written.
func (s *Store) RecordListing(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, latestVersion string, latestAt *time.Time, data any) (bool, error) {
	if err := sc.valid(); err != nil {
		return false, err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	h := sha256.New()
	h.Write([]byte(latestVersion))
	h.Write([]byte{0})
	h.Write(b)
	sum := h.Sum(nil)

	var last []byte
	err = s.pool.QueryRow(ctx, `SELECT content_hash FROM listing_snapshots WHERE workspace_id = $1 AND distribution_id = $2
		ORDER BY fetched_at DESC LIMIT 1`, sc.workspaceID, distributionID).Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if string(last) == string(sum) {
		return false, nil
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO listing_snapshots (workspace_id, distribution_id, content_hash, latest_version, latest_version_at, data)
		VALUES ($1, $2, $3, $4, $5, $6)`, sc.workspaceID, distributionID, sum, latestVersion, latestAt, b)
	return err == nil, mapErr(err)
}

// ListingHistory returns a distribution's listings fetched since a time,
// plus the last one fetched before it (the state at the start of the
// window), oldest first. Listings are only stored when they change, so
// this is the list of changes.
func (s *Store) ListingHistory(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, since time.Time) ([]Listing, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		(SELECT distribution_id, fetched_at, latest_version, latest_version_at, data FROM listing_snapshots
		 WHERE workspace_id = $1 AND distribution_id = $2 AND fetched_at < $3 ORDER BY fetched_at DESC LIMIT 1)
		UNION ALL
		(SELECT distribution_id, fetched_at, latest_version, latest_version_at, data FROM listing_snapshots
		 WHERE workspace_id = $1 AND distribution_id = $2 AND fetched_at >= $3 ORDER BY fetched_at LIMIT 500)
		ORDER BY fetched_at`, sc.workspaceID, distributionID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Listing, error) {
		var l Listing
		err := r.Scan(&l.DistributionID, &l.FetchedAt, &l.LatestVersion, &l.LatestVersionAt, &l.Data)
		return l, err
	})
}

// LatestListings returns the newest listing of every distribution of a project.
func (s *Store) LatestListings(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID) ([]Listing, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	return latestListings(ctx, s.pool, sc.workspaceID, projectID)
}

func latestListings(ctx context.Context, q pgxQuerier, workspaceID, projectID uuid.UUID) ([]Listing, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (l.distribution_id) l.distribution_id, l.fetched_at, l.latest_version, l.latest_version_at, l.data
		FROM listing_snapshots l JOIN distributions d ON d.id = l.distribution_id AND d.workspace_id = l.workspace_id
		WHERE l.workspace_id = $1 AND d.project_id = $2
		ORDER BY l.distribution_id, l.fetched_at DESC`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Listing, error) {
		var l Listing
		err := r.Scan(&l.DistributionID, &l.FetchedAt, &l.LatestVersion, &l.LatestVersionAt, &l.Data)
		return l, err
	})
}

type pgxQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}
