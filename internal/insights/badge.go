// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Badge is what a badge shows.
type Badge struct {
	Label   string
	Message string
	Color   string
}

// Badge colors.
const (
	ColorBlue = "#007ec6"
	ColorGrey = "#9f9f9f"
)

// CombinedBadge is "installs | 12.4k · 4 registries".
func CombinedBadge(ctx context.Context, v storage.ProjectView, now time.Time) (Badge, error) {
	d, err := load(ctx, v, now)
	if err != nil {
		return Badge{}, err
	}
	in := d.installs()
	reg := fmt.Sprintf("%d registries", in.registries)
	if in.registries == 1 {
		reg = "1 registry"
	}
	if !in.known {
		return Badge{Label: "installs", Message: "n/a · " + reg, Color: ColorGrey}, nil
	}
	return Badge{Label: "installs", Message: Compact(in.value) + " · " + reg, Color: ColorBlue}, nil
}

// AdoptionBadge is "adoption | ↑ 28%": the adoption index against the
// project's own history. Within 2% of the usual level it reads "steady".
func AdoptionBadge(ctx context.Context, v storage.ProjectView, now time.Time) (Badge, error) {
	a, err := BuildAdoption(ctx, v, now)
	if err != nil {
		return Badge{}, err
	}
	if a.Index == nil {
		return Badge{Label: "adoption", Message: "n/a", Color: ColorGrey}, nil
	}
	b := Badge{Label: "adoption", Color: ColorBlue}
	switch change := *a.Index - 100; {
	case math.Abs(change) < 2:
		b.Message = "steady"
	case change > 0:
		b.Message = fmt.Sprintf("↑ %.0f%%", change)
	default:
		b.Message = fmt.Sprintf("↓ %.0f%%", -change)
	}
	if a.Quality != storage.QualityComplete {
		b.Message += " (" + string(a.Quality) + ")"
	}
	return b, nil
}

// RegistryBadge is one channel's headline number. ok is false when the
// project has no enabled distribution on the registry.
func RegistryBadge(ctx context.Context, v storage.ProjectView, registry string, now time.Time) (Badge, bool, error) {
	d, err := load(ctx, v, now)
	if err != nil {
		return Badge{}, false, err
	}
	for _, dist := range d.dists {
		if dist.Registry != registry || !dist.Enabled {
			continue
		}
		card := d.card(dist)
		want := map[connectors.Registry]struct{ metric, label string }{
			connectors.GitHub:    {metric.Stars, "stars"},
			connectors.NPM:       {KeyDownloads30, "npm downloads/month"},
			connectors.PyPI:      {KeyDownloads30, "pypi downloads/month"},
			connectors.DockerHub: {metric.DownloadsTotal, "docker pulls"},
			connectors.Go:        {metric.DependentPkgs, "go dependents"},
			connectors.Homebrew:  {KeyDownloads30, "homebrew installs/month"},
			connectors.Crates:    {metric.DownloadsTotal, "crates downloads"},
			connectors.NuGet:     {metric.DownloadsTotal, "nuget downloads"},
			connectors.GHCR:      {"", "ghcr"},
		}[connectors.Registry(registry)]
		b := Badge{Label: want.label, Message: "n/a", Color: ColorGrey}
		for _, m := range card.Metrics {
			if m.Metric == want.metric && m.Value != nil {
				b.Message, b.Color = Compact(*m.Value), ColorBlue
			}
		}
		// Channels without counts (GHCR, Homebrew taps) show their latest
		// version rather than "n/a".
		if b.Color == ColorGrey && card.LatestVersion != "" {
			b = Badge{Label: registry, Message: card.LatestVersion, Color: ColorBlue}
		}
		return b, true, nil
	}
	return Badge{}, false, nil
}

// Compact formats 12400 as "12.4k" and 3200000 as "3.2M".
func Compact(n int64) string {
	abs := math.Abs(float64(n))
	for _, u := range []struct {
		div    float64
		suffix string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "k"}} {
		if abs >= u.div {
			v := float64(n) / u.div
			s := strconv.FormatFloat(math.Floor(v*10)/10, 'f', 1, 64)
			if v >= 100 {
				s = strconv.FormatFloat(math.Floor(v), 'f', 0, 64)
			}
			if len(s) > 2 && s[len(s)-2:] == ".0" {
				s = s[:len(s)-2]
			}
			return s + u.suffix
		}
	}
	return strconv.FormatInt(n, 10)
}
