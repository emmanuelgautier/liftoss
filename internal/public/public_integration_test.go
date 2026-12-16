// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

func get(t *testing.T, srv *httptest.Server, path string, hdr map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestBadgesAndPublicJSON(t *testing.T) {
	dsn := os.Getenv("LIFTOSS_TEST_DSN")
	if dsn == "" {
		t.Skip("LIFTOSS_TEST_DSN not set")
	}
	ctx := context.Background()
	if err := storage.MigrateUp(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := storage.NewPool(ctx, dsn, config.PoolConfig{MaxConns: 4}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	slug := "w-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	w, _ := storage.NewOperator(pool).CreateWorkspace(ctx, slug, slug)
	sc, _ := storage.NewWorkspaceScope(w.ID, role.Owner, "test")
	st := storage.NewStore(pool)
	p, err := st.CreateProject(ctx, sc, storage.Project{Slug: "widget", Name: "widget", RepoURL: "https://github.com/acme/widget",
		RepoOwner: "acme", RepoName: "widget", VerificationToken: "secret-token-value"})
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := st.ListDistributions(ctx, sc, p.ID)
	gh := ds[0]
	docker, _ := st.CreateDistribution(ctx, sc, storage.Distribution{ProjectID: p.ID, Registry: "dockerhub", Identifier: "acme/widget", Enabled: true})
	now := time.Now()
	_ = st.InsertSnapshots(ctx, sc, gh.ID, []storage.Snapshot{{Metric: metric.DownloadsTotal, Value: 13653, Quality: storage.QualityComplete, FetchedAt: now},
		{Metric: metric.Stars, Value: 292, Quality: storage.QualityComplete, FetchedAt: now}})
	_ = st.InsertSnapshots(ctx, sc, docker.ID, []storage.Snapshot{{Metric: metric.DownloadsTotal, Value: 16301, Quality: storage.QualityComplete, FetchedAt: now}})
	yesterday := now.UTC().AddDate(0, 0, -1)
	_ = st.UpsertNativeDaily(ctx, sc, gh.ID, metric.Views, []storage.DailyPoint{{Day: yesterday, Value: 42, Quality: storage.QualityComplete}})

	cfg := config.PublicConfig{BadgeCacheTTL: time.Hour, RateLimit: config.RateLimitConfig{RequestsPerSec: 100, Burst: 100}}
	newServer := func() *httptest.Server {
		srv := httptest.NewServer(New(cfg, storage.NewPublicStore(pool), slog.New(slog.DiscardHandler)).Handler())
		t.Cleanup(srv.Close)
		return srv
	}
	srv := newServer()

	// Private: identical to a project that does not exist.
	_, private := get(t, srv, "/badge/"+slug+"/widget.svg", nil)
	_, missing := get(t, srv, "/badge/"+slug+"/nope.svg", nil)
	if !strings.Contains(private, "not found") || private != missing {
		t.Fatal("a private project must look exactly like a missing one")
	}
	if resp, _ := get(t, srv, "/api/v1/projects/"+slug+"/widget", nil); resp.StatusCode != 404 {
		t.Fatalf("private project JSON: %d", resp.StatusCode)
	}
	resp0, privatePage := get(t, srv, "/p/"+slug+"/widget", nil)
	_, missingPage := get(t, srv, "/p/"+slug+"/nope", nil)
	if resp0.StatusCode != 404 || privatePage != missingPage || strings.Contains(privatePage, "acme/widget") {
		t.Fatalf("a private project's page must look exactly like a missing one: %d", resp0.StatusCode)
	}

	pub := storage.VisibilityPublic
	if _, err := st.UpdateProject(ctx, sc, p.ID, storage.ProjectPatch{Visibility: &pub}); err != nil {
		t.Fatal(err)
	}
	// A fresh server: the not-found answers above are cached (for at most a
	// minute, see cache.put).
	srv = newServer()
	resp, svg := get(t, srv, "/badge/"+slug+"/widget/dockerhub.svg", nil)
	if resp.StatusCode != 200 || !strings.Contains(svg, "16.3k") || resp.Header.Get("Content-Type") != "image/svg+xml; charset=utf-8" {
		t.Fatalf("%d %s", resp.StatusCode, svg)
	}
	if resp.Header.Get("Set-Cookie") != "" || !strings.Contains(resp.Header.Get("Cache-Control"), "max-age=3600") {
		t.Fatalf("headers: %v", resp.Header)
	}
	if r2, _ := get(t, srv, "/badge/"+slug+"/widget/dockerhub.svg", map[string]string{"If-None-Match": resp.Header.Get("ETag")}); r2.StatusCode != 304 {
		t.Fatalf("conditional request: %d", r2.StatusCode)
	}
	_, js := get(t, srv, "/badge/"+slug+"/widget/github.json", nil)
	var shields map[string]any
	if err := json.Unmarshal([]byte(js), &shields); err != nil || shields["schemaVersion"] != float64(1) || shields["message"] != "292" {
		t.Fatalf("shields endpoint: %s", js)
	}

	resp, body := get(t, srv, "/api/v1/projects/"+slug+"/widget", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode, body)
	}
	for _, leak := range []string{"secret-token-value", "views_14d", "Views", "credential_id", "last_error"} {
		if strings.Contains(body, leak) {
			t.Errorf("public JSON leaks %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, `"registries":2`) {
		t.Errorf("registries: %s", body)
	}

	resp, page := get(t, srv, "/p/"+slug+"/widget", nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("page: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"<h1>widget</h1>", "16,301", "13,653", "Docker Hub", "https://github.com/acme/widget"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, leak := range []string{"secret-token-value", "<script", "views_14d", "42"} {
		if strings.Contains(page, leak) {
			t.Errorf("page contains %q", leak)
		}
	}

	if resp, _ := get(t, srv, "/badge/"+slug+"/widget/quay.svg", nil); resp.StatusCode != 404 {
		t.Fatalf("unknown registry: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/badge/"+slug+"/widget.svg", nil)
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", r.StatusCode)
	}
}

func TestRenderBadgeEscapes(t *testing.T) {
	svg := string(renderBadge(`<script>`, `a&b"`, "#007ec6"))
	if strings.Contains(svg, "<script>") || !strings.Contains(svg, "&lt;script&gt;") || !strings.Contains(svg, "a&amp;b&#34;") {
		t.Fatal(svg)
	}
}

func TestNotFoundIsCachedBriefly(t *testing.T) {
	c := &cache{ttl: time.Hour, entries: map[string]cacheEntry{}}
	c.put("/missing", cacheEntry{status: http.StatusOK, short: true})
	c.put("/found", cacheEntry{status: http.StatusOK})
	if exp := c.entries["/missing"].expires; time.Until(exp) > time.Minute {
		t.Fatal("not-found answers must expire within a minute")
	}
	if exp := c.entries["/found"].expires; time.Until(exp) < 59*time.Minute {
		t.Fatal("found answers use the configured TTL")
	}
}

func TestTelemetryEndToEnd(t *testing.T) {
	dsn := os.Getenv("LIFTOSS_TEST_DSN")
	if dsn == "" {
		t.Skip("LIFTOSS_TEST_DSN not set")
	}
	ctx := context.Background()
	if err := storage.MigrateUp(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := storage.NewPool(ctx, dsn, config.PoolConfig{MaxConns: 4}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	slug := "w-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	w, _ := storage.NewOperator(pool).CreateWorkspace(ctx, slug, slug)
	sc, _ := storage.NewWorkspaceScope(w.ID, role.Owner, "test")
	st := storage.NewStore(pool)
	p, err := st.CreateProject(ctx, sc, storage.Project{Slug: "widget", Name: "widget", RepoURL: "https://github.com/acme/widget",
		RepoOwner: "acme", RepoName: "widget", VerificationToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	on, id := true, telemetry.NewID()
	if p, err = st.UpdateProject(ctx, sc, p.ID, storage.ProjectPatch{TelemetryEnabled: &on, TelemetryID: &id}); err != nil || p.TelemetryID == nil || *p.TelemetryID != id {
		t.Fatal(err, p.TelemetryID)
	}
	// Turning it on again keeps the ID.
	other := telemetry.NewID()
	if p, _ = st.UpdateProject(ctx, sc, p.ID, storage.ProjectPatch{TelemetryEnabled: &on, TelemetryID: &other}); *p.TelemetryID != id {
		t.Fatal("the telemetry ID must not change when telemetry is turned on again")
	}
	if _, err := st.PutTelemetryLink(ctx, sc, p.ID, storage.TelemetryLink{Name: "install.sh", TargetURL: "https://example.com/install.sh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkProjectVerified(ctx, sc, p.ID, "repo_file", ""); err != nil {
		t.Fatal(err)
	}
	viewer, _ := storage.NewWorkspaceScope(w.ID, role.Viewer, "viewer")
	if _, err := st.PutTelemetryLink(ctx, viewer, p.ID, storage.TelemetryLink{Name: "x", TargetURL: "https://example.com/"}); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("viewers must not add links: %v", err)
	}

	cfg := config.PublicConfig{BaseURL: "https://badges.example.com", RateLimit: config.RateLimitConfig{RequestsPerSec: 100, Burst: 100},
		Telemetry: config.TelemetryConfig{Enabled: true, MinBreakdownCount: 1, FlushInterval: time.Minute,
			RateLimit: config.RateLimitConfig{RequestsPerSec: 100, Burst: 100}}}
	s := New(cfg, storage.NewPublicStore(pool), slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ua := map[string]string{"User-Agent": "curl/8.5.0"}
	for range 2 {
		get(t, srv, "/p/"+id+".svg", ua)
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/r/"+id+"/install.sh", nil)
	req.Header.Set("User-Agent", "curl/8.5.0")
	resp, err := noRedirect.Do(req)
	if err != nil || resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://example.com/install.sh" {
		t.Fatal(err, resp.StatusCode)
	}
	resp.Body.Close()
	if err := s.FlushTelemetry(ctx); err != nil {
		t.Fatal(err)
	}
	// Flushing twice adds up.
	get(t, srv, "/p/"+id+".svg", ua)
	_ = s.FlushTelemetry(ctx)

	today := time.Now().UTC()
	rows, err := st.TelemetryDaily(ctx, sc, p.ID, today.AddDate(0, 0, -1), today)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, r := range rows {
		got[r.Kind+"/"+r.DimKey+"/"+r.DimValue] = r.Count
	}
	if got["pixel//"] != 3 || got["pixel/unique/"] != 1 || got["redirect/asset/install.sh"] != 1 {
		t.Fatalf("%v", got)
	}

	// Rotating the ID retires the old URLs (after the lookup cache expires).
	if _, err := st.RotateTelemetryID(ctx, sc, p.ID, telemetry.NewID()); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.NewPublicStore(pool).ResolveTelemetry(ctx, id); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("old ID still resolves: %v", err)
	}
	// Turning telemetry off: the scope can no longer count.
	off := false
	p, _ = st.UpdateProject(ctx, sc, p.ID, storage.ProjectPatch{TelemetryEnabled: &off})
	tp, err := storage.NewPublicStore(pool).ResolveTelemetry(ctx, *p.TelemetryID)
	if err != nil || tp.Enabled || tp.Scope.Valid() || tp.Links["install.sh"] == "" {
		t.Fatalf("%+v %v", tp, err)
	}
}
