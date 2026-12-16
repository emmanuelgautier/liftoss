// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/dockerhub"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/connectors/gomod"
	"github.com/emmanuelgautier/liftoss/internal/connectors/npm"
	"github.com/emmanuelgautier/liftoss/internal/connectors/pypi"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func setup(t *testing.T) (*storage.Store, storage.WorkspaceScope, storage.Project) {
	t.Helper()
	dsn := os.Getenv("LIFTOSS_TEST_DSN")
	if dsn == "" {
		t.Skip("LIFTOSS_TEST_DSN not set")
	}
	if err := storage.MigrateUp(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := storage.NewPool(context.Background(), dsn, config.PoolConfig{MaxConns: 4}, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	slug := "w-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	w, err := storage.NewOperator(pool).CreateWorkspace(context.Background(), slug, slug)
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := storage.NewWorkspaceScope(w.ID, role.Owner, "system:worker")
	st := storage.NewStore(pool)
	p, err := st.CreateProject(context.Background(), sc, storage.Project{
		Slug: "widget", Name: "widget", RepoURL: "https://github.com/acme/widget",
		RepoOwner: "acme", RepoName: "widget", VerificationToken: "tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, sc, p
}

// manifestBody is served as the fixture repository's .liftoss.yaml.
var manifestBody = "version: 1\nlisting:\n  one_liner: Scan your APIs for security vulnerabilities and weaknesses.\nreach:\n  types: [cli]\n"

func testSet(t *testing.T) *all.Set {
	t.Helper()
	base := "/v2/namespaces/acme/repositories/widget"
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/widget":                              {File: "../connectors/github/testdata/repo.json"},
		"/repos/acme/widget/releases?per_page=100&page=1": {File: "../connectors/github/testdata/releases.json"},
		base: {File: "../connectors/dockerhub/testdata/repo.json"},
		base + "/tags?page_size=100&ordering=last_updated":         {File: "../connectors/dockerhub/testdata/tags.json"},
		"/api/v1/registries/hub.docker.com/packages/acme%2Fwidget": {Body: `{"dependent_packages_count":3,"dependent_repos_count":null}`},
		"/downloads/range/2025-11-07:2026-11-06/is-number":         {File: "../connectors/npm/testdata/range.json"},
		"/repos/acme/widget/contents/.liftoss.yaml":                {Body: manifestBody},
	})
	return &all.Set{
		HTTP: hc, GitHub: github.New(hc, srv.URL, ""), NPM: npm.New(hc, srv.URL, srv.URL), PyPI: pypi.New(hc, srv.URL, srv.URL, false),
		DockerHub: dockerhub.New(hc, srv.URL).WithRegistry(srv.URL, srv.URL), Go: gomod.New(hc, srv.URL), Ecosystems: ecosystems.New(hc, srv.URL),
	}
}

func job(t *testing.T, id uuid.UUID) storage.Job {
	b, _ := json.Marshal(map[string]any{"distribution_id": id})
	return storage.Job{Payload: b}
}

func TestCollectStoresEverything(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	c := &Collector{Store: st, Set: testSet(t), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour, BackfillDays: 365}, Log: slog.New(slog.DiscardHandler)}
	c.Register(New(config.WorkerConfig{}, nil, slog.New(slog.DiscardHandler)))

	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	gh := ds[0]
	docker, err := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "dockerhub", Identifier: "acme/widget", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []storage.Distribution{gh, docker} {
		if err := c.Collect(ctx, sc, job(t, d.ID)); err != nil {
			t.Fatalf("%s: %v", d.Registry, err)
		}
	}

	snaps, err := st.LatestSnapshots(ctx, sc, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, s := range snaps[docker.ID] {
		got[s.Source+":"+s.Metric] = s.Value
	}
	if got["registry:"+metric.DownloadsTotal] != 16301 || got["ecosystems:"+metric.DependentPkgs] != 3 {
		t.Fatalf("docker snapshots: %v", got)
	}
	if _, ok := got["ecosystems:"+metric.DependentRepos]; ok {
		t.Fatal("a null from ecosyste.ms must not be stored")
	}

	listings, _ := st.LatestListings(ctx, sc, p.ID)
	versions := map[uuid.UUID]string{}
	for _, l := range listings {
		versions[l.DistributionID] = l.LatestVersion
	}
	if versions[gh.ID] != "v0.10.0" || versions[docker.ID] != "v0.10.0" {
		t.Fatalf("listings: %v", versions)
	}
	// The manifest's reach section travels with the GitHub listing.
	for _, l := range listings {
		if l.DistributionID != gh.ID {
			continue
		}
		var gl connectors.Listing
		if err := json.Unmarshal(l.Data, &gl); err != nil {
			t.Fatal(err)
		}
		if r, _ := gl.Extra["manifest_reach"].(map[string]any); r == nil || len(r["types"].([]any)) != 1 {
			t.Fatalf("manifest_reach: %v", gl.Extra["manifest_reach"])
		}
	}
	events, _ := st.ListEvents(ctx, sc, p.ID, time.Unix(0, 0), time.Now().Add(time.Hour))
	if len(events) < 35 {
		t.Fatalf("release events: %d", len(events))
	}
	d, _ := st.GetDistribution(ctx, sc, docker.ID)
	if d.LastCollectedAt == nil || d.LastError != "" || !d.NextCollectAt.After(time.Now().Add(23*time.Hour)) {
		t.Fatalf("schedule: %+v", d)
	}
	// Collecting again the same day is idempotent for events and listings.
	if err := c.Collect(ctx, sc, job(t, docker.ID)); err != nil {
		t.Fatal(err)
	}
	again, _ := st.ListEvents(ctx, sc, p.ID, time.Unix(0, 0), time.Now().Add(time.Hour))
	if len(again) != len(events) {
		t.Fatalf("events duplicated: %d -> %d", len(events), len(again))
	}
}

func TestCollectNotFoundIsRecorded(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	c := &Collector{Store: st, Set: testSet(t), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now}
	d, _ := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "npm", Identifier: "does-not-exist", Enabled: true})
	if err := c.Collect(ctx, sc, job(t, d.ID)); err != nil {
		t.Fatalf("a missing package is not a job failure: %v", err)
	}
	d, _ = st.GetDistribution(ctx, sc, d.ID)
	if !strings.Contains(d.LastError, "not found") {
		t.Fatalf("last_error: %q", d.LastError)
	}
}

func TestBackfill(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	c := &Collector{Store: st, Set: testSet(t), Cfg: config.WorkerConfig{BackfillDays: 365}, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	d, _ := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "npm", Identifier: "is-number", Enabled: true})
	if err := c.Backfill(ctx, sc, job(t, d.ID)); err != nil {
		t.Fatal(err)
	}
	totals, _ := st.DailyTotals(ctx, sc, p.ID, metric.Downloads)
	if tot := totals[d.ID]; tot.Days != 30 || tot.Sum != 727331503 || !tot.Complete {
		t.Fatalf("backfill: %+v", tot)
	}
	d, _ = st.GetDistribution(ctx, sc, d.ID)
	if d.BackfilledAt == nil {
		t.Fatal("not marked backfilled")
	}
}

func TestCredentialNotDecryptedForUnverifiedProject(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	key, _ := secrets.GenerateKey()
	kr, _ := secrets.NewLocalKeyring(key)
	sealer := secrets.NewSealer(kr)
	sealed, err := sealer.Seal(ctx, []byte("token"), secrets.CredentialAAD(sc.WorkspaceID().String(), "github_token"))
	if err != nil {
		t.Fatal(err)
	}
	cred, err := st.CreateCredential(ctx, sc, storage.Credential{Kind: "github_token", Name: "gh", Scopes: []string{"metadata:read"}},
		storage.Sealed{KeyID: sealed.KeyID, WrappedKey: sealed.WrappedKey, Ciphertext: sealed.Ciphertext})
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	gh := ds[0]
	if _, err := st.UpdateDistribution(ctx, sc, gh.ID, storage.DistributionPatch{CredentialID: &cred.ID}); err != nil {
		t.Fatal(err)
	}
	c := &Collector{Store: st, Set: testSet(t), Sealer: sealer, Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour},
		Log: slog.New(slog.DiscardHandler), Now: time.Now}
	if err := c.Collect(ctx, sc, job(t, gh.ID)); err != nil {
		t.Fatal(err)
	}
	creds, _ := st.ListCredentials(ctx, sc)
	if creds[0].LastUsedAt != nil {
		t.Fatal("a credential must not be decrypted for an unverified project")
	}
	ls, _ := st.LatestListings(ctx, sc, p.ID)
	if len(ls) == 0 || !strings.Contains(string(ls[0].Data), "only collected once ownership is verified") {
		t.Fatalf("the reason must be shown: %v", ls)
	}
}

func TestListingLintFindings(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	c := &Collector{Store: st, Set: testSet(t), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now}
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	docker, _ := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "dockerhub", Identifier: "acme/widget", Enabled: true})
	for _, id := range []uuid.UUID{ds[0].ID, docker.ID} {
		if err := c.Collect(ctx, sc, job(t, id)); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := st.ListFindings(ctx, sc, p.ID, "lint", "open")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]storage.Finding{}
	for _, f := range fs {
		got[f.Rule] = f
	}
	for _, rule := range []string{"github/description-drift", "dockerhub/description-drift"} {
		f, ok := got[rule]
		if !ok || f.DistributionID == nil || !strings.Contains(string(f.Detail), "Scan your APIs") {
			t.Fatalf("%s: %+v (all: %v)", rule, f, got)
		}
	}
	// The manifest changes to match: the drift findings are resolved.
	manifestBody = "version: 1\nlisting:\n  one_liner: API Security Vulnerability Scanner designed to help you secure your APIs.\n"
	defer func() { manifestBody = "" }()
	c.Set = testSet(t)
	if err := c.Collect(ctx, sc, job(t, ds[0].ID)); err != nil {
		t.Fatal(err)
	}
	fs, _ = st.ListFindings(ctx, sc, p.ID, "lint", "resolved")
	if len(fs) < 2 {
		t.Fatalf("drift findings must resolve: %+v", fs)
	}
}

func TestSecurityFindings(t *testing.T) {
	ctx := context.Background()
	st, sc, p := setup(t)
	c := &Collector{Store: st, Set: testSet(t), Cfg: config.WorkerConfig{CollectInterval: 24 * time.Hour}, Log: slog.New(slog.DiscardHandler), Now: time.Now}
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	if err := c.Collect(ctx, sc, job(t, ds[0].ID)); err != nil {
		t.Fatal(err)
	}
	// The fixture repository has no SECURITY.md (every unknown path is a
	// 404); private vulnerability reporting and branch protection are
	// unknown, so they produce nothing.
	fs, err := st.ListFindings(ctx, sc, p.ID, "security", "open")
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]storage.Finding{}
	for _, f := range fs {
		rules[f.Rule] = f
	}
	if f, ok := rules["baseline/security-policy"]; !ok || f.DistributionID == nil || !strings.Contains(string(f.Detail), "SECURITY.md") {
		t.Fatalf("security policy: %+v", rules)
	}
	if _, ok := rules["baseline/private-vulnerability-reporting"]; ok {
		t.Fatal("an unknown fact must not produce a finding")
	}

	// A release tag re-pointed within the window is an alert.
	docker, _ := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "dockerhub", Identifier: "o/i", Enabled: true})
	for _, digest := range []string{"sha256:old", "sha256:new"} {
		l := map[string]any{"latest_version": "v1.0.0", "security": map[string]any{"tag_digests": map[string]string{"v1.0.0": digest}}}
		if _, err := st.RecordListing(ctx, sc, docker.ID, "v1.0.0", nil, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SecureProject(ctx, sc, p); err != nil {
		t.Fatal(err)
	}
	fs, _ = st.ListFindings(ctx, sc, p.ID, "security", "open")
	found := false
	for _, f := range fs {
		if f.Rule == "docker/tag-repointed" {
			found = f.Severity == "high" && strings.Contains(string(f.Detail), `"alert": true`) && strings.Contains(string(f.Detail), "sha256:old")
		}
	}
	if !found {
		t.Fatalf("tag re-pointed: %+v", fs)
	}
}
