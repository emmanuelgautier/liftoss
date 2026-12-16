// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/notify"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

type received struct {
	mu   sync.Mutex
	msgs []map[string]any
}

func (r *received) titles() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, m := range r.msgs {
		out = append(out, m["title"].(string))
	}
	return out
}

// notifierFixture is a webhook channel subscribed to the events people read.
func notifierFixture(t *testing.T) (*Notifier, *storage.Store, storage.WorkspaceScope, storage.Project, *received) {
	t.Helper()
	var human []string
	for _, e := range notify.Events() {
		if !notify.WebhookOnly(e) {
			human = append(human, e)
		}
	}
	return notifierFixtureFor(t, human)
}

func notifierFixtureFor(t *testing.T, events []string) (*Notifier, *storage.Store, storage.WorkspaceScope, storage.Project, *received) {
	t.Helper()
	ctx := context.Background()
	st, sc, p := setup(t)
	got := &received{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		got.mu.Lock()
		got.msgs = append(got.msgs, m)
		got.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
	hc := httpx.New(httpx.Options{UserAgent: "test", Timeout: 5 * time.Second, AllowedHosts: []string{host}, AllowPrivateIPs: true})

	key, _ := secrets.GenerateKey()
	kr, _ := secrets.NewLocalKeyring(key)
	sealer := secrets.NewSealer(kr)
	target, _ := json.Marshal(notify.Target{URL: srv.URL + "/hook"})
	sealed, err := sealer.Seal(ctx, target, notify.AAD(sc.WorkspaceID()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChannel(ctx, sc, storage.Channel{Kind: notify.KindWebhook, Name: "ops", Host: host, Events: events},
		storage.Sealed{KeyID: sealed.KeyID, WrappedKey: sealed.WrappedKey, Ciphertext: sealed.Ciphertext}); err != nil {
		t.Fatal(err)
	}
	n := &Notifier{Store: st, Sealer: sealer, Sender: notify.New(hc), Log: slog.New(slog.DiscardHandler), BaseURL: "https://liftoss.example.com"}
	return n, st, sc, p, got
}

func setStars(t *testing.T, st *storage.Store, sc storage.WorkspaceScope, p storage.Project, n int64) {
	t.Helper()
	ds, _ := st.ListDistributions(context.Background(), sc, p.ID)
	err := st.InsertSnapshots(context.Background(), sc, ds[0].ID, []storage.Snapshot{{Metric: metric.Stars, Value: n, FetchedAt: time.Now(), Quality: storage.QualityComplete, Source: "registry"}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMilestonesAreAnnouncedOnceAndNeverRetroactively(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)

	// First sight of 1,200 stars: 100…1,000 were passed long ago.
	setStars(t, st, sc, p, 1200)
	if err := n.AnnounceMilestones(ctx, sc, p); err != nil {
		t.Fatal(err)
	}
	if len(got.titles()) != 0 {
		t.Fatalf("already-passed milestones must not be announced: %v", got.titles())
	}
	// Same value again, nothing new.
	if err := n.AnnounceMilestones(ctx, sc, p); err != nil || len(got.titles()) != 0 {
		t.Fatalf("%v %v", err, got.titles())
	}
	// 2,000 is crossed.
	setStars(t, st, sc, p, 2100)
	for range 2 {
		if err := n.AnnounceMilestones(ctx, sc, p); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "2,000") {
		t.Fatalf("one announcement for 2,000: %v", titles)
	}
	evs, _ := st.ListProjectEvents(ctx, sc, p.ID, 10)
	if len(evs) != 1 || evs[0].Kind != "milestone" {
		t.Fatalf("only announced events are listed: %+v", evs)
	}
	chs, _ := st.ListChannels(ctx, sc)
	if chs[0].LastStatus != "ok" || chs[0].LastAttemptAt == nil {
		t.Fatalf("delivery outcome is recorded: %+v", chs[0])
	}
}

func TestSecurityAlertsAreAnnouncedOnce(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	detail := map[string]any{"alert": true, "registry": "npm", "evidence": []string{"previous maintainers: alice"}, "advice": map[string]any{"text": "Confirm it."}}
	sync := func(alert bool) {
		d := map[string]any{}
		for k, v := range detail {
			d[k] = v
		}
		d["alert"] = alert
		err := st.SyncFindings(ctx, sc, p.ID, "security", []storage.FindingInput{
			{Rule: "maintainers/added", Severity: "high", Title: "mallory can now publish widget", Detail: d, Fingerprint: "security:maintainers/added:npm:widget:mallory"},
			{Rule: "baseline/security-policy", Severity: "low", Title: "No SECURITY.md", Detail: map[string]any{"alert": false}, Fingerprint: "security:baseline:x"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sync(true)
	for range 3 {
		if err := n.AnnounceSecurityAlerts(ctx, sc, p); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "mallory can now publish widget") {
		t.Fatalf("one alert, no announcement for a plain finding: %v", titles)
	}
}

func TestOnlySubscribedChannelsAndTest(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	chs, _ := st.ListChannels(ctx, sc)
	only := []string{notify.EventSecurityAlert}
	if _, err := st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{Events: only}); err != nil {
		t.Fatal(err)
	}
	setStars(t, st, sc, p, 90)
	_ = n.AnnounceMilestones(ctx, sc, p) // init
	setStars(t, st, sc, p, 150)
	_ = n.AnnounceMilestones(ctx, sc, p)
	if len(got.titles()) != 0 {
		t.Fatalf("the channel did not subscribe to milestones: %v", got.titles())
	}
	// A disabled channel receives nothing, not even alerts.
	off := false
	_, _ = st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{Enabled: &off})
	n.Announce(ctx, sc, notify.Event{Type: notify.EventSecurityAlert, Title: "x"})
	if len(got.titles()) != 0 {
		t.Fatal("disabled channel")
	}
	// A test goes out whatever the subscriptions and enabled state.
	payload, _ := json.Marshal(map[string]any{"channel_id": chs[0].ID})
	if err := n.Test(ctx, sc, storage.Job{Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if titles := got.titles(); len(titles) != 1 || !strings.Contains(titles[0], "test") {
		t.Fatalf("%v", titles)
	}
}

func TestReleasesAreAnnouncedOnceAndNotRetroactively(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	n.Now = func() time.Time { return now }
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	d := ds[0]
	rel := func(v string, ago time.Duration) connectors.Release {
		return connectors.Release{Version: v, PublishedAt: now.Add(-ago), URL: "https://example.com/" + v}
	}
	// First sight: even a release from yesterday is not announced.
	if err := n.AnnounceReleases(ctx, sc, p, d, []connectors.Release{rel("v1.1.0", 24*time.Hour), rel("v1.0.0", 90*24*time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if len(got.titles()) != 0 {
		t.Fatalf("%v", got.titles())
	}
	// A new release is announced once; one older than a week never is.
	list := []connectors.Release{rel("v1.2.0", time.Hour), rel("v1.1.0", 24*time.Hour), rel("v0.9.0", 30*24*time.Hour)}
	for range 2 {
		if err := n.AnnounceReleases(ctx, sc, p, d, list); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "v1.2.0") {
		t.Fatalf("%v", titles)
	}
}

func TestFailingCollectionsAreAnnouncedOncePerEpisode(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	if err := st.MarkCollected(ctx, sc, ds[0].ID, time.Now().Add(time.Hour), "HTTP 503"); err != nil {
		t.Fatal(err)
	}
	// Failing, but for less than three days.
	if err := n.CheckFailing(ctx, sc); err != nil || len(got.titles()) != 0 {
		t.Fatalf("%v %v", err, got.titles())
	}
	n.Now = func() time.Time { return time.Now().Add(4 * 24 * time.Hour) }
	for range 2 {
		if err := n.CheckFailing(ctx, sc); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "failing since") {
		t.Fatalf("%v", titles)
	}
	// Recovered: nothing more.
	_ = st.MarkCollected(ctx, sc, ds[0].ID, time.Now().Add(time.Hour), "")
	if err := n.CheckFailing(ctx, sc); err != nil || len(got.titles()) != 1 {
		t.Fatalf("%v %v", err, got.titles())
	}
}

func TestDigestRoutingAndRunsHappenOnce(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	n.Now = func() time.Time { return time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) }
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	var pts []storage.DailyPoint
	for d := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC); d.Before(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)); d = d.AddDate(0, 0, 1) {
		v := int64(100)
		if d.After(time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)) {
			v = 150
		}
		pts = append(pts, storage.DailyPoint{Day: d, Value: v, Quality: storage.QualityComplete})
	}
	if err := st.UpsertNativeDaily(ctx, sc, ds[0].ID, metric.Downloads, pts); err != nil {
		t.Fatal(err)
	}
	chs, _ := st.ListChannels(ctx, sc)
	if _, err := st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{Events: []string{notify.EventDigestWeekly}}); err != nil {
		t.Fatal(err)
	}
	run := func() error {
		payload, _ := json.Marshal(map[string]string{"event": notify.EventDigestWeekly, "key": "digest.weekly:2026-W49"})
		return n.Run(ctx, sc, storage.Job{Payload: payload})
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil { // queued twice: sent once
		t.Fatal(err)
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "Weekly digest: 2026-11-23 to 2026-11-29") {
		t.Fatalf("%v", titles)
	}
	got.mu.Lock()
	text, _ := got.msgs[0]["text"].(string)
	got.mu.Unlock()
	if !strings.Contains(text, "Downloads: 1,050 (+50% vs 700)") {
		t.Fatalf("%s", text)
	}

	// A channel that follows another project gets no digest.
	other := []uuid.UUID{uuid.New()}
	if _, err := st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{ProjectIDs: &other}); err != nil {
		t.Fatal(err)
	}
	if err := n.Digest(ctx, sc, notify.EventDigestWeekly); err != nil || len(got.titles()) != 1 {
		t.Fatalf("%v %v", err, got.titles())
	}
	// Following this project again.
	mine := []uuid.UUID{p.ID}
	_, _ = st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{ProjectIDs: &mine})
	if err := n.Digest(ctx, sc, notify.EventDigestWeekly); err != nil || len(got.titles()) != 2 {
		t.Fatalf("%v %v", err, got.titles())
	}
}

func TestEventsOnlyReachChannelsFollowingTheProject(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	chs, _ := st.ListChannels(ctx, sc)
	other := []uuid.UUID{uuid.New()}
	if _, err := st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{ProjectIDs: &other}); err != nil {
		t.Fatal(err)
	}
	n.Announce(ctx, sc, notify.Event{Type: notify.EventSecurityAlert, ProjectID: p.ID, Title: "not for this channel"})
	if len(got.titles()) != 0 {
		t.Fatalf("%v", got.titles())
	}
	mine := []uuid.UUID{p.ID}
	_, _ = st.UpdateChannel(ctx, sc, chs[0].ID, storage.ChannelPatch{ProjectIDs: &mine})
	n.Announce(ctx, sc, notify.Event{Type: notify.EventSecurityAlert, ProjectID: p.ID, Title: "for this channel"})
	if len(got.titles()) != 1 {
		t.Fatalf("%v", got.titles())
	}
}

func TestDelistingIsAnnouncedOnTheSecondMissAndOnce(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixture(t)
	d, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "mcp", Identifier: "io.github.acme/widget-mcp", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	if err := n.AnnounceDelisted(ctx, sc, p, d, seen); err != nil {
		t.Fatal(err)
	}
	if len(got.titles()) != 0 {
		t.Fatalf("one miss only is recorded, never announced: %v", got.titles())
	}
	for range 3 {
		if err := n.AnnounceDelisted(ctx, sc, p, d, seen); err != nil {
			t.Fatal(err)
		}
	}
	titles := got.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "no longer listed on MCP Registry") {
		t.Fatalf("announced once: %v", titles)
	}
	// Listed again (a later last-seen day), then removed again: a new removal.
	back := seen.AddDate(0, 0, 5)
	for range 2 {
		if err := n.AnnounceDelisted(ctx, sc, p, d, back); err != nil {
			t.Fatal(err)
		}
	}
	if len(got.titles()) != 2 {
		t.Fatalf("a second removal is announced: %v", got.titles())
	}
}

func TestFindingChangesAndCollectionsReachWebhooks(t *testing.T) {
	ctx := context.Background()
	n, st, sc, p, got := notifierFixtureFor(t, notify.Events())
	c := &Collector{Store: st, Notifier: n}
	f := func(fp string) storage.FindingInput {
		return storage.FindingInput{Rule: "r/" + fp, Severity: "low", Title: "problem " + fp, Detail: map[string]any{}, Fingerprint: fp}
	}
	if err := c.syncFindings(ctx, sc, p, "lint", []storage.FindingInput{f("a"), f("b")}); err != nil {
		t.Fatal(err)
	}
	// Seen again: nothing. "a" disappears: resolved.
	if err := c.syncFindings(ctx, sc, p, "lint", []storage.FindingInput{f("b")}); err != nil {
		t.Fatal(err)
	}
	if err := c.syncFindings(ctx, sc, p, "lint", []storage.FindingInput{f("b")}); err != nil {
		t.Fatal(err)
	}
	titles := strings.Join(got.titles(), "|")
	for _, want := range []string{"Finding opened: problem a", "Finding opened: problem b", "Finding resolved: problem a"} {
		if !strings.Contains(titles, want) {
			t.Fatalf("missing %q in %v", want, titles)
		}
	}
	if len(got.titles()) != 3 {
		t.Fatalf("each transition is announced once: %v", got.titles())
	}
	for _, m := range got.msgs {
		if m["type"] == notify.EventFindingOpened && m["data"].(map[string]any)["category"] != "lint" {
			t.Fatalf("payload data: %v", m)
		}
	}

	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	n.AnnounceCollected(ctx, sc, p, ds[0], 4)
	last := got.msgs[len(got.msgs)-1]
	if last["type"] != notify.EventCollectionCompleted || last["data"].(map[string]any)["snapshots"] != float64(4) {
		t.Fatalf("collection event: %v", last)
	}
}
