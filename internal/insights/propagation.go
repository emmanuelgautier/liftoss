// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// Propagation statuses.
const (
	StatusUpToDate = "up_to_date"
	StatusBehind   = "behind"
	StatusAhead    = "ahead"
	StatusUnknown  = "unknown"
)

// Channel is one distribution's latest version compared with the reference.
type Channel struct {
	DistributionID  uuid.UUID  `json:"distribution_id"`
	Registry        string     `json:"registry"`
	Identifier      string     `json:"identifier"`
	LatestVersion   string     `json:"latest_version"`
	LatestVersionAt *time.Time `json:"latest_version_at"`
	Status          string     `json:"status"`
	Lag             string     `json:"lag"`
}

// Propagation compares every channel with the latest GitHub release.
type Propagation struct {
	ReferenceVersion string     `json:"reference_version"`
	ReferenceAt      *time.Time `json:"reference_at"`
	Channels         []Channel  `json:"channels"`
}

// BuildPropagation computes release propagation.
func BuildPropagation(ctx context.Context, v storage.ProjectView, now time.Time) (Propagation, error) {
	dists, err := v.Distributions(ctx)
	if err != nil {
		return Propagation{}, err
	}
	ls, err := v.LatestListings(ctx)
	if err != nil {
		return Propagation{}, err
	}
	byID := map[uuid.UUID]storage.Listing{}
	for _, l := range ls {
		byID[l.DistributionID] = l
	}
	out := Propagation{Channels: []Channel{}}
	for _, d := range dists {
		if d.Registry == string(connectors.GitHub) && d.Enabled {
			if l, ok := byID[d.ID]; ok {
				out.ReferenceVersion, out.ReferenceAt = l.LatestVersion, l.LatestVersionAt
			}
		}
	}
	for _, d := range dists {
		if d.Registry == string(connectors.GitHub) || !d.Enabled {
			continue
		}
		c := Channel{DistributionID: d.ID, Registry: d.Registry, Identifier: d.Identifier, Status: StatusUnknown}
		if l, ok := byID[d.ID]; ok {
			c.LatestVersion, c.LatestVersionAt = l.LatestVersion, l.LatestVersionAt
		}
		c.Status, c.Lag = compare(out.ReferenceVersion, out.ReferenceAt, c.LatestVersion, c.LatestVersionAt, now)
		out.Channels = append(out.Channels, c)
	}
	return out, nil
}

func compare(ref string, refAt *time.Time, got string, gotAt *time.Time, now time.Time) (string, string) {
	if ref == "" || got == "" {
		return StatusUnknown, ""
	}
	r, ok1 := version.Parse(ref)
	g, ok2 := version.Parse(got)
	if !ok1 || !ok2 {
		if version.Same(ref, got) {
			return StatusUpToDate, ""
		}
		return StatusUnknown, ""
	}
	switch version.Compare(g, r) {
	case 0:
		if refAt != nil && gotAt != nil {
			if d := gotAt.Sub(*refAt); d > 0 {
				return StatusUpToDate, "published " + human(d) + " after the GitHub release"
			}
		}
		return StatusUpToDate, ""
	case -1:
		if refAt != nil {
			return StatusBehind, fmt.Sprintf("%s missing for %s", ref, human(now.Sub(*refAt)))
		}
		return StatusBehind, ref + " missing"
	default:
		return StatusAhead, "newer than the latest GitHub release"
	}
}

func human(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour")
	default:
		return plural(int(d/(24*time.Hour)), "day")
	}
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
