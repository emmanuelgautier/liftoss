// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

type fakeTelemetry struct {
	projects map[string]storage.TelemetryProject
	lookups  int
}

func (f *fakeTelemetry) ResolveTelemetry(_ context.Context, id string) (storage.TelemetryProject, error) {
	f.lookups++
	tp, ok := f.projects[id]
	if !ok {
		return tp, storage.ErrNotFound
	}
	return tp, nil
}

func (f *fakeTelemetry) TelemetryTotal(context.Context, storage.TelemetryScope, string) (int64, error) {
	return 1234, nil
}

type memSink struct{ counts []storage.TelemetryCount }

func (m *memSink) AddTelemetry(_ context.Context, c []storage.TelemetryCount) error {
	m.counts = append(m.counts, c...)
	return nil
}

func (m *memSink) get(kind, dim, value string) int64 {
	var n int64
	for _, c := range m.counts {
		if c.Kind == kind && c.DimKey == dim && c.DimValue == value {
			n += c.Count
		}
	}
	return n
}

type geoFR struct{}

func (geoFR) Country(netip.Addr) string { return "FR" }

func newTelemetryServer(t *testing.T) (*httptest.Server, *Server, *memSink, *fakeTelemetry, string, string) {
	t.Helper()
	on, off := telemetry.NewID(), telemetry.NewID()
	ft := &fakeTelemetry{projects: map[string]storage.TelemetryProject{
		on: {Enabled: true, Verified: true, Name: "widget", RepoURL: "https://github.com/acme/widget", RepoOwner: "acme",
			RepoName: "widget", Links: map[string]string{"install.sh": "https://raw.githubusercontent.com/acme/widget/main/install.sh"}},
		off: {Enabled: false, Verified: false, Name: "other", RepoURL: "https://github.com/o/other", RepoOwner: "o", RepoName: "other"},
	}}
	cfg := config.PublicConfig{BaseURL: "https://badges.example.com", RateLimit: config.RateLimitConfig{RequestsPerSec: 1000, Burst: 1000},
		Telemetry: config.TelemetryConfig{Enabled: true, MinBreakdownCount: 10, FlushInterval: time.Minute,
			RateLimit: config.RateLimitConfig{RequestsPerSec: 100, Burst: 100}}}
	s := New(cfg, nil, slog.New(slog.DiscardHandler), WithGeo(geoFR{}))
	sink := &memSink{}
	s.tstore = ft
	s.counter = telemetry.NewCounter(sink, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, s, sink, ft, on, off
}

func do(t *testing.T, method, url string, body string, hdr map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if _, ok := hdr["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "Mozilla/5.0 Firefox/130.0")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestPixel(t *testing.T) {
	srv, s, sink, ft, on, off := newTelemetryServer(t)
	resp, body := do(t, http.MethodGet, srv.URL+"/p/"+on+".svg", "", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml; charset=utf-8" ||
		!strings.Contains(resp.Header.Get("Cache-Control"), "no-store") || resp.Header.Get("ETag") != "" || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	if !strings.Contains(body, "https://badges.example.com/t/"+on) {
		t.Fatal(body)
	}
	// Unknown, disabled and malformed IDs answer the same pixel.
	_, unknown := do(t, http.MethodGet, srv.URL+"/p/"+telemetry.NewID()+".svg", "", nil)
	_, disabled := do(t, http.MethodGet, srv.URL+"/p/"+off+".svg", "", nil)
	if len(unknown) != len(body) || len(disabled) != len(body) {
		t.Fatal("unknown or disabled IDs must look like a counted pixel")
	}
	do(t, http.MethodGet, srv.URL+"/p/"+on+".svg", "", map[string]string{"User-Agent": "github-camo (876de43e)"})
	do(t, http.MethodGet, srv.URL+"/p/"+on+".svg", "", map[string]string{"User-Agent": "Googlebot/2.1"})
	do(t, http.MethodHead, srv.URL+"/p/"+on+".svg", "", nil)
	_, badge := do(t, http.MethodGet, srv.URL+"/p/"+on+".svg?style=badge", "", nil)
	if !strings.Contains(badge, "views") || !strings.Contains(badge, "1.2k") {
		t.Fatal(badge)
	}
	_ = s.FlushTelemetry(context.Background())
	if got := sink.get(storage.TelemetryPixel, "", ""); got != 3 {
		t.Fatalf("pixel total = %d (bots and HEAD must not count)", got)
	}
	if got := sink.get(storage.TelemetryPixel, telemetry.DimSource, telemetry.SourceGitHubReadme); got != 1 {
		t.Fatalf("camo = %d", got)
	}
	if got := sink.get(storage.TelemetryPixel, telemetry.DimCountry, "FR"); got != 2 {
		t.Fatalf("country = %d (never for Camo)", got)
	}
	if got := sink.get(storage.TelemetryPixel, telemetry.DimUnique, ""); got != 1 {
		t.Fatalf("unique = %d", got)
	}
	if ft.lookups > 3 {
		t.Fatalf("ID lookups are cached: %d queries", ft.lookups)
	}
}

func TestBeacon(t *testing.T) {
	srv, s, sink, _, on, _ := newTelemetryServer(t)
	resp, _ := do(t, http.MethodPost, srv.URL+"/b/"+on, `{"p":"/docs/install?token=abc","r":"news.ycombinator.com"}`,
		map[string]string{"Content-Type": "text/plain;charset=UTF-8", "Origin": "https://docs.example.com"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp.StatusCode)
	}
	// Internal navigation: the referrer is the docs site itself.
	do(t, http.MethodPost, srv.URL+"/b/"+on, `{"p":"/docs/","r":"docs.example.com"}`, map[string]string{"Origin": "https://docs.example.com"})
	// Opt-out: counted, without referrer, country or unique.
	do(t, http.MethodPost, srv.URL+"/b/"+on, `{"p":"/docs/","r":"lobste.rs"}`, map[string]string{"DNT": "1"})
	// Oversized body: counted without dimensions.
	do(t, http.MethodPost, srv.URL+"/b/"+on, `{"p":"/`+strings.Repeat("a", 2000)+`"}`, nil)
	do(t, http.MethodGet, srv.URL+"/b/"+on+".gif", "", map[string]string{"Referer": "https://docs.example.com/guide?q=secret"})
	if resp, _ := do(t, http.MethodOptions, srv.URL+"/b/"+on, "", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight: %d", resp.StatusCode)
	}
	if resp, _ := do(t, http.MethodPost, srv.URL+"/p/"+on+".svg", "", nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST is only for the beacon: %d", resp.StatusCode)
	}
	_ = s.FlushTelemetry(context.Background())
	for _, c := range []struct {
		dim, value string
		want       int64
	}{
		{"", "", 5}, {telemetry.DimPath, "/docs/install", 1}, {telemetry.DimPath, "/docs/", 2}, {telemetry.DimPath, "/guide", 1},
		{telemetry.DimReferrerHost, "news.ycombinator.com", 1}, {telemetry.DimReferrerHost, "docs.example.com", 0},
		{telemetry.DimReferrerHost, "lobste.rs", 0}, {telemetry.DimCountry, "FR", 4}, {telemetry.DimUnique, "", 1},
	} {
		if got := sink.get(storage.TelemetryBeacon, c.dim, c.value); got != c.want {
			t.Errorf("%s=%s: %d, want %d", c.dim, c.value, got, c.want)
		}
	}
	for _, cnt := range sink.counts {
		if strings.Contains(cnt.DimValue, "secret") || strings.Contains(cnt.DimValue, "token") {
			t.Fatalf("query strings must never be stored: %q", cnt.DimValue)
		}
	}
}

func TestRedirect(t *testing.T) {
	srv, s, sink, _, on, off := newTelemetryServer(t)
	resp, _ := do(t, http.MethodGet, srv.URL+"/r/"+on+"/v1.2.3/widget_Linux_x86_64.tar.gz", "", map[string]string{"User-Agent": "curl/8.5.0"})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://github.com/acme/widget/releases/download/v1.2.3/widget_Linux_x86_64.tar.gz" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = do(t, http.MethodGet, srv.URL+"/r/"+on+"/install.sh", "", map[string]string{"User-Agent": "curl/8.5.0"})
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "https://raw.githubusercontent.com/") {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, path := range []string{
		"/r/" + on + "/nope.sh",                     // unknown link
		"/r/" + on + "/v1/..%2F..%2Fevil",           // traversal
		"/r/" + on + "/a/b/c",                       // too deep
		"/r/" + on + "/v1/https:%2F%2Fevil.com",     // URL smuggling
		"/r/" + off + "/latest/a.zip",               // unverified project
		"/r/" + telemetry.NewID() + "/latest/a.zip", // unknown ID
	} {
		if resp, _ := do(t, http.MethodGet, srv.URL+path, "", nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	_ = s.FlushTelemetry(context.Background())
	if got := sink.get(storage.TelemetryRedirect, "", ""); got != 2 {
		t.Fatalf("total = %d", got)
	}
	if got := sink.get(storage.TelemetryRedirect, telemetry.DimVersion, "v1.2.3"); got != 1 {
		t.Fatalf("version = %d", got)
	}
}

func TestPolicyPage(t *testing.T) {
	srv, _, _, _, on, _ := newTelemetryServer(t)
	resp, body := do(t, http.MethodGet, srv.URL+"/t/"+on, "", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "What widget measures") || !strings.Contains(body, "country") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if resp, _ := do(t, http.MethodGet, srv.URL+"/t/"+telemetry.NewID(), "", nil); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}

func TestTelemetryOffByDefault(t *testing.T) {
	s := New(config.PublicConfig{RateLimit: config.RateLimitConfig{RequestsPerSec: 10, Burst: 10}}, nil, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	if resp, _ := do(t, http.MethodGet, srv.URL+"/p/"+telemetry.NewID()+".svg", "", nil); resp.StatusCode != 404 {
		t.Fatalf("telemetry endpoints must not exist unless public.telemetry.enabled: %d", resp.StatusCode)
	}
}

func TestMCPClient(t *testing.T) {
	srv, s, sink, _, on, off := newTelemetryServer(t)
	post := func(id, body string, hdr map[string]string) int {
		resp, _ := do(t, http.MethodPost, srv.URL+"/m/"+id, body, hdr)
		return resp.StatusCode
	}
	// A server is not a browser: a program's user agent is counted.
	if c := post(on, `{"c":"Claude Code","p":"2025-06-18"}`, map[string]string{"User-Agent": "node"}); c != http.StatusNoContent {
		t.Fatal(c)
	}
	post(on, `{"c":"claude-code","p":"not a date"}`, nil)
	post(on, `{"c":"Cursor"}`, nil)
	post(on, `{"c":""}`, nil)                                 // nothing to count
	post(on, `not json`, nil)                                 // ignored
	post(off, `{"c":"cursor"}`, nil)                          // telemetry off
	post(telemetry.NewID(), `{"c":"cursor"}`, nil)            // unknown ID, same answer
	post(on, `{"c":"vscode"}`, map[string]string{"DNT": "1"}) // opt-out: total only
	post(on, `{"c":"`+strings.Repeat("x", 3000)+`"}`, nil)    // body over the cap
	if err := s.counter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	const k = storage.TelemetryClient
	if got := sink.get(k, "", ""); got != 4 {
		t.Fatalf("total: %d", got)
	}
	if sink.get(k, telemetry.DimClient, "claude-code") != 2 || sink.get(k, telemetry.DimClient, "cursor") != 1 || sink.get(k, telemetry.DimClient, "vscode") != 0 {
		t.Fatalf("%+v", sink.counts)
	}
	if sink.get(k, telemetry.DimProtocol, "2025-06-18") != 1 {
		t.Fatalf("only a valid protocol version is kept: %+v", sink.counts)
	}
	for _, c := range sink.counts {
		if c.DimKey == telemetry.DimUnique || c.DimKey == telemetry.DimCountry || c.DimKey == telemetry.DimReferrerHost {
			t.Fatalf("nothing derived from the caller is kept: %+v", c)
		}
	}
}
