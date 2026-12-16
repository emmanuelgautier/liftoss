// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/notify"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Keys of an event's machine-readable data.
const (
	keyRegistry   = "registry"
	keyIdentifier = "identifier"
	keyFindingID  = "finding_id"
	keyRule       = "rule"
	keySeverity   = "severity"
)

// Notifier delivers events to a workspace's channels. A channel's target is
// decrypted here, right before sending, and nowhere else.
type Notifier struct {
	Store   *storage.Store
	Sealer  *secrets.Sealer
	Sender  *notify.Sender
	Log     *slog.Logger
	BaseURL string // the API's public URL, for links
	Now     func() time.Time
}

// channelAAD binds a sealed target to its workspace.
func channelAAD(workspaceID uuid.UUID) []byte {
	return secrets.CredentialAAD(workspaceID.String(), "notification_channel")
}

// ChannelAAD is the additional data the API seals a channel's target with.
func ChannelAAD(workspaceID uuid.UUID) []byte { return channelAAD(workspaceID) }

// Announce sends ev to every enabled channel subscribed to its type. It
// never returns an error for a failing channel: each outcome is recorded on
// the channel, and one broken receiver must not fail a collection.
func (n *Notifier) Announce(ctx context.Context, sc storage.WorkspaceScope, ev notify.Event) {
	var project *uuid.UUID
	if ev.ProjectID != uuid.Nil {
		project = &ev.ProjectID
	}
	chs, err := n.Store.SealedChannels(ctx, sc, ev.Type, nil, project)
	if err != nil {
		n.Log.Warn("list notification channels", "error", err)
		return
	}
	for _, ch := range chs {
		n.deliver(ctx, sc, ch, ev)
	}
}

func (n *Notifier) deliver(ctx context.Context, sc storage.WorkspaceScope, ch storage.SealedChannel, ev notify.Event) {
	status := "ok"
	if err := n.send(ctx, sc, ch, ev); err != nil {
		status = err.Error()
		n.Log.Warn("notification failed", "channel_id", ch.ID, "kind", ch.Kind, "event", ev.Type, "status", status)
	}
	if err := n.Store.RecordChannelAttempt(context.WithoutCancel(ctx), sc, ch.ID, status); err != nil {
		n.Log.Warn("record notification attempt", "error", err)
	}
}

func (n *Notifier) send(ctx context.Context, sc storage.WorkspaceScope, ch storage.SealedChannel, ev notify.Event) error {
	plain, err := n.Sealer.Open(ctx, secrets.Sealed{KeyID: ch.Sealed.KeyID, WrappedKey: ch.Sealed.WrappedKey, Ciphertext: ch.Sealed.Ciphertext},
		notify.AAD(sc.WorkspaceID()))
	if err != nil {
		return errors.New("could not decrypt (wrong secrets.master_key?)")
	}
	var t notify.Target
	if json.Unmarshal(plain, &t) != nil {
		return errors.New("stored target is unreadable")
	}
	return n.Sender.Send(ctx, ch.Kind, t, ev)
}

// Test sends a test message to one channel (job notify_test).
func (n *Notifier) Test(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) error {
	var p struct {
		ChannelID uuid.UUID `json:"channel_id"`
	}
	if err := json.Unmarshal(job.Payload, &p); err != nil || p.ChannelID == uuid.Nil {
		return fmt.Errorf("%w: bad payload", ErrPermanent)
	}
	chs, err := n.Store.SealedChannels(ctx, sc, "", &p.ChannelID, nil)
	if err != nil {
		return err
	}
	if len(chs) == 0 {
		return nil // deleted since
	}
	n.deliver(ctx, sc, chs[0], notify.Event{
		Type: notify.EventTest, Title: "liftoss test notification", Text: "This channel works. Alerts for the events it subscribed to will arrive here.",
		OccurredAt: n.now(),
	})
	return nil
}

func (n *Notifier) now() time.Time {
	if n.Now != nil {
		return n.Now().UTC()
	}
	return time.Now().UTC()
}

// projectURL links to the project in the web UI ("" when the API's URL is
// unknown).
func (n *Notifier) projectURL(ctx context.Context, sc storage.WorkspaceScope, slug string) string {
	if n.BaseURL == "" {
		return ""
	}
	ws, err := n.Store.Workspace(ctx, sc)
	if err != nil {
		return ""
	}
	return strings.TrimRight(n.BaseURL, "/") + "/w/" + ws.Slug + "/projects/" + slug
}

// AnnounceSecurityAlerts announces the security alerts (possible account
// takeovers) that are open and were never announced. A finding is announced
// once, however long it stays open.
func (n *Notifier) AnnounceSecurityAlerts(ctx context.Context, sc storage.WorkspaceScope, p storage.Project) error {
	fs, err := n.Store.ListFindings(ctx, sc, p.ID, "security", "open")
	if err != nil {
		return err
	}
	for _, f := range fs {
		var d struct {
			Alert    bool     `json:"alert"`
			Registry string   `json:"registry"`
			Evidence []string `json:"evidence"`
			Advice   struct {
				Text string `json:"text"`
			} `json:"advice"`
		}
		if json.Unmarshal(f.Detail, &d) != nil || !d.Alert {
			continue
		}
		isNew, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, fmt.Sprintf("security:%d", f.ID), "security_alert", f.Title,
			map[string]any{keyFindingID: f.ID, keyRule: f.Rule, keySeverity: f.Severity}, true)
		if err != nil {
			return err
		}
		if !isNew {
			continue
		}
		n.Announce(ctx, sc, notify.Event{
			Type: notify.EventSecurityAlert, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: "Security alert: " + f.Title,
			Text: strings.Join(append(d.Evidence, d.Advice.Text), "\n"), URL: n.projectURL(ctx, sc, p.Slug), OccurredAt: n.now(),
			Data: map[string]any{keyRule: f.Rule, keySeverity: f.Severity, keyRegistry: d.Registry},
		})
	}
	return nil
}

// AnnounceMilestones announces the thresholds (installs, stars) the project
// crossed since the last collection. The first time a metric is seen, the
// thresholds it already passed are recorded silently: a project added with
// 12,000 installs does not announce 100, 200, 500… 10,000. Only complete
// values count: a partial total never crosses a threshold.
func (n *Notifier) AnnounceMilestones(ctx context.Context, sc storage.WorkspaceScope, p storage.Project) error {
	ms, err := insights.BuildMilestones(ctx, n.Store.ProjectView(sc, p.ID), n.now())
	if err != nil {
		return err
	}
	for _, m := range ms.Items {
		if m.Reached == 0 || m.Quality != storage.QualityComplete {
			continue
		}
		first, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, "milestone:"+m.Metric+":init", "milestone_init", m.Label+" tracked", map[string]any{}, false)
		if err != nil {
			return err
		}
		title := fmt.Sprintf("%s reached %s", m.Label, formatInt(m.Reached))
		isNew, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, fmt.Sprintf("milestone:%s:%d", m.Metric, m.Reached), "milestone", title,
			map[string]any{"metric": m.Metric, "threshold": m.Reached, "value": m.Value}, !first)
		if err != nil {
			return err
		}
		if !isNew || first {
			continue
		}
		text := fmt.Sprintf("%s is at %s (next milestone: %s).", m.Label, formatInt(m.Value), formatInt(m.Next))
		if m.Next == 0 {
			text = fmt.Sprintf("%s is at %s.", m.Label, formatInt(m.Value))
		}
		if m.Note != "" {
			text += " " + m.Note
		}
		n.Announce(ctx, sc, notify.Event{
			Type: notify.EventMilestone, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: title, Text: text,
			URL: n.projectURL(ctx, sc, p.Slug), OccurredAt: n.now(),
			Data: map[string]any{"metric": m.Metric, "threshold": m.Reached, "value": m.Value},
		})
	}
	return nil
}

// formatInt writes 1234567 as "1,234,567".
func formatInt(v int64) string {
	s := fmt.Sprint(v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Register adds the notifier's handlers to w and turns on the scheduling of
// its runs.
func (n *Notifier) Register(w *Worker) {
	w.Handle(storage.JobNotifyTest, n.Test)
	w.Handle(storage.JobNotifyRun, n.Run)
	w.NotificationRuns = true
}

// maxReleaseAge is how recent a release must be to be announced.
const maxReleaseAge = 7 * 24 * time.Hour

// maxReleasesPerCollection bounds the announcements of one collection (a
// distribution that published several releases at once).
const maxReleasesPerCollection = 3

// AnnounceReleases announces the releases of d published in the last week
// that were not announced before. The first time a distribution is seen,
// its recent releases are recorded silently: adding a project does not
// announce what was released before liftoss knew about it.
func (n *Notifier) AnnounceReleases(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, releases []connectors.Release) error {
	first, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, "release:"+d.ID.String()+":init", "release_init", d.Identifier+" tracked", map[string]any{}, false)
	if err != nil {
		return err
	}
	announced := 0
	for _, r := range releases { // newest first
		if r.Version == "" || n.now().Sub(r.PublishedAt) > maxReleaseAge {
			continue
		}
		title := fmt.Sprintf("%s %s released on %s", d.Identifier, r.Version, connectors.Label(d.Registry))
		isNew, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, "release:"+d.ID.String()+":"+r.Version, "release", title,
			map[string]any{keyRegistry: d.Registry, keyIdentifier: d.Identifier, "version": r.Version}, !first)
		if err != nil {
			return err
		}
		if !isNew || first || announced >= maxReleasesPerCollection {
			continue
		}
		announced++
		url := r.URL
		if url == "" {
			url = n.projectURL(ctx, sc, p.Slug)
		}
		n.Announce(ctx, sc, notify.Event{
			Type: notify.EventRelease, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: title, URL: url, OccurredAt: r.PublishedAt,
			Data: map[string]any{keyRegistry: d.Registry, keyIdentifier: d.Identifier, "version": r.Version},
		})
	}
	return nil
}

// failingAfter is how long a collection must keep failing before it is
// announced.
const failingAfter = 3 * 24 * time.Hour

// CheckFailing announces the distributions that have not been collected
// successfully for three days. Once per failure episode (identified by the
// last success), so a distribution that keeps failing is announced once.
func (n *Notifier) CheckFailing(ctx context.Context, sc storage.WorkspaceScope) error {
	fs, err := n.Store.ListFailingDistributions(ctx, sc, n.now().Add(-failingAfter))
	if err != nil {
		return err
	}
	for _, f := range fs {
		p, err := n.Store.GetProjectByID(ctx, sc, f.ProjectID)
		if err != nil {
			continue
		}
		key := "failing:" + f.ID.String() + ":" + f.Since.UTC().Format(time.DateOnly)
		title := fmt.Sprintf("Collection of %s on %s has been failing since %s", f.Identifier, connectors.Label(f.Registry), f.Since.UTC().Format(time.DateOnly))
		isNew, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, key, "collection_failing", title,
			map[string]any{keyRegistry: f.Registry, keyIdentifier: f.Identifier}, true)
		if err != nil {
			return err
		}
		if !isNew {
			continue
		}
		n.Announce(ctx, sc, notify.Event{
			Type: notify.EventCollectionFailing, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: title,
			Text: "Last error: " + f.LastError, URL: n.projectURL(ctx, sc, p.Slug), OccurredAt: n.now(),
			Data: map[string]any{keyRegistry: f.Registry, keyIdentifier: f.Identifier, "since": f.Since.UTC()},
		})
	}
	return nil
}

// AnnounceDelisted announces that an entry which was listed in a directory
// is no longer found there. lastSeen is when the entry was last found: it
// keys the event, so a removal is announced once, and a later removal after
// the entry came back is announced again. The first collection that does
// not find the entry only records it: a directory that answers "not found"
// by mistake does not raise the alarm.
func (n *Notifier) AnnounceDelisted(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, lastSeen time.Time) error {
	day := lastSeen.UTC().Format(time.DateOnly)
	title := fmt.Sprintf("%s is no longer listed on %s", d.Identifier, connectors.Label(d.Registry))
	data := map[string]any{keyRegistry: d.Registry, keyIdentifier: d.Identifier, "last_seen": day}
	first, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, "delist-pending:"+d.ID.String()+":"+day, "listing_missing", title, data, false)
	if err != nil || first {
		return err
	}
	isNew, err := n.Store.RecordProjectEvent(ctx, sc, p.ID, "delisted:"+d.ID.String()+":"+day, "listing_removed", title, data, true)
	if err != nil || !isNew {
		return err
	}
	n.Announce(ctx, sc, notify.Event{
		Type: notify.EventListingRemoved, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: title,
		Text: fmt.Sprintf("The entry was last found on %s. Check whether it was removed on purpose, then publish it again.", day),
		URL:  n.projectURL(ctx, sc, p.Slug), OccurredAt: n.now(), Data: data,
	})
	return nil
}

// AnnounceFindingChanges tells generic webhooks which findings a check run
// opened or resolved. Chat channels never receive these: a first collection
// opens many findings at once.
func (n *Notifier) AnnounceFindingChanges(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, res storage.SyncResult) {
	url := ""
	if len(res.Opened)+len(res.Resolved) > 0 {
		url = n.projectURL(ctx, sc, p.Slug)
	}
	send := func(typ, verb string, f storage.Finding) {
		n.Announce(ctx, sc, notify.Event{
			Type: typ, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID, Title: "Finding " + verb + ": " + f.Title, URL: url, OccurredAt: n.now(),
			Data: map[string]any{keyFindingID: f.ID, "category": f.Category, keyRule: f.Rule, keySeverity: f.Severity},
		})
	}
	for _, f := range res.Opened {
		send(notify.EventFindingOpened, "opened", f)
	}
	for _, f := range res.Resolved {
		send(notify.EventFindingResolved, "resolved", f)
	}
}

// AnnounceCollected tells generic webhooks that a distribution was
// collected.
func (n *Notifier) AnnounceCollected(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, snapshots int) {
	n.Announce(ctx, sc, notify.Event{
		Type: notify.EventCollectionCompleted, Project: p.Name, ProjectSlug: p.Slug, ProjectID: p.ID,
		Title: "Collected " + d.Identifier + " on " + connectors.Label(d.Registry), URL: n.projectURL(ctx, sc, p.Slug), OccurredAt: n.now(),
		Data: map[string]any{keyRegistry: d.Registry, keyIdentifier: d.Identifier, "snapshots": snapshots},
	})
}
