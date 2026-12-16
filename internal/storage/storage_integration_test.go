// SPDX-License-Identifier: AGPL-3.0-only

package storage_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

var migrateOnce sync.Once

// testPool connects to LIFTOSS_TEST_DSN, migrating once per test binary, or
// skips the test when the variable is unset.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("LIFTOSS_TEST_DSN")
	if dsn == "" {
		t.Skip("LIFTOSS_TEST_DSN not set")
	}
	var merr error
	migrateOnce.Do(func() { merr = storage.MigrateUp(dsn) })
	if merr != nil {
		t.Fatal(merr)
	}
	pool, err := storage.NewPool(context.Background(), dsn, config.PoolConfig{MaxConns: 4}, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newWorkspace(t *testing.T, pool *pgxpool.Pool, r role.Role) storage.WorkspaceScope {
	t.Helper()
	slug := "t-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
	w, err := storage.NewOperator(pool).CreateWorkspace(context.Background(), slug, slug)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := storage.NewWorkspaceScope(w.ID, r, "test:"+t.Name())
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func newProject(t *testing.T, st *storage.Store, sc storage.WorkspaceScope, slug string) storage.Project {
	t.Helper()
	p, err := st.CreateProject(context.Background(), sc, storage.Project{
		Slug: slug, Name: slug, RepoURL: "https://github.com/acme/" + slug, RepoOwner: "acme", RepoName: slug,
		VerificationToken: "tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMigrateVersion(t *testing.T) {
	testPool(t)
	v, dirty, err := storage.MigrationVersion(os.Getenv("LIFTOSS_TEST_DSN"))
	if err != nil || dirty || v < 6 {
		t.Fatalf("version=%d dirty=%v err=%v", v, dirty, err)
	}
}

func TestWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	a := newWorkspace(t, pool, role.Owner)
	b := newWorkspace(t, pool, role.Owner)

	pa := newProject(t, st, a, "alpha")
	if _, err := st.GetProject(ctx, b, "alpha"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("workspace b must not see a's project, err=%v", err)
	}
	if _, err := st.GetProjectByID(ctx, b, pa.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("lookup by id across workspaces must fail, err=%v", err)
	}
	if err := st.DeleteProject(ctx, b, pa.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("delete across workspaces must fail, err=%v", err)
	}
	// A distribution cannot be attached to another workspace's project: the
	// composite foreign key rejects it.
	_, err := st.CreateDistribution(ctx, b, storage.Distribution{ProjectID: pa.ID, Registry: "npm", Identifier: "x", Enabled: true})
	if err == nil {
		t.Fatal("cross-workspace distribution insert must fail")
	}
	ds, err := st.ListDistributions(ctx, a, pa.ID)
	if err != nil || len(ds) != 1 || ds[0].Registry != "github" || ds[0].Identifier != "acme/alpha" {
		t.Fatalf("project should get its github distribution: %+v %v", ds, err)
	}
	var zero storage.WorkspaceScope
	if _, err := st.ListProjects(ctx, zero); err == nil {
		t.Fatal("zero scope must be rejected")
	}
}

func TestRoleEnforcement(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	owner := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, owner, "beta")
	viewer, _ := storage.NewWorkspaceScope(owner.WorkspaceID(), role.Viewer, "test:viewer")
	maint, _ := storage.NewWorkspaceScope(owner.WorkspaceID(), role.Maintainer, "test:maint")

	if _, err := st.CreateProject(ctx, viewer, storage.Project{Slug: "x"}); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewer create: %v", err)
	}
	pub := storage.VisibilityPublic
	if _, err := st.UpdateProject(ctx, maint, p.ID, storage.ProjectPatch{Visibility: &pub}); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("maintainer must not change visibility: %v", err)
	}
	name := "Beta"
	if _, err := st.UpdateProject(ctx, maint, p.ID, storage.ProjectPatch{Name: &name}); err != nil {
		t.Fatalf("maintainer rename: %v", err)
	}
}

func TestPublicScopeOnlySeesPublicProjects(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	ps := storage.NewPublicStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, sc, "gamma")
	w, _ := st.Workspace(ctx, sc)

	if _, _, err := ps.ResolvePublicProject(ctx, w.Slug, "gamma"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("private project must not resolve: %v", err)
	}
	pub := storage.VisibilityPublic
	if _, err := st.UpdateProject(ctx, sc, p.ID, storage.ProjectPatch{Visibility: &pub}); err != nil {
		t.Fatal(err)
	}
	scope, got, err := ps.ResolvePublicProject(ctx, w.Slug, "gamma")
	if err != nil || got.ID != p.ID || scope.ProjectID() != p.ID {
		t.Fatalf("public project should resolve: %v", err)
	}
	if got.VerificationToken != "" {
		t.Fatal("verification token must never leave through the public store")
	}
}

func TestDeriveDailyAndNativeWins(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, sc, "delta")
	d, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "dockerhub", Identifier: "acme/delta", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return time.Date(2026, 10, n, 12, 0, 0, 0, time.UTC) }
	snaps := []storage.Snapshot{
		{Metric: "downloads_total", Value: 100, FetchedAt: day(1), Quality: storage.QualityComplete},
		{Metric: "downloads_total", Value: 110, FetchedAt: day(2), Quality: storage.QualityComplete},
		{Metric: "downloads_total", Value: 125, FetchedAt: day(2).Add(6 * time.Hour), Quality: storage.QualityComplete},
		{Metric: "downloads_total", Value: 145, FetchedAt: day(5), Quality: storage.QualityComplete},
		{Metric: "downloads_total", Value: 140, FetchedAt: day(6), Quality: storage.QualityComplete},
	}
	if err := st.InsertSnapshots(ctx, sc, d.ID, snaps); err != nil {
		t.Fatal(err)
	}
	if err := st.DeriveDaily(ctx, sc, d.ID, "downloads_total", "downloads", day(1)); err != nil {
		t.Fatal(err)
	}
	series, err := st.DailySeries(ctx, sc, p.ID, "downloads", day(1), day(30))
	if err != nil {
		t.Fatal(err)
	}
	got := series[d.ID]
	want := []struct {
		day int
		v   int64
		q   storage.Quality
	}{{2, 25, storage.QualityComplete}, {5, 20, storage.QualityPartial}, {6, 0, storage.QualityEstimated}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].Day.Day() != w.day || got[i].Value != w.v || got[i].Quality != w.q {
			t.Errorf("point %d = %+v, want %+v", i, got[i], w)
		}
	}
	// A native value for day 2 replaces the derived one and survives re-derivation.
	if err := st.UpsertNativeDaily(ctx, sc, d.ID, "downloads", []storage.DailyPoint{{Day: day(2), Value: 999, Quality: storage.QualityComplete}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeriveDaily(ctx, sc, d.ID, "downloads_total", "downloads", day(1)); err != nil {
		t.Fatal(err)
	}
	series, _ = st.DailySeries(ctx, sc, p.ID, "downloads", day(2), day(2))
	if series[d.ID][0].Value != 999 {
		t.Fatalf("native value must win: %+v", series[d.ID])
	}
}

func TestJobQueue(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	q := storage.NewJobQueue(pool)
	sc := newWorkspace(t, pool, role.Owner)
	key := "test:" + uuid.NewString()

	added, err := st.Enqueue(ctx, sc, "noop", map[string]string{"a": "b"}, key, time.Now().Add(-time.Second), 2)
	if err != nil || !added {
		t.Fatal(added, err)
	}
	if added, _ := st.Enqueue(ctx, sc, "noop", nil, key, time.Now(), 2); added {
		t.Fatal("dedupe key must prevent a second pending job")
	}

	var mine storage.Job
	for range 50 {
		jobs, err := q.Claim(ctx, "w1", 100, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, j := range jobs {
			if j.WorkspaceID == sc.WorkspaceID() {
				mine, found = j, true
			} else {
				_ = q.Fail(ctx, j.ID, "w1", "released by test", time.Now().Add(time.Hour))
			}
		}
		if found {
			break
		}
	}
	if mine.ID == 0 || mine.Attempts != 1 {
		t.Fatalf("claim: %+v", mine)
	}
	if err := q.Fail(ctx, mine.ID, "w1", "boom", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := q.Fail(ctx, mine.ID, "other-worker", "ignored", time.Now()); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, mine.ID).Scan(&status)
	if status != "queued" {
		t.Fatalf("after one failure the job should be retried, status=%s", status)
	}
}

func TestListingOnlyStoredOnChange(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, sc, "eps")
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	data := map[string]any{"description": "hello"}
	for i, want := range []bool{true, false} {
		wrote, err := st.RecordListing(ctx, sc, ds[0].ID, "v1.0.0", nil, data)
		if err != nil || wrote != want {
			t.Fatalf("call %d: wrote=%v err=%v", i, wrote, err)
		}
	}
	if wrote, _ := st.RecordListing(ctx, sc, ds[0].ID, "v1.1.0", nil, data); !wrote {
		t.Fatal("a new version must be stored")
	}
}

func TestLastOwnerCannotBeRemoved(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	if err := st.UpsertMember(ctx, sc, storage.Member{Issuer: "https://idp", Subject: "u1", Role: role.Owner}); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveMember(ctx, sc, "https://idp", "u1"); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("removing the last owner must fail: %v", err)
	}
}

func TestSyncFindings(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, sc, "lintme")
	f := func(rule string) storage.FindingInput {
		return storage.FindingInput{Rule: rule, Severity: "medium", Title: rule, Detail: map[string]string{"x": "y"}, Fingerprint: "lint:" + rule}
	}
	status := func() map[string]string {
		fs, err := st.ListFindings(ctx, sc, p.ID, "lint", "")
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, x := range fs {
			m[x.Rule] = x.Status
		}
		return m
	}
	if err := st.SyncFindings(ctx, sc, p.ID, "lint", []storage.FindingInput{f("a"), f("b")}); err != nil {
		t.Fatal(err)
	}
	fs, _ := st.ListFindings(ctx, sc, p.ID, "lint", "open")
	var bID int64
	for _, x := range fs {
		if x.Rule == "b" {
			bID = x.ID
		}
	}
	if err := st.SetFindingStatus(ctx, sc, p.ID, bID, "dismissed"); err != nil {
		t.Fatal(err)
	}
	// "a" disappears (resolved), "b" stays dismissed, "c" is new.
	if err := st.SyncFindings(ctx, sc, p.ID, "lint", []storage.FindingInput{f("b"), f("c")}); err != nil {
		t.Fatal(err)
	}
	if got := status(); got["a"] != "resolved" || got["b"] != "dismissed" || got["c"] != "open" {
		t.Fatalf("%v", got)
	}
	// "a" comes back: reopened.
	if err := st.SyncFindings(ctx, sc, p.ID, "lint", []storage.FindingInput{f("a"), f("b"), f("c")}); err != nil {
		t.Fatal(err)
	}
	if got := status(); got["a"] != "open" {
		t.Fatalf("%v", got)
	}
	// Security findings are untouched by a lint sync.
	viewer, _ := storage.NewWorkspaceScope(sc.WorkspaceID(), role.Viewer, "v")
	if err := st.SetFindingStatus(ctx, viewer, p.ID, bID, "open"); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewers cannot dismiss or reopen: %v", err)
	}
}

func TestNotificationChannelsAreOwnerOnlyAndIsolated(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	a, b := newWorkspace(t, pool, role.Owner), newWorkspace(t, pool, role.Owner)
	sealed := storage.Sealed{KeyID: "k", WrappedKey: []byte("w"), Ciphertext: []byte("c")}
	ch, err := st.CreateChannel(ctx, a, storage.Channel{Kind: "slack", Name: "ops", Host: "hooks.slack.com", Events: []string{"security.alert"}}, sealed)
	if err != nil || ch.LastStatus != "" || !ch.Enabled {
		t.Fatalf("%+v %v", ch, err)
	}
	if _, err := st.CreateChannel(ctx, a, storage.Channel{Kind: "slack", Name: "ops", Host: "hooks.slack.com", Events: []string{"security.alert"}}, sealed); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("names are unique per workspace: %v", err)
	}
	// Another workspace sees nothing and can touch nothing.
	if list, _ := st.ListChannels(ctx, b); len(list) != 0 {
		t.Fatalf("%v", list)
	}
	if err := st.DeleteChannel(ctx, b, ch.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if _, err := st.UpdateChannel(ctx, b, ch.ID, storage.ChannelPatch{Events: []string{"milestone.crossed"}}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if got, _ := st.SealedChannels(ctx, b, "security.alert", nil, nil); len(got) != 0 {
		t.Fatal("sealed channels are scoped")
	}
	if got, _ := st.SealedChannels(ctx, b, "", &ch.ID, nil); len(got) != 0 {
		t.Fatal("a channel id from another workspace finds nothing")
	}
	// A maintainer cannot manage channels.
	m, _ := storage.NewWorkspaceScope(a.WorkspaceID(), role.Maintainer, "test:maintainer")
	if _, err := st.ListChannels(ctx, m); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("%v", err)
	}
	if _, err := st.CreateChannel(ctx, m, storage.Channel{Kind: "slack", Name: "x", Host: "h", Events: []string{"security.alert"}}, sealed); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("%v", err)
	}
	// Subscriptions decide who receives an event; disabled ones receive none.
	if got, _ := st.SealedChannels(ctx, a, "security.alert", nil, nil); len(got) != 1 {
		t.Fatalf("%d", len(got))
	}
	if got, _ := st.SealedChannels(ctx, a, "milestone.crossed", nil, nil); len(got) != 0 {
		t.Fatalf("%d", len(got))
	}
	off := false
	if _, err := st.UpdateChannel(ctx, a, ch.ID, storage.ChannelPatch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.SealedChannels(ctx, a, "security.alert", nil, nil); len(got) != 0 {
		t.Fatal("disabled")
	}
}

func TestProjectEventsAreRecordedOnce(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p := newProject(t, st, sc, "widget")
	isNew, err := st.RecordProjectEvent(ctx, sc, p.ID, "milestone:stars:100", "milestone", "Stars reached 100", map[string]any{"threshold": 100}, true)
	if err != nil || !isNew {
		t.Fatalf("%v %v", isNew, err)
	}
	if isNew, err = st.RecordProjectEvent(ctx, sc, p.ID, "milestone:stars:100", "milestone", "again", nil, true); err != nil || isNew {
		t.Fatalf("a key is recorded once: %v %v", isNew, err)
	}
	if _, err = st.RecordProjectEvent(ctx, sc, p.ID, "milestone:stars:init", "milestone_init", "silent", nil, false); err != nil {
		t.Fatal(err)
	}
	evs, _ := st.ListProjectEvents(ctx, sc, p.ID, 10)
	if len(evs) != 1 || evs[0].Title != "Stars reached 100" {
		t.Fatalf("silent events are not listed: %+v", evs)
	}
	other := newWorkspace(t, pool, role.Owner)
	if evs, _ := st.ListProjectEvents(ctx, other, p.ID, 10); len(evs) != 0 {
		t.Fatal("events are scoped to their workspace")
	}
}

func TestChannelProjectRoutingAndRuns(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Owner)
	p1, p2 := newProject(t, st, sc, "one"), newProject(t, st, sc, "two")
	sealed := storage.Sealed{KeyID: "k", WrappedKey: []byte("w"), Ciphertext: []byte("c")}
	events := []string{"release.detected"}
	all, err := st.CreateChannel(ctx, sc, storage.Channel{Kind: "slack", Name: "all", Host: "h", Events: events}, sealed)
	if err != nil || len(all.ProjectIDs) != 0 {
		t.Fatalf("%+v %v", all, err)
	}
	only, err := st.CreateChannel(ctx, sc, storage.Channel{Kind: "matrix", Name: "one", Host: "h", Events: events, ProjectIDs: []uuid.UUID{p1.ID}}, sealed)
	if err != nil || len(only.ProjectIDs) != 1 {
		t.Fatalf("%+v %v", only, err)
	}
	names := func(p uuid.UUID) string {
		cs, _ := st.SealedChannels(ctx, sc, "release.detected", nil, &p)
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(p1.ID); got != "all,one" {
		t.Fatalf("%s", got)
	}
	if got := names(p2.ID); got != "all" {
		t.Fatalf("a channel limited to another project must not receive it: %s", got)
	}
	// Back to every project; an empty list (not nil) clears the filter.
	none := []uuid.UUID{}
	if c, err := st.UpdateChannel(ctx, sc, only.ID, storage.ChannelPatch{ProjectIDs: &none}); err != nil || len(c.ProjectIDs) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	if got := names(p2.ID); got != "all,one" {
		t.Fatalf("%s", got)
	}
	// An update that does not mention the projects keeps them.
	one := []uuid.UUID{p1.ID}
	_, _ = st.UpdateChannel(ctx, sc, only.ID, storage.ChannelPatch{ProjectIDs: &one})
	if c, _ := st.UpdateChannel(ctx, sc, only.ID, storage.ChannelPatch{Events: events}); len(c.ProjectIDs) != 1 {
		t.Fatalf("%+v", c)
	}

	// A scheduled run is claimed once per key.
	key := "digest.weekly:" + uuid.NewString()
	if first, err := st.ClaimNotificationRun(ctx, sc, key); err != nil || !first {
		t.Fatalf("%v %v", first, err)
	}
	if again, err := st.ClaimNotificationRun(ctx, sc, key); err != nil || again {
		t.Fatalf("%v %v", again, err)
	}
	other := newWorkspace(t, pool, role.Owner)
	if first, _ := st.ClaimNotificationRun(ctx, other, key); !first {
		t.Fatal("keys are per workspace")
	}
	if n, err := storage.NewJobQueue(pool).EnqueueNotificationRun(ctx, "release.detected", "x:"+key); err != nil || n < 1 {
		t.Fatalf("a workspace with a subscribed channel gets a job: %d %v", n, err)
	}
}

func TestReachState(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Maintainer)
	p := newProject(t, st, sc, "reach")
	const key = "kit:dockerhub:logo"

	if err := st.SetReachState(ctx, sc, p.ID, key, "done", "uploaded"); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListReachState(ctx, sc, p.ID)
	if err != nil || len(got) != 1 || got[0].ItemKey != key || got[0].Status != "done" || got[0].Note != "uploaded" {
		t.Fatalf("list: %+v %v", got, err)
	}
	// Setting it again replaces the state: one row per item.
	if err := st.SetReachState(ctx, sc, p.ID, key, "dismissed", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.ListReachState(ctx, sc, p.ID); len(got) != 1 || got[0].Status != "dismissed" {
		t.Fatalf("upsert: %+v", got)
	}

	for name, call := range map[string]func() error{
		"status todo": func() error { return st.SetReachState(ctx, sc, p.ID, key, "todo", "") },
		"long note":   func() error { return st.SetReachState(ctx, sc, p.ID, key, "done", strings.Repeat("x", 501)) },
		"empty key":   func() error { return st.SetReachState(ctx, sc, p.ID, "", "done", "") },
		"huge key":    func() error { return st.SetReachState(ctx, sc, p.ID, strings.Repeat("k", 201), "done", "") },
	} {
		if err := call(); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}

	// A viewer reads but never writes.
	viewer, err := storage.NewWorkspaceScope(sc.WorkspaceID(), role.Viewer, "test:viewer")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.ListReachState(ctx, viewer, p.ID); err != nil || len(got) != 1 {
		t.Fatalf("viewer list: %+v %v", got, err)
	}
	if err := st.SetReachState(ctx, viewer, p.ID, key, "done", ""); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewer set: %v", err)
	}
	if err := st.ClearReachState(ctx, viewer, p.ID, key); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewer clear: %v", err)
	}

	// Another workspace can neither see nor write this project's state.
	other := newWorkspace(t, pool, role.Owner)
	if got, _ := st.ListReachState(ctx, other, p.ID); len(got) != 0 {
		t.Fatalf("cross-workspace list: %+v", got)
	}
	if err := st.SetReachState(ctx, other, p.ID, key, "done", "hijacked"); err == nil {
		t.Fatal("cross-workspace write must fail")
	}
	if got, _ := st.ListReachState(ctx, sc, p.ID); len(got) != 1 || got[0].Status != "dismissed" || got[0].Note != "" {
		t.Fatalf("another workspace must not change this project's state: %+v", got)
	}

	// Every write is in the audit log.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE workspace_id = $1 AND action IN ('reach.done', 'reach.dismissed')`, sc.WorkspaceID()).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit rows for sets: %d %v", n, err)
	}

	if err := st.ClearReachState(ctx, sc, p.ID, key); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearReachState(ctx, sc, p.ID, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("clearing twice: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE workspace_id = $1 AND action = 'reach.reopened'`, sc.WorkspaceID()).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows for clear: %d %v", n, err)
	}

	// Deleting the project removes its state.
	if err := st.SetReachState(ctx, sc, p.ID, key, "done", ""); err != nil {
		t.Fatal(err)
	}
	owner, _ := storage.NewWorkspaceScope(sc.WorkspaceID(), role.Owner, "test:owner")
	if err := st.DeleteProject(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM reach_state WHERE project_id = $1`, p.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("state must cascade with the project: %d %v", n, err)
	}
}

func TestInvitations(t *testing.T) {
	ctx := context.Background()
	invSalt = uuid.NewString()
	sub1, sub2, sub3, sub4, boss := "s1-"+invSalt, "s2-"+invSalt, "s3-"+invSalt, "s4-"+invSalt, "boss-"+invSalt
	pool := testPool(t)
	st := storage.NewStore(pool)
	id := storage.NewIdentity(pool)
	owner := newWorkspace(t, pool, role.Owner)
	viewer, _ := storage.NewWorkspaceScope(owner.WorkspaceID(), role.Viewer, "test:viewer")

	if _, err := st.CreateInvitation(ctx, viewer, role.Viewer, "", invHash(1)); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("a viewer must not invite: %v", err)
	}
	if _, err := st.ListInvitations(ctx, viewer); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("a viewer must not list invitations: %v", err)
	}
	inv, err := st.CreateInvitation(ctx, owner, role.Maintainer, "a@example.com", invHash(2))
	if err != nil {
		t.Fatal(err)
	}
	if inv.Status(time.Now()) != "pending" {
		t.Fatalf("status %s", inv.Status(time.Now()))
	}

	got, err := id.AcceptInvitation(ctx, invHash(2), "https://idp", sub1, "Ada")
	if err != nil || got.Role != role.Maintainer || got.Workspace.ID != owner.WorkspaceID() {
		t.Fatalf("accept: %+v %v", got, err)
	}
	ms, _ := id.Memberships(ctx, "https://idp", sub1)
	if len(ms) != 1 || ms[0].Role != role.Maintainer {
		t.Fatalf("memberships %+v", ms)
	}
	// Single use.
	if _, err := id.AcceptInvitation(ctx, invHash(2), "https://idp", sub2, ""); !errors.Is(err, storage.ErrInvitationInvalid) {
		t.Fatalf("a token works once: %v", err)
	}
	// Unknown token.
	if _, err := id.AcceptInvitation(ctx, invHash(99), "https://idp", sub2, ""); !errors.Is(err, storage.ErrInvitationInvalid) {
		t.Fatalf("unknown token: %v", err)
	}

	// Accepting never demotes an existing owner.
	low, _ := st.CreateInvitation(ctx, owner, role.Viewer, "", invHash(3))
	if err := st.UpsertMember(ctx, owner, storage.Member{Issuer: "https://idp", Subject: boss, Role: role.Owner}); err != nil {
		t.Fatal(err)
	}
	got, err = id.AcceptInvitation(ctx, invHash(3), "https://idp", boss, "")
	if err != nil || got.Role != role.Owner {
		t.Fatalf("owner demoted: %+v %v", got, err)
	}
	_ = low

	// Revoked and expired invitations cannot be accepted.
	rev, _ := st.CreateInvitation(ctx, owner, role.Viewer, "", invHash(4))
	if err := st.RevokeInvitation(ctx, owner, rev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := id.AcceptInvitation(ctx, invHash(4), "https://idp", sub3, ""); !errors.Is(err, storage.ErrInvitationInvalid) {
		t.Fatalf("revoked: %v", err)
	}
	if err := st.RevokeInvitation(ctx, owner, rev.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("second revoke: %v", err)
	}
	if _, err := st.CreateInvitation(ctx, owner, role.Viewer, "", invHash(5)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invitations SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, invHash(5)); err != nil {
		t.Fatal(err)
	}
	if _, err := id.AcceptInvitation(ctx, invHash(5), "https://idp", sub4, ""); !errors.Is(err, storage.ErrInvitationInvalid) {
		t.Fatalf("expired: %v", err)
	}

	// Every step is audited, and the log is owner-only.
	es, err := st.ListAudit(ctx, owner, storage.AuditFilter{Action: "invitation."})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range es {
		seen[e.Action]++
	}
	if seen["invitation.create"] != 4 || seen["invitation.accept"] != 2 || seen["invitation.revoke"] != 1 {
		t.Fatalf("audit %v", seen)
	}
	if _, err := st.ListAudit(ctx, viewer, storage.AuditFilter{}); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("audit log must be owner-only: %v", err)
	}
	// Cursor pagination.
	first, _ := st.ListAudit(ctx, owner, storage.AuditFilter{Limit: 2})
	second, _ := st.ListAudit(ctx, owner, storage.AuditFilter{Limit: 2, Before: first[1].ID})
	if len(first) != 2 || len(second) != 2 || second[0].ID >= first[1].ID {
		t.Fatalf("pagination: %+v %+v", first, second)
	}
	// Another workspace sees none of it.
	other := newWorkspace(t, pool, role.Owner)
	if es, _ := st.ListAudit(ctx, other, storage.AuditFilter{}); len(es) != 0 {
		t.Fatalf("audit leaked across workspaces: %d", len(es))
	}
}

// invSalt keeps token hashes unique across runs against the same database;
// TestInvitations draws a new one each run.
var invSalt = uuid.NewString()

func invHash(n byte) []byte {
	h := sha256.Sum256([]byte(invSalt + string(rune('a'+n))))
	return h[:]
}

func TestSyncFindingsDiff(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Maintainer)
	p := newProject(t, st, sc, "diff")
	f := func(fp string) storage.FindingInput {
		return storage.FindingInput{Rule: "r/" + fp, Severity: "low", Title: fp, Detail: map[string]any{}, Fingerprint: fp}
	}
	names := func(fs []storage.Finding) string {
		var out []string
		for _, x := range fs {
			out = append(out, x.Title)
		}
		return strings.Join(out, ",")
	}
	r, err := st.SyncFindingsDiff(ctx, sc, p.ID, "lint", []storage.FindingInput{f("a"), f("b")})
	if err != nil || names(r.Opened) != "a,b" || len(r.Resolved) != 0 {
		t.Fatalf("first run: %+v %v", r, err)
	}
	// Seen again is not opened again; a missing one resolves.
	r, _ = st.SyncFindingsDiff(ctx, sc, p.ID, "lint", []storage.FindingInput{f("b"), f("c")})
	if names(r.Opened) != "c" || names(r.Resolved) != "a" {
		t.Fatalf("second run: opened %q resolved %q", names(r.Opened), names(r.Resolved))
	}
	// A resolved finding that comes back is opened again.
	r, _ = st.SyncFindingsDiff(ctx, sc, p.ID, "lint", []storage.FindingInput{f("a"), f("b"), f("c")})
	if names(r.Opened) != "a" || len(r.Resolved) != 0 {
		t.Fatalf("third run: %+v", r)
	}
	// A dismissed finding is not opened again when seen again.
	all, _ := st.ListFindings(ctx, sc, p.ID, "lint", "open")
	if err := st.SetFindingStatus(ctx, sc, p.ID, all[0].ID, "dismissed"); err != nil {
		t.Fatal(err)
	}
	r, _ = st.SyncFindingsDiff(ctx, sc, p.ID, "lint", []storage.FindingInput{f("a"), f("b"), f("c")})
	if len(r.Opened) != 0 || len(r.Resolved) != 0 {
		t.Fatalf("fourth run: %+v", r)
	}
}

func TestBreakdowns(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Maintainer)
	p := newProject(t, st, sc, "brk")
	ds, err := st.ListDistributions(ctx, sc, p.ID)
	if err != nil || len(ds) == 0 {
		t.Fatalf("%v %v", ds, err)
	}
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	pts := []storage.BreakdownPoint{
		{Dimension: storage.DimCountry, Key: "US", Day: day, Value: 60, Quality: storage.QualityComplete},
		{Dimension: storage.DimCountry, Key: "FR", Day: day, Value: 40, Quality: storage.QualityComplete},
		{Dimension: storage.DimCountry, Key: "US", Day: day.AddDate(0, 0, 1), Value: 61, Quality: storage.QualityComplete},
		{Dimension: storage.DimVersion, Key: "1.0", Day: day, Value: 100, Quality: storage.QualityComplete},
	}
	for range 2 { // idempotent
		if err := st.UpsertBreakdown(ctx, sc, ds[0].ID, "active_installs", pts); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Breakdowns(ctx, sc, p.ID, "active_installs", storage.DimCountry, day, day.AddDate(0, 0, 7))
	if err != nil || len(got) != 2 || got[0].Key != "FR" || got[1].Key != "US" || len(got[1].Points) != 2 || got[1].Points[1].Value != 61 {
		t.Fatalf("%+v %v", got, err)
	}
	// Another workspace sees nothing, and an unknown dimension is refused.
	other := newWorkspace(t, pool, role.Maintainer)
	if g, _ := st.Breakdowns(ctx, other, p.ID, "active_installs", storage.DimCountry, day, day); len(g) != 0 {
		t.Fatal("breakdowns leaked across workspaces")
	}
	bad := []storage.BreakdownPoint{{Dimension: "planet", Key: "x", Day: day, Value: 1, Quality: storage.QualityComplete}}
	if err := st.UpsertBreakdown(ctx, sc, ds[0].ID, "active_installs", bad); err == nil {
		t.Fatal("an unknown dimension must be refused")
	}
}

func TestBackfillNeverOverwritesNorLeaksAcrossWorkspaces(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	st := storage.NewStore(pool)
	sc := newWorkspace(t, pool, role.Maintainer)
	p := newProject(t, st, sc, "bf")
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	d1, d2 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := st.UpsertNativeDaily(ctx, sc, ds[0].ID, "downloads", []storage.DailyPoint{{Day: d2, Value: 50, Quality: storage.QualityComplete}}); err != nil {
		t.Fatal(err)
	}
	added, err := st.InsertNativeDailyIfAbsent(ctx, sc, ds[0].ID, "downloads", "pypi_bigquery", []storage.DailyPoint{
		{Day: d1, Value: 40, Quality: storage.QualityEstimated}, {Day: d2, Value: 999, Quality: storage.QualityEstimated},
	})
	if err != nil || added != 1 {
		t.Fatalf("added %d, %v", added, err)
	}
	series, _ := st.DailySeries(ctx, sc, p.ID, "downloads", d1, d2)
	if pts := series[ds[0].ID]; len(pts) != 2 || pts[0].Value != 40 || pts[0].Quality != storage.QualityEstimated || pts[1].Value != 50 || pts[1].Quality != storage.QualityComplete {
		t.Fatalf("a day that has a value must be left alone: %+v", pts)
	}
	first, ok, err := st.EarliestDaily(ctx, sc, ds[0].ID, "downloads")
	if err != nil || !ok || !first.Equal(d1) {
		t.Fatalf("earliest: %v %v %v", first, ok, err)
	}
	// Needs maintainer; and a distribution of another workspace is not writable.
	viewer, _ := storage.NewWorkspaceScope(sc.WorkspaceID(), role.Viewer, "test:viewer")
	if _, err := st.InsertNativeDailyIfAbsent(ctx, viewer, ds[0].ID, "downloads", "x", []storage.DailyPoint{{Day: d1, Value: 1, Quality: storage.QualityEstimated}}); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
	other := newWorkspace(t, pool, role.Maintainer)
	n, err := st.InsertNativeDailyIfAbsent(ctx, other, ds[0].ID, "downloads", "x", []storage.DailyPoint{{Day: d1.AddDate(0, 0, -5), Value: 1, Quality: storage.QualityEstimated}})
	if err == nil && n != 0 {
		t.Fatal("a distribution of another workspace was written")
	}
}
