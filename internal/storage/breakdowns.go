// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Dimensions a daily metric can be split by.
const (
	DimCountry = "country"
	DimVersion = "version"
	DimOS      = "os"
	DimChannel = "channel"
)

// Dimensions lists them in display order.
var Dimensions = []string{DimCountry, DimVersion, DimOS, DimChannel}

// OtherKey is the key under which the series beyond the largest ones are
// summed, so a breakdown stays small and its parts still add up.
const OtherKey = "(other)"

// MaxBreakdownKeys is how many keys of a dimension are stored per
// collection, besides OtherKey.
const MaxBreakdownKeys = 30

// BreakdownPoint is one day's value of one key of a dimension.
type BreakdownPoint struct {
	Dimension string    `json:"dimension"`
	Key       string    `json:"key"`
	Day       time.Time `json:"day"`
	Value     int64     `json:"value"`
	Quality   Quality   `json:"quality"`
}

// BreakdownSeries is the daily values of one key of a dimension for one
// distribution.
type BreakdownSeries struct {
	DistributionID uuid.UUID
	Key            string
	Points         []DailyPoint
}

// UpsertBreakdown stores breakdown values published by a source.
func (s *Store) UpsertBreakdown(ctx context.Context, sc WorkspaceScope, distributionID uuid.UUID, metric string, points []BreakdownPoint) error {
	if err := sc.valid(); err != nil {
		return err
	}
	if len(points) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, p := range points {
		batch.Queue(`
			INSERT INTO daily_breakdowns (workspace_id, distribution_id, metric, dimension, key, day, value, quality)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (distribution_id, metric, dimension, key, day) DO UPDATE
			SET value = EXCLUDED.value, quality = EXCLUDED.quality, updated_at = now()`,
			sc.workspaceID, distributionID, metric, p.Dimension, truncate(p.Key, 200), p.Day.UTC().Format(time.DateOnly), p.Value, string(p.Quality))
	}
	return mapErr(s.pool.SendBatch(ctx, batch).Close())
}

// Breakdowns returns a metric split by one dimension for every
// distribution of a project between from and to (inclusive).
func (s *Store) Breakdowns(ctx context.Context, sc WorkspaceScope, projectID uuid.UUID, metric, dimension string, from, to time.Time) ([]BreakdownSeries, error) {
	if err := sc.valid(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT b.distribution_id, b.key, b.day, b.value, b.quality
		FROM daily_breakdowns b JOIN distributions d ON d.id = b.distribution_id AND d.workspace_id = b.workspace_id
		WHERE b.workspace_id = $1 AND d.project_id = $2 AND b.metric = $3 AND b.dimension = $4 AND b.day BETWEEN $5::date AND $6::date
		ORDER BY b.distribution_id, b.key, b.day`, sc.workspaceID, projectID, metric, dimension, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BreakdownSeries
	for rows.Next() {
		var id uuid.UUID
		var key string
		var p DailyPoint
		if err := rows.Scan(&id, &key, &p.Day, &p.Value, &p.Quality); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].DistributionID != id || out[n-1].Key != key {
			out = append(out, BreakdownSeries{DistributionID: id, Key: key})
		}
		out[len(out)-1].Points = append(out[len(out)-1].Points, p)
	}
	return out, rows.Err()
}
