// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/authn"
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
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/verify"
)

type env struct {
	t   *testing.T
	srv *httptest.Server
	op  *storage.Operator
	s   *Server
	st  *storage.Store
}

func newEnv(t *testing.T) *env {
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
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Auth.Methods = []config.AuthMethod{config.AuthMethodAPIKey}

	fake, hc := connectortest.New(t, map[string]connectortest.Route{
		"/repos/acme/widget":                 {File: "../connectors/github/testdata/repo.json"},
		"/repos/acme/widget/contents/":       {Body: `[{"name":"go.mod","path":"go.mod","type":"file"}]`},
		"/repos/acme/widget/contents/go.mod": {Body: "module github.com/acme/widget\n"},
		"/github.com/acme/widget/@latest":    {Body: `{"Version":"v0.10.0","Time":"2026-08-30T09:06:59Z"}`},
	})
	set := &all.Set{
		HTTP: hc, GitHub: github.New(hc, fake.URL, ""), NPM: npm.New(hc, fake.URL, fake.URL), PyPI: pypi.New(hc, fake.URL, fake.URL, false),
		DockerHub: dockerhub.New(hc, fake.URL), Go: gomod.New(hc, fake.URL), Ecosystems: ecosystems.New(hc, fake.URL),
	}
	s := New(Deps{
		Config: cfg, Store: storage.NewStore(pool), Log: slog.New(slog.DiscardHandler),
		Verifier:   authn.New(cfg.Auth, authn.NewCache(storage.NewIdentity(pool), 0), nil),
		Connectors: set, Verify: &verify.Verifier{GitHub: set.GitHub},
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, op: storage.NewOperator(pool), s: s, st: s.Store}
}

// key creates a workspace and an API key with the given scopes in it.
func (e *env) key(scopes ...string) (string, string) {
	e.t.Helper()
	raw, slug, _ := e.keyWS(scopes...)
	return raw, slug
}

// keyWS is key that also returns the workspace id.
func (e *env) keyWS(scopes ...string) (string, string, uuid.UUID) {
	e.t.Helper()
	slug := "w-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	w, err := e.op.CreateWorkspace(context.Background(), slug, slug)
	if err != nil {
		e.t.Fatal(err)
	}
	g, err := apikey.New()
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.op.CreateAPIKey(context.Background(), w.ID, storage.APIKey{Name: "test", Prefix: g.Display, Scopes: scopes}, g.Hash); err != nil {
		e.t.Fatal(err)
	}
	return g.Raw, slug, w.ID
}

func (e *env) do(key, method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestProjectLifecycle(t *testing.T) {
	e := newEnv(t)
	key, _ := e.key(apikey.ScopeWrite)

	code, disc := e.do(key, "POST", "/api/v1/discover", map[string]any{"repo_url": "https://github.com/acme/widget"})
	if code != 200 || len(disc["candidates"].([]any)) == 0 {
		t.Fatalf("discover: %d %v", code, disc)
	}

	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{
		"repo_url":      "https://github.com/acme/widget",
		"distributions": []map[string]any{{"registry": "go", "identifier": "github.com/acme/widget"}, {"registry": "dockerhub", "identifier": "acme/widget"}},
	})
	if code != 201 || p["slug"] != "widget" || p["description"] == "" || p["verification_token"] != nil {
		t.Fatalf("create: %d %v (the verification token is never in a project response)", code, p)
	}
	if code, _ := e.do(key, "POST", "/api/v1/projects", map[string]any{"repo_url": "https://github.com/acme/widget"}); code != 409 {
		t.Fatalf("duplicate slug: %d", code)
	}

	code, ds := e.do(key, "GET", "/api/v1/projects/widget/distributions", nil)
	if code != 200 || len(ds["items"].([]any)) != 3 {
		t.Fatalf("distributions: %d %v", code, ds)
	}
	if code, _ := e.do(key, "POST", "/api/v1/projects/widget/distributions", map[string]any{"registry": "quay", "identifier": "a/b"}); code != 400 {
		t.Fatalf("unsupported registry: %d", code)
	}
	if code, _ := e.do(key, "POST", "/api/v1/projects/widget/distributions", map[string]any{"registry": "npm", "identifier": "../x"}); code != 400 {
		t.Fatalf("invalid identifier: %d", code)
	}

	code, disc = e.do(key, "GET", "/api/v1/projects/widget/discover", nil)
	if code != 200 || disc["candidates"].([]any)[0].(map[string]any)["already_added"] != true {
		t.Fatalf("rediscover marks existing distributions: %d %v", code, disc)
	}

	code, o := e.do(key, "GET", "/api/v1/projects/widget/overview", nil)
	if code != 200 || len(o["cards"].([]any)) != 3 {
		t.Fatalf("overview: %d %v", code, o)
	}
	for _, tot := range o["totals"].([]any) {
		if m := tot.(map[string]any); m["value"] != nil || m["quality"] != "unavailable" {
			t.Fatalf("nothing collected yet must read as unavailable: %v", m)
		}
	}
	for _, path := range []string{"/series", "/series?metric=views&from=2026-01-01&to=2026-02-01", "/propagation", "/listings", "/listings/kit", "/findings", "/events", "/telemetry"} {
		if code, body := e.do(key, "GET", "/api/v1/projects/widget"+path, nil); code != 200 {
			t.Errorf("%s: %d %v", path, code, body)
		}
	}
	if code, _ := e.do(key, "GET", "/api/v1/projects/widget/series?metric=bogus", nil); code != 400 {
		t.Fatalf("unknown metric: %d", code)
	}
	if code, _ := e.do(key, "POST", "/api/v1/projects/widget/collect", nil); code != 202 {
		t.Fatalf("collect: %d", code)
	}
	code, ev := e.do(key, "POST", "/api/v1/projects/widget/events", map[string]any{"occurred_at": "2026-11-01T10:00:00Z", "title": "Show HN"})
	if code != 201 {
		t.Fatalf("annotation: %d %v", code, ev)
	}

	// API keys act as maintainers at most: owner actions are refused.
	if code, _ := e.do(key, "GET", "/api/v1/projects/widget/verification", nil); code != 403 {
		t.Fatalf("verification is owner-only: %d", code)
	}
	if code, _ := e.do(key, "PATCH", "/api/v1/projects/widget", map[string]any{"visibility": "public"}); code != 403 {
		t.Fatalf("visibility is owner-only: %d", code)
	}
	if code, _ := e.do(key, "DELETE", "/api/v1/projects/widget", nil); code != 403 {
		t.Fatalf("delete is owner-only: %d", code)
	}
	code, tel := e.do(key, "GET", "/api/v1/projects/widget/telemetry", nil)
	if code != 200 || tel["enabled"] != false || tel["endpoints"] != nil || len(tel["kinds"].([]any)) != 4 {
		t.Fatalf("telemetry: %d %v", code, tel)
	}
	// Off on the instance by default: refused even before the role check.
	if code, _ := e.do(key, "PATCH", "/api/v1/projects/widget", map[string]any{"telemetry_enabled": true}); code != 400 {
		t.Fatalf("telemetry is off on the instance: %d", code)
	}
	e.s.Config.Public.Telemetry.Enabled = true
	if code, _ := e.do(key, "PATCH", "/api/v1/projects/widget", map[string]any{"telemetry_enabled": true}); code != 403 {
		t.Fatalf("telemetry is owner-only: %d", code)
	}
	if code, _ := e.do(key, "PUT", "/api/v1/projects/widget/telemetry/links/install.sh", map[string]any{"target_url": "https://example.com/i.sh"}); code != 403 {
		t.Fatalf("links are owner-only: %d", code)
	}
	if code, _ := e.do(key, "PUT", "/api/v1/projects/widget/telemetry/links/install.sh", map[string]any{"target_url": "http://example.com/i.sh"}); code != 400 {
		t.Fatalf("links must be https: %d", code)
	}
}

func TestTenantIsolationAndScopes(t *testing.T) {
	e := newEnv(t)
	a, _ := e.key(apikey.ScopeWrite)
	b, _ := e.key(apikey.ScopeWrite)
	if code, _ := e.do(a, "POST", "/api/v1/projects", map[string]any{"repo_url": "https://github.com/acme/widget"}); code != 201 {
		t.Fatal(code)
	}
	if code, _ := e.do(b, "GET", "/api/v1/projects/widget", nil); code != 404 {
		t.Fatalf("another workspace must not see the project: %d", code)
	}
	if code, _ := e.do(b, "GET", "/api/v1/projects/widget/overview", nil); code != 404 {
		t.Fatalf("overview across workspaces: %d", code)
	}
	ro, _ := e.key(apikey.ScopeRead)
	if code, _ := e.do(ro, "POST", "/api/v1/projects", map[string]any{"repo_url": "https://github.com/acme/widget"}); code != 403 {
		t.Fatalf("read-only key cannot write: %d", code)
	}
	if code, _ := e.do("lft_nope", "GET", "/api/v1/projects", nil); code != 401 {
		t.Fatalf("bad key: %d", code)
	}
}

func TestMCPEndpoint(t *testing.T) {
	e := newEnv(t)
	post := func(key string) (*http.Response, string) {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp, _ := post("")
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="`) {
		t.Fatalf("401 must point at the protected resource metadata: %d %v", resp.StatusCode, resp.Header)
	}
	ro, _ := e.key(apikey.ScopeRead)
	if resp, _ := post(ro); resp.StatusCode != 403 {
		t.Fatalf("a key without the mcp scope: %d", resp.StatusCode)
	}
	key, _ := e.key(apikey.ScopeMCP)
	resp, body := post(key)
	if resp.StatusCode != 200 || !strings.Contains(body, "release_propagation") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	resp, body = func() (*http.Response, string) {
		r, err := http.Get(e.srv.URL + "/.well-known/oauth-protected-resource/mcp")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, string(b)
	}()
	if resp.StatusCode != 200 || !strings.Contains(body, `"resource":"http://localhost:8080/mcp"`) {
		t.Fatalf("metadata: %d %s", resp.StatusCode, body)
	}
}

func TestCredentialRules(t *testing.T) {
	if _, err := normalizeSecret("snapcraft_login", "definitely-not-an-export"); err == nil {
		t.Fatal("a malformed Snapcraft login must be refused before it is stored")
	}
	b, err := os.ReadFile("../connectors/snapcraft/testdata/auth_vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Credential string }
	_ = json.Unmarshal(b, &v)
	if got, err := normalizeSecret("snapcraft_login", "Exported login credentials:\n"+v.Credential+"\n\nThese credentials…"); err != nil || got != v.Credential {
		t.Fatalf("pasted stdout must be reduced to the credential: %v", err)
	}
	if got, err := normalizeSecret("github_token", " github_pat_x\n"); err != nil || got != "github_pat_x" {
		t.Fatal(got, err)
	}
	if _, err := normalizeSecret("github_token", "two words"); err == nil {
		t.Fatal("a token has no spaces")
	}
	if credentialRegistry["snapcraft_login"] != "snapcraft" || credentialRegistry["github_token"] != "github" {
		t.Fatal("credential kinds map to their registry")
	}
}

func TestCredentialMustFitRegistry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w, err := e.op.CreateWorkspace(ctx, "c-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12], "c")
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := storage.NewWorkspaceScope(w.ID, role.Owner, "test")
	cred, err := e.st.CreateCredential(ctx, sc, storage.Credential{Kind: "github_token", Name: "gh", Scopes: []string{"metadata:read"}},
		storage.Sealed{KeyID: "k", WrappedKey: []byte{1}, Ciphertext: []byte{2}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPatch, "/", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxPrincipal, authn.Principal{Scope: sc}))
	if err := e.s.checkCredentialFits(req, cred.ID, "github"); err != nil {
		t.Fatalf("github token on github: %v", err)
	}
	if err := e.s.checkCredentialFits(req, cred.ID, "snapcraft"); err == nil {
		t.Fatal("a GitHub token cannot be attached to a Snapcraft distribution")
	}
	if err := e.s.checkCredentialFits(req, uuid.New(), "github"); err == nil {
		t.Fatal("unknown credential")
	}
}

// Every kind the API accepts must be storable: the database CHECK and
// credentialScopes once disagreed (snapcraft_login was refused at insert).
func TestEveryCredentialKindIsStorable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w, err := e.op.CreateWorkspace(ctx, "k-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12], "k")
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := storage.NewWorkspaceScope(w.ID, role.Owner, "test")
	for kind, scopes := range credentialScopes {
		if _, err := e.st.CreateCredential(ctx, sc, storage.Credential{Kind: kind, Name: kind, Scopes: scopes},
			storage.Sealed{KeyID: "k", WrappedKey: []byte{1}, Ciphertext: []byte{2}}); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestInvalidField(t *testing.T) {
	err := fmt.Errorf("%w: %s", storage.ErrInvalid, "credentials_kind_check")
	if got := invalidField(err); got != "kind" {
		t.Fatal(got)
	}
	if got := invalidField(errors.New("x")); got != "a field" {
		t.Fatal(got)
	}
}

func TestNotificationChannels(t *testing.T) {
	e := newEnv(t)
	kr, _ := secrets.GenerateKey()
	lk, _ := secrets.NewLocalKeyring(kr)
	e.s.Sealer = secrets.NewSealer(lk)
	e.s.Config.Notifications.AllowedHosts = []string{"hooks.slack.com", "matrix.example.org"}

	// API keys are at most maintainers, so owner routes are exercised with a
	// principal injected the way the auth middleware would.
	owner := func(ws storage.Workspace) http.Handler {
		sc, _ := storage.NewWorkspaceScope(ws.ID, role.Owner, "test:owner")
		r := chi.NewRouter()
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipal, authn.Principal{Workspace: ws, Scope: sc, Role: role.Owner})))
			})
		})
		e.s.notificationRoutes(r)
		return r
	}
	call := func(h http.Handler, method, path string, body any) (int, map[string]any) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, rd))
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	newWS := func() storage.Workspace {
		slug := "w-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
		w, err := e.op.CreateWorkspace(context.Background(), slug, slug)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	wsA := newWS()
	a, b := owner(wsA), owner(newWS())

	const secretURL = "https://hooks.slack.com/services/T000/B000/TOPSECRETTOKEN"
	body := map[string]any{"kind": "slack", "name": "ops", "url": secretURL, "events": []string{"security.alert"}}
	code, ch := call(a, "POST", "/notification-channels", body)
	if code != 201 || ch["host"] != "hooks.slack.com" {
		t.Fatalf("create: %d %v", code, ch)
	}
	// The target URL never comes back.
	code, list := call(a, "GET", "/notification-channels", nil)
	if code != 200 || len(list["items"].([]any)) != 1 {
		t.Fatalf("list: %d %v", code, list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "TOPSECRETTOKEN") || strings.Contains(string(raw), "services") {
		t.Fatalf("the URL leaked: %s", raw)
	}
	if hosts, _ := list["allowed_hosts"].([]any); len(hosts) != 2 {
		t.Fatalf("%v", list["allowed_hosts"])
	}

	// Hosts the operator did not list are refused, unknown events too.
	body["url"], body["name"] = "https://evil.example.com/hook", "bad"
	if code, _ := call(a, "POST", "/notification-channels", body); code != 400 {
		t.Fatalf("host not allowed: %d", code)
	}
	body["url"], body["events"] = secretURL, []string{"nope"}
	if code, _ := call(a, "POST", "/notification-channels", body); code != 400 {
		t.Fatalf("unknown event: %d", code)
	}

	id := ch["id"].(string)
	if code, out := call(a, "PATCH", "/notification-channels/"+id, map[string]any{"enabled": false}); code != 200 || out["enabled"] != false {
		t.Fatalf("patch: %d %v", code, out)
	}
	if code, _ := call(a, "POST", "/notification-channels/"+id+"/test", nil); code != 202 {
		t.Fatalf("test: %d", code)
	}
	if code, _ := call(b, "POST", "/notification-channels/"+id+"/test", nil); code != 404 {
		t.Fatalf("another workspace's channel: %d", code)
	}
	if _, l := call(b, "GET", "/notification-channels", nil); len(l["items"].([]any)) != 0 {
		t.Fatalf("isolation: %v", l)
	}

	// Email needs the operator's SMTP server; Matrix needs a room and a token.
	mail := map[string]any{"kind": "email", "name": "mail", "to": "maintainers@example.com", "events": []string{"digest.weekly"}}
	if code, out := call(a, "POST", "/notification-channels", mail); code != 400 || !strings.Contains(out["message"].(string), "smtp") {
		t.Fatalf("email without SMTP: %d %v", code, out)
	}
	e.s.Config.Notifications.SMTP = config.SMTPConfig{Host: "smtp.example.org", Port: 587, From: "liftoss@example.org", Security: config.SMTPStartTLS}
	if code, out := call(a, "POST", "/notification-channels", mail); code != 201 || out["host"] != "example.com" {
		t.Fatalf("email: %d %v", code, out)
	}
	_, l := call(a, "GET", "/notification-channels", nil)
	if l["email_enabled"] != true {
		t.Fatalf("%v", l)
	}
	if raw, _ := json.Marshal(l); strings.Contains(string(raw), "maintainers@example.com") {
		t.Fatalf("the recipient leaked: %s", raw)
	}
	matrix := map[string]any{"kind": "matrix", "name": "room", "url": "https://matrix.example.org", "room": "!abc:example.org", "secret": "syt_tok", "events": []string{"release.detected"}}
	if code, out := call(a, "POST", "/notification-channels", matrix); code != 201 {
		t.Fatalf("matrix: %d %v", code, out)
	}
	matrix["name"], matrix["secret"] = "no-token", ""
	if code, _ := call(a, "POST", "/notification-channels", matrix); code != 400 {
		t.Fatalf("matrix needs a token: %d", code)
	}

	// Routing by project slug.
	sc, _ := storage.NewWorkspaceScope(wsA.ID, role.Owner, "test")
	pr, err := e.st.CreateProject(context.Background(), sc, storage.Project{Slug: "widget", Name: "widget", RepoURL: "https://github.com/acme/widget", RepoOwner: "acme", RepoName: "widget", VerificationToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	body["name"], body["url"], body["events"], body["projects"] = "scoped", secretURL, []string{"security.alert"}, []string{"widget"}
	code, scoped := call(a, "POST", "/notification-channels", body)
	if ids, _ := scoped["projects"].([]any); code != 201 || len(ids) != 1 || ids[0] != pr.ID.String() {
		t.Fatalf("scoped: %d %v", code, scoped)
	}
	if code, out := call(a, "PATCH", "/notification-channels/"+scoped["id"].(string), map[string]any{"projects": []string{}}); code != 200 || len(out["projects"].([]any)) != 0 {
		t.Fatalf("all projects again: %d %v", code, out)
	}
	body["name"], body["projects"] = "ghost", []string{"nope"}
	if code, _ := call(a, "POST", "/notification-channels", body); code != 400 {
		t.Fatalf("unknown project: %d", code)
	}

	// An API key (a maintainer at most) cannot manage channels.
	key, _ := e.key(apikey.ScopeWrite)
	if code, _ := e.do(key, "GET", "/api/v1/notification-channels", nil); code != 403 {
		t.Fatalf("maintainer: %d", code)
	}
	if code, _ := call(a, "DELETE", "/notification-channels/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestReachEndpoint(t *testing.T) {
	e := newEnv(t)

	// A project with nothing tracked beyond its repository: only the general
	// suggestions, and a note that explains why. Never an error.
	key, _ := e.key(apikey.ScopeWrite)
	if code, _ := e.do(key, "POST", "/api/v1/projects", map[string]any{"repo_url": "https://github.com/acme/widget"}); code != 201 {
		t.Fatalf("create: %d", code)
	}
	code, r := e.do(key, "GET", "/api/v1/projects/widget/reach", nil)
	if code != 200 || r["note"] == "" || r["done"] != float64(0) {
		t.Fatalf("empty reach: %d %v", code, r)
	}
	for _, it := range r["items"].([]any) {
		if it.(map[string]any)["source"] != "catalog" {
			t.Fatalf("a project with nothing tracked only gets the general suggestions: %v", it)
		}
	}
	if code, _ := e.do(key, "GET", "/api/v1/projects/nosuch/reach", nil); code != 404 {
		t.Fatalf("unknown project: %d", code)
	}

	// An image on Docker Hub only suggests ghcr.io, and an open lint
	// finding becomes an automatic item.
	key, _, ws := e.keyWS(apikey.ScopeWrite)
	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{
		"repo_url":      "https://github.com/acme/widget",
		"distributions": []map[string]any{{"registry": "dockerhub", "identifier": "acme/widget"}},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, p)
	}
	sc, err := storage.NewWorkspaceScope(ws, role.Maintainer, "system:test")
	if err != nil {
		t.Fatal(err)
	}
	pid := uuid.MustParse(p["id"].(string))
	if err := e.st.SyncFindings(context.Background(), sc, pid, "lint", []storage.FindingInput{{
		Rule: "github/description-missing", Severity: "medium", Title: "no repository description", Fingerprint: "lint:github/description-missing:github:acme/widget",
		Detail: map[string]any{"fix": "set a description"},
	}}); err != nil {
		t.Fatal(err)
	}
	code, r = e.do(key, "GET", "/api/v1/projects/widget/reach", nil)
	if code != 200 {
		t.Fatalf("reach: %d %v", code, r)
	}
	byKey := map[string]map[string]any{}
	for _, it := range r["items"].([]any) {
		m := it.(map[string]any)
		byKey[m["key"].(string)] = m
	}
	f := byKey["finding:github/description-missing:none"]
	if f == nil || f["kind"] != "auto" || f["status"] != "todo" || f["impact"] != "high" || f["how"] != "set a description" {
		t.Fatalf("finding item: %v", byKey)
	}
	if g := byKey["coverage:ghcr"]; g == nil || g["group"] != "distribution" {
		t.Fatalf("coverage item: %v", byKey)
	}
	if r["open"] != float64(len(byKey)) {
		t.Fatalf("open count: %v", r)
	}
	if first := r["items"].([]any)[0].(map[string]any); first["key"] != "finding:github/description-missing:none" {
		t.Fatalf("the high-impact item comes first, got %v", first["key"])
	}
}

func TestReachWrite(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	key, _, ws := e.keyWS(apikey.ScopeWrite)
	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{
		"repo_url":      "https://github.com/acme/widget",
		"distributions": []map[string]any{{"registry": "dockerhub", "identifier": "acme/widget"}},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, p)
	}
	sc, err := storage.NewWorkspaceScope(ws, role.Maintainer, "system:test")
	if err != nil {
		t.Fatal(err)
	}
	pid := uuid.MustParse(p["id"].(string))
	ds, err := e.st.ListDistributions(ctx, sc, pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Registry == "github" {
			if _, err := e.st.RecordListing(ctx, sc, d.ID, "", nil, connectors.Listing{Name: "widget", Description: "A widget"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := e.st.SyncFindings(ctx, sc, pid, "lint", []storage.FindingInput{{
		Rule: "github/topics-missing", Severity: "medium", Title: "no topics", Fingerprint: "lint:github/topics-missing:github:acme/widget",
	}}); err != nil {
		t.Fatal(err)
	}

	const items = "/api/v1/projects/widget/reach/items"
	statusOf := func(k string) (string, string) {
		t.Helper()
		_, r := e.do(key, "GET", "/api/v1/projects/widget/reach", nil)
		for _, it := range r["items"].([]any) {
			if m := it.(map[string]any); m["key"] == k {
				note, _ := m["note"].(string)
				return m["status"].(string), note
			}
		}
		t.Fatalf("no item %s in %v", k, r)
		return "", ""
	}
	put := func(k, status, note string) int {
		code, _ := e.do(key, "PUT", items, map[string]any{"key": k, "status": status, "note": note})
		return code
	}
	del := func(k string) int {
		code, _ := e.do(key, "DELETE", items+"?key="+url.QueryEscape(k), nil)
		return code
	}

	// A manual item is ticked, then reopened.
	const manual = "kit:github:social_preview"
	if s, _ := statusOf(manual); s != "todo" {
		t.Fatalf("the social preview cannot be seen, so it is a todo: %s", s)
	}
	if c := put(manual, "done", "uploaded"); c != 204 {
		t.Fatalf("tick: %d", c)
	}
	if s, n := statusOf(manual); s != "done" || n != "uploaded" {
		t.Fatalf("after tick: %s %q", s, n)
	}
	if c := del(manual); c != 204 {
		t.Fatalf("reopen: %d", c)
	}
	if s, _ := statusOf(manual); s != "todo" {
		t.Fatalf("after reopen: %s", s)
	}
	if c := del(manual); c != 404 {
		t.Fatalf("reopening what was never decided: %d", c)
	}

	// An automatic item can be dismissed but not ticked.
	if c := put("coverage:ghcr", "done", ""); c != 400 {
		t.Fatalf("ticking an automatic item: %d", c)
	}
	if c := put("coverage:ghcr", "dismissed", "we publish on Docker Hub only"); c != 204 {
		t.Fatalf("dismiss: %d", c)
	}
	if s, _ := statusOf("coverage:ghcr"); s != "dismissed" {
		t.Fatalf("dismissed item: %s", s)
	}

	// A kit field liftoss can see is checked automatically, whether the check
	// passes (description) or not (topics): it cannot be ticked by hand.
	for _, k := range []string{"kit:github:description", "kit:github:topics"} {
		if c := put(k, "done", ""); c != 400 {
			t.Fatalf("ticking %s, a field liftoss can check: %d", k, c)
		}
	}

	// A finding keeps its own status.
	const fkey = "finding:github/topics-missing:none"
	if c := put(fkey, "done", ""); c != 400 {
		t.Fatalf("ticking a finding: %d", c)
	}
	if c := put(fkey, "dismissed", ""); c != 204 {
		t.Fatalf("dismiss finding: %d", c)
	}
	if fs, _ := e.st.ListFindings(ctx, sc, pid, "lint", "dismissed"); len(fs) != 1 {
		t.Fatalf("the finding itself must be dismissed: %v", fs)
	}
	if c := del(fkey); c != 204 {
		t.Fatalf("restore finding: %d", c)
	}
	if s, _ := statusOf(fkey); s != "todo" {
		t.Fatalf("restored finding: %s", s)
	}

	// Bad input.
	if c := put("kit:nosuch:field", "done", ""); c != 404 {
		t.Fatalf("unknown key: %d", c)
	}
	if c := put(manual, "todo", ""); c != 400 {
		t.Fatalf("bad status: %d", c)
	}

	// A viewer reads the list but cannot change it.
	g, err := apikey.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.op.CreateAPIKey(ctx, ws, storage.APIKey{Name: "viewer", Prefix: g.Display, Scopes: []string{apikey.ScopeRead}}, g.Hash); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.do(g.Raw, "GET", "/api/v1/projects/widget/reach", nil); c != 200 {
		t.Fatalf("viewer read: %d", c)
	}
	if c, _ := e.do(g.Raw, "PUT", items, map[string]any{"key": manual, "status": "done"}); c != 403 {
		t.Fatalf("viewer write: %d", c)
	}
}

func TestReachManifestSection(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	key, _, ws := e.keyWS(apikey.ScopeWrite)
	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{"repo_url": "https://github.com/acme/widget"})
	if code != 201 {
		t.Fatalf("create: %d %v", code, p)
	}
	sc, err := storage.NewWorkspaceScope(ws, role.Maintainer, "system:test")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := e.st.ListDistributions(ctx, sc, uuid.MustParse(p["id"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Registry == "github" {
			l := connectors.Listing{Name: "widget", Extra: map[string]any{
				"manifest_reach": map[string]any{"types": []string{"container"}, "skip": []string{"catalog:launch-post"}},
			}}
			if _, err := e.st.RecordListing(ctx, sc, d.ID, "", nil, l); err != nil {
				t.Fatal(err)
			}
		}
	}
	code, r := e.do(key, "GET", "/api/v1/projects/widget/reach", nil)
	if code != 200 {
		t.Fatalf("reach: %d %v", code, r)
	}
	byKey := map[string]map[string]any{}
	for _, it := range r["items"].([]any) {
		m := it.(map[string]any)
		byKey[m["key"].(string)] = m
	}
	if byKey["catalog:tag-hygiene"] == nil || byKey["catalog:release-binaries"] != nil {
		t.Fatalf("the declared type container selects the catalog: %v", r["types"])
	}
	if s := byKey["catalog:launch-post"]; s == nil || s["status"] != "dismissed" || s["note"] != "skipped in .liftoss.yaml" {
		t.Fatalf("skipped item: %v", s)
	}
	// Only the manifest can bring it back.
	if c, _ := e.do(key, "PUT", "/api/v1/projects/widget/reach/items", map[string]any{"key": "catalog:launch-post", "status": "dismissed"}); c != 400 {
		t.Fatalf("changing a skipped item: %d", c)
	}
	if c, _ := e.do(key, "DELETE", "/api/v1/projects/widget/reach/items?key="+url.QueryEscape("catalog:launch-post"), nil); c != 400 {
		t.Fatalf("restoring a skipped item: %d", c)
	}
}

// An API key never acts as an owner, so owner-only team endpoints refuse it,
// and invitations are for signed-in people only.
func TestTeamEndpointsAreOwnerOnly(t *testing.T) {
	e := newEnv(t)
	key, _ := e.key(apikey.ScopeRead, apikey.ScopeWrite)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/invitations"},
		{"GET", "/api/v1/audit-log"},
	} {
		if code, _ := e.do(key, c.method, c.path, nil); code != 403 {
			t.Fatalf("%s %s: want 403, got %d", c.method, c.path, code)
		}
	}
	if code, _ := e.do(key, "POST", "/api/v1/invitations", map[string]any{"role": "viewer"}); code != 403 {
		t.Fatalf("an API key cannot invite: %d", code)
	}
	// Accepting needs a signed-in person, not a key.
	if code, _ := e.do(key, "POST", "/api/v1/invitations/accept", map[string]any{"token": "lfi_" + strings.Repeat("a", 43)}); code != 403 {
		t.Fatalf("an API key cannot accept: %d", code)
	}
	if code, _ := e.do("", "POST", "/api/v1/invitations/accept", map[string]any{"token": "x"}); code != 401 {
		t.Fatalf("anonymous accept: %d", code)
	}
}

func TestAutomationEventsAreWebhookOnly(t *testing.T) {
	e := newEnv(t)
	// Channel creation is owner-only and API keys never are, so check the rule directly.
	if _, err := normalizeEvents("slack", []string{"finding.opened"}); err == nil {
		t.Fatal("a chat channel must not subscribe to finding.opened")
	}
	for _, ev := range []string{"collection.completed", "finding.opened", "finding.resolved"} {
		if _, err := normalizeEvents("webhook", []string{ev}); err != nil {
			t.Fatalf("webhook %s: %v", ev, err)
		}
		if _, err := normalizeEvents("email", []string{ev}); err == nil {
			t.Fatalf("email must refuse %s", ev)
		}
	}
	if _, err := normalizeEvents("slack", []string{"security.alert", "digest.weekly"}); err != nil {
		t.Fatal(err)
	}
	_ = e
}

func (e *env) raw(key, path string) (int, http.Header, string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func TestExport(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	key, _, ws := e.keyWS(apikey.ScopeRead, apikey.ScopeWrite)
	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{
		"repo_url":      "https://github.com/acme/widget",
		"distributions": []map[string]any{{"registry": "npm", "identifier": "@acme/widget"}},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, p)
	}
	sc, _ := storage.NewWorkspaceScope(ws, role.Maintainer, "system:test")
	ds, err := e.st.ListDistributions(ctx, sc, uuid.MustParse(p["id"].(string)))
	if err != nil || len(ds) == 0 {
		t.Fatalf("distributions: %v %v", ds, err)
	}
	var npm storage.Distribution
	for _, d := range ds {
		if d.Registry == "npm" {
			npm = d
		}
	}
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	if err := e.st.UpsertNativeDaily(ctx, sc, npm.ID, "downloads", []storage.DailyPoint{
		{Day: day, Value: 120, Quality: storage.QualityComplete},
		{Day: day.AddDate(0, 0, 2), Value: 80, Quality: storage.QualityPartial}, // the day in between has no data
	}); err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/projects/widget/export?from=2026-01-01&to=2026-01-31"
	code, h, body := e.raw(key, base)
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.Contains(h.Get("Content-Disposition"), `widget-2026-01-01-2026-01-31.csv`) {
		t.Fatalf("csv: %d %v %q", code, h, body)
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if lines[0] != "day,metric,registry,identifier,value,quality" || len(lines) != 3 {
		t.Fatalf("one header and one row per day with data, nothing invented: %q", lines)
	}
	if lines[1] != "2026-01-10,downloads,npm,@acme/widget,120,complete" || lines[2] != "2026-01-12,downloads,npm,@acme/widget,80,partial" {
		t.Fatalf("rows: %q", lines)
	}

	code, _, body = e.raw(key, base+"&format=json&metric=downloads")
	var doc struct {
		Project string
		Rows    []map[string]any
	}
	if code != 200 || json.Unmarshal([]byte(body), &doc) != nil || doc.Project != "widget" || len(doc.Rows) != 2 || doc.Rows[1]["quality"] != "partial" {
		t.Fatalf("json: %d %q", code, body)
	}
	// An empty export is still valid JSON.
	code, _, body = e.raw(key, "/api/v1/projects/widget/export?from=2025-01-01&to=2025-01-31&format=json")
	if code != 200 || json.Unmarshal([]byte(body), &doc) != nil || len(doc.Rows) != 0 {
		t.Fatalf("empty json: %d %q", code, body)
	}

	for path, want := range map[string]int{
		base + "&format=xml":           400,
		base + "&metric=bogus":         400,
		"/api/v1/projects/nope/export": 404,
	} {
		if code, _, _ := e.raw(key, path); code != want {
			t.Fatalf("%s: want %d, got %d", path, want, code)
		}
	}
	other, _ := e.key(apikey.ScopeRead)
	if code, _, _ := e.raw(other, base); code != 404 {
		t.Fatalf("another workspace must not export the project: %d", code)
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{
		"@acme/widget": "@acme/widget", "acme/widget": "acme/widget", "=cmd|' /C calc'!A0": "'=cmd|' /C calc'!A0",
		"+1+1": "'+1+1", "-2": "'-2", "@SUM(A1)": "'@SUM(A1)", "": "",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBreakdownsEndpoint(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	key, _, ws := e.keyWS(apikey.ScopeRead, apikey.ScopeWrite)
	code, p := e.do(key, "POST", "/api/v1/projects", map[string]any{
		"repo_url":      "https://github.com/acme/widget",
		"distributions": []map[string]any{{"registry": "npm", "identifier": "widget"}},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, p)
	}
	sc, _ := storage.NewWorkspaceScope(ws, role.Maintainer, "system:test")
	ds, _ := e.st.ListDistributions(ctx, sc, uuid.MustParse(p["id"].(string)))
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	if err := e.st.UpsertBreakdown(ctx, sc, ds[0].ID, "active_installs", []storage.BreakdownPoint{
		{Dimension: "country", Key: "US", Day: day, Value: 7, Quality: storage.QualityComplete},
		{Dimension: "country", Key: "(other)", Day: day, Value: 3, Quality: storage.QualityComplete},
	}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/widget/breakdowns?dimension=country&from=2026-01-01&to=2026-01-31"
	code, r := e.do(key, "GET", base, nil)
	series, _ := r["series"].([]any)
	if code != 200 || r["dimension"] != "country" || len(series) != 2 || series[1].(map[string]any)["key"] != "US" {
		t.Fatalf("%d %v", code, r)
	}
	if code, r = e.do(key, "GET", "/api/v1/projects/widget/breakdowns?dimension=version&from=2026-01-01&to=2026-01-31", nil); code != 200 || len(r["series"].([]any)) != 0 {
		t.Fatalf("an empty split is an empty list: %d %v", code, r)
	}
	for _, path := range []string{"/api/v1/projects/widget/breakdowns", "/api/v1/projects/widget/breakdowns?dimension=planet", "/api/v1/projects/widget/breakdowns?dimension=os&metric=downloads"} {
		if code, _ := e.do(key, "GET", path, nil); code != 400 {
			t.Fatalf("%s: want 400, got %d", path, code)
		}
	}
	other, _ := e.key(apikey.ScopeRead)
	if code, _ := e.do(other, "GET", base, nil); code != 404 {
		t.Fatalf("another workspace: %d", code)
	}
}
