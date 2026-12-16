// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/notify"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Run is a scheduled notification run for a workspace.
type Run struct {
	// Event is the event type whose subscribers it concerns.
	Event string
	// Key identifies the run: it happens once per key and workspace.
	Key string
}

// DueRuns lists the runs that may be queued at now (UTC). The weekly digest
// is due on Monday from 08:00, the monthly one on the 1st from 08:00, each
// for 48 hours (a worker that was down on that morning still sends it, a
// channel added a week later does not get an old one), and the collection
// health check once a day. A run happens once per key even when queued
// again: see Store.ClaimNotificationRun.
func DueRuns(now time.Time) []Run {
	now = now.UTC()
	var out []Run
	monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 8, 0, 0, 0, time.UTC)
	if !now.Before(monday) && now.Before(monday.Add(48*time.Hour)) {
		y, w := monday.ISOWeek()
		out = append(out, Run{Event: notify.EventDigestWeekly, Key: fmt.Sprintf("%s:%d-W%02d", notify.EventDigestWeekly, y, w)})
	}
	first := time.Date(now.Year(), now.Month(), 1, 8, 0, 0, 0, time.UTC)
	if !now.Before(first) && now.Before(first.Add(48*time.Hour)) {
		out = append(out, Run{Event: notify.EventDigestMonthly, Key: notify.EventDigestMonthly + ":" + now.Format("2006-01")})
	}
	out = append(out, Run{Event: notify.EventCollectionFailing, Key: "failing:" + now.Format(time.DateOnly)})
	return out
}

// Run executes a scheduled run (job notify_run).
func (n *Notifier) Run(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) error {
	var raw struct {
		Event string `json:"event"`
		Key   string `json:"key"`
	}
	if err := json.Unmarshal(job.Payload, &raw); err != nil || raw.Event == "" || raw.Key == "" {
		return fmt.Errorf("%w: bad payload", ErrPermanent)
	}
	first, err := n.Store.ClaimNotificationRun(ctx, sc, raw.Key)
	if err != nil || !first {
		return err // already done
	}
	switch raw.Event {
	case notify.EventDigestWeekly:
		return n.Digest(ctx, sc, notify.EventDigestWeekly)
	case notify.EventDigestMonthly:
		return n.Digest(ctx, sc, notify.EventDigestMonthly)
	case notify.EventCollectionFailing:
		return n.CheckFailing(ctx, sc)
	}
	return fmt.Errorf("%w: unknown run %q", ErrPermanent, raw.Event)
}

// window is the period a digest covers and the one it is compared with.
type window struct {
	Label            string
	From, To         time.Time // inclusive days
	PrevFrom, PrevTo time.Time
	Days             int
	PrevDays         int
	Name             string
}

func digestWindow(event string, now time.Time) window {
	today := connectors.Day(now)
	if event == notify.EventDigestMonthly {
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
		from := first.AddDate(0, -1, 0)
		prevFrom := from.AddDate(0, -1, 0)
		w := window{Name: "Monthly digest", From: from, To: first.AddDate(0, 0, -1), PrevFrom: prevFrom, PrevTo: from.AddDate(0, 0, -1)}
		w.Days, w.PrevDays = days(w.From, w.To), days(w.PrevFrom, w.PrevTo)
		return w
	}
	to := today.AddDate(0, 0, -1)
	w := window{Name: "Weekly digest", From: to.AddDate(0, 0, -6), To: to, PrevFrom: to.AddDate(0, 0, -13), PrevTo: to.AddDate(0, 0, -7)}
	w.Days, w.PrevDays = days(w.From, w.To), days(w.PrevFrom, w.PrevTo)
	return w
}

func days(from, to time.Time) int { return int(to.Sub(from).Hours()/24) + 1 }

type digestChannel struct {
	Registry   string `json:"registry"`
	Identifier string `json:"identifier"`
	Current    int64  `json:"downloads"`
	Previous   int64  `json:"previous_downloads"`
	CurDays    int    `json:"days_tracked"`
	PrevDays   int    `json:"previous_days_tracked"`
}

type digestProject struct {
	ID       uuid.UUID       `json:"-"`
	Name     string          `json:"name"`
	Slug     string          `json:"slug"`
	Channels []digestChannel `json:"channels"`
	Releases []string        `json:"releases"`
	// Security counts open security findings by severity; Listing counts
	// open listing findings.
	Security map[string]int `json:"open_security_findings"`
	Listing  int            `json:"open_listing_findings"`
	// Adoption is the adoption index as of yesterday (nil when no channel
	// has enough history), with its quality.
	Adoption        *float64        `json:"adoption_index"`
	AdoptionQuality storage.Quality `json:"adoption_quality,omitempty"`
}

// Digest sends the period's summary to every channel subscribed to event,
// each with the projects it follows.
func (n *Notifier) Digest(ctx context.Context, sc storage.WorkspaceScope, event string) error {
	chs, err := n.Store.SealedChannels(ctx, sc, event, nil, nil)
	if err != nil || len(chs) == 0 {
		return err
	}
	w := digestWindow(event, n.now())
	projects, err := n.digestProjects(ctx, sc, w)
	if err != nil {
		return err
	}
	for _, ch := range chs {
		var mine []digestProject
		for _, p := range projects {
			if len(ch.ProjectIDs) == 0 || slices.Contains(ch.ProjectIDs, p.ID) {
				mine = append(mine, p)
			}
		}
		if len(mine) == 0 {
			continue
		}
		title, text, data := renderDigest(w, mine)
		n.deliver(ctx, sc, ch, notify.Event{
			Type: event, Title: title, Text: text, URL: strings.TrimRight(n.BaseURL, "/"), OccurredAt: n.now(), Data: data,
		})
	}
	return nil
}

func (n *Notifier) digestProjects(ctx context.Context, sc storage.WorkspaceScope, w window) ([]digestProject, error) {
	ps, err := n.Store.ListProjects(ctx, sc)
	if err != nil {
		return nil, err
	}
	var out []digestProject
	for _, p := range ps {
		dp := digestProject{ID: p.ID, Name: p.Name, Slug: p.Slug, Security: map[string]int{}}
		view := n.Store.ProjectView(sc, p.ID)
		dists, err := view.Distributions(ctx)
		if err != nil {
			return nil, err
		}
		if a, err := insights.BuildAdoption(ctx, view, n.now()); err == nil && a.Index != nil {
			dp.Adoption, dp.AdoptionQuality = a.Index, a.Quality
		}
		series, err := view.DailySeries(ctx, metric.Downloads, w.PrevFrom, w.To)
		if err != nil {
			return nil, err
		}
		byID := map[uuid.UUID]storage.Distribution{}
		for _, d := range dists {
			byID[d.ID] = d
			pts := series[d.ID]
			if len(pts) == 0 {
				continue
			}
			c := digestChannel{Registry: d.Registry, Identifier: d.Identifier}
			for _, pt := range pts {
				day := connectors.Day(pt.Day)
				switch {
				case !day.Before(w.From) && !day.After(w.To):
					c.Current += pt.Value
					c.CurDays++
				case !day.Before(w.PrevFrom) && !day.After(w.PrevTo):
					c.Previous += pt.Value
					c.PrevDays++
				}
			}
			dp.Channels = append(dp.Channels, c)
		}
		evs, err := n.Store.ListEvents(ctx, sc, p.ID, w.From, w.To.AddDate(0, 0, 1))
		if err != nil {
			return nil, err
		}
		for _, e := range evs {
			if e.Kind != storage.EventRelease || e.DistributionID == nil || len(dp.Releases) >= 10 {
				continue
			}
			dp.Releases = append(dp.Releases, fmt.Sprintf("%s (%s)", e.Version, connectors.Label(byID[*e.DistributionID].Registry)))
		}
		fs, err := n.Store.ListFindings(ctx, sc, p.ID, "", "open")
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			if f.Category == "security" {
				dp.Security[f.Severity]++
			} else {
				dp.Listing++
			}
		}
		out = append(out, dp)
	}
	return out, nil
}

// change describes cur against prev. A comparison is only made when both
// periods are fully tracked; otherwise it says how much was tracked: a gap
// is not a zero.
func change(cur, prev int64, curDays, prevDays, wantCur, wantPrev int) string {
	switch {
	case curDays < wantCur || prevDays < wantPrev:
		return fmt.Sprintf("%d of %d days tracked", curDays, wantCur)
	case prev == 0 && cur == 0:
		return "no change"
	case prev == 0:
		return "none the period before"
	}
	pct := float64(cur-prev) / float64(prev) * 100
	return fmt.Sprintf("%+.0f%% vs %s", pct, formatInt(prev))
}

var severityOrder = []string{"critical", "high", "medium", "low", "info"}

// renderDigest writes the digest as text and as structured data.
func renderDigest(w window, projects []digestProject) (title, text string, data map[string]any) {
	title = fmt.Sprintf("%s: %s to %s", w.Name, w.From.Format(time.DateOnly), w.To.Format(time.DateOnly))
	var b strings.Builder
	fmt.Fprintf(&b, "Compared with %s to %s. Only channels that publish daily downloads are counted; a dash means no data.\n", w.PrevFrom.Format(time.DateOnly), w.PrevTo.Format(time.DateOnly))
	for _, p := range projects {
		fmt.Fprintf(&b, "\n%s\n", p.Name)
		var cur, prev int64
		complete := len(p.Channels) > 0
		for _, c := range p.Channels {
			cur, prev = cur+c.Current, prev+c.Previous
			complete = complete && c.CurDays >= w.Days && c.PrevDays >= w.PrevDays
		}
		switch {
		case len(p.Channels) == 0:
			b.WriteString("  Downloads: —\n")
		case complete:
			fmt.Fprintf(&b, "  Downloads: %s (%s)\n", formatInt(cur), change(cur, prev, w.Days, w.PrevDays, w.Days, w.PrevDays))
		default:
			fmt.Fprintf(&b, "  Downloads: %s (some channels are not fully tracked)\n", formatInt(cur))
		}
		for _, c := range p.Channels {
			fmt.Fprintf(&b, "    %s %s: %s (%s)\n", connectors.Label(c.Registry), c.Identifier, formatInt(c.Current), change(c.Current, c.Previous, c.CurDays, c.PrevDays, w.Days, w.PrevDays))
		}
		if p.Adoption != nil {
			q := ""
			if p.AdoptionQuality != storage.QualityComplete {
				q = ", " + string(p.AdoptionQuality)
			}
			fmt.Fprintf(&b, "  Adoption index: %.1f (100 is the usual level of its own channels%s)\n", *p.Adoption, q)
		}
		if len(p.Releases) > 0 {
			fmt.Fprintf(&b, "  Releases: %s\n", strings.Join(p.Releases, ", "))
		}
		var sev []string
		for _, s := range severityOrder {
			if n := p.Security[s]; n > 0 {
				sev = append(sev, fmt.Sprintf("%d %s", n, s))
			}
		}
		if len(sev) > 0 || p.Listing > 0 {
			parts := []string{}
			if len(sev) > 0 {
				parts = append(parts, strings.Join(sev, ", ")+" (security)")
			}
			if p.Listing > 0 {
				parts = append(parts, fmt.Sprintf("%d listing", p.Listing))
			}
			fmt.Fprintf(&b, "  Open findings: %s\n", strings.Join(parts, "; "))
		}
	}
	data = map[string]any{
		"period": map[string]any{"from": w.From.Format(time.DateOnly), "to": w.To.Format(time.DateOnly),
			"previous_from": w.PrevFrom.Format(time.DateOnly), "previous_to": w.PrevTo.Format(time.DateOnly)},
		"projects": projects,
	}
	return title, strings.TrimRight(b.String(), "\n"), data
}
