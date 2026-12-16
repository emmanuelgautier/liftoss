// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

// telemetryStore is the part of storage.PublicStore the telemetry
// endpoints read.
type telemetryStore interface {
	ResolveTelemetry(ctx context.Context, telemetryID string) (storage.TelemetryProject, error)
	TelemetryTotal(ctx context.Context, sc storage.TelemetryScope, kind string) (int64, error)
}

// telemetryRoutes registers the telemetry endpoints:
//
//	GET  /p/{id}.svg              README pixel (?style=badge: "views" badge)
//	POST /b/{id}                  docs beacon (navigator.sendBeacon)
//	GET  /b/{id}.gif              docs beacon, no-JS fallback
//	POST /m/{id}                  MCP client name reported by a server of the project
//	GET  /r/{id}/{tag}/{file}     redirect to a release asset of the repository
//	GET  /r/{id}/{name}           redirect to a named download link
//	GET  /t/{id}                  what this project measures (HTML)
//
// Unknown IDs, disabled telemetry, bots and rate-limited clients get the
// same response as a counted hit; they are just not counted. Responses are
// never cacheable, so every view reaches the server.
func (s *Server) telemetryRoutes(r chi.Router) {
	r.Get("/p/{file}", s.pixel)
	r.Post("/b/{file}", s.beacon)
	r.Post("/m/{id}", s.mcpClient)
	r.Get("/b/{file}", s.beaconGIF)
	r.Get("/r/{id}/*", s.redirect)
	r.Get("/t/{id}", s.policy)
}

const resolveTTL = time.Minute

// resolveCache keeps telemetry ID lookups for a minute, so a popular
// README costs one query per minute; turning telemetry off takes effect
// within that minute.
type resolveCache struct {
	mu      sync.Mutex
	entries map[string]resolveEntry
}

type resolveEntry struct {
	tp      storage.TelemetryProject
	found   bool
	total   *int64
	expires time.Time
}

func (c *resolveCache) get(id string) (resolveEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || time.Now().After(e.expires) {
		return resolveEntry{}, false
	}
	return e, true
}

func (c *resolveCache) put(id string, e resolveEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCacheEntries {
		clear(c.entries)
	}
	if e.expires.IsZero() {
		e.expires = time.Now().Add(resolveTTL)
	}
	c.entries[id] = e
}

// resolve finds the project behind a telemetry ID. err is set only when
// the database failed.
func (s *Server) resolve(r *http.Request, id string) (storage.TelemetryProject, bool, error) {
	if !telemetry.ValidID(id) {
		return storage.TelemetryProject{}, false, nil
	}
	if e, ok := s.tcache.get(id); ok {
		return e.tp, e.found, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tp, err := s.tstore.ResolveTelemetry(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		s.tcache.put(id, resolveEntry{})
		return tp, false, nil
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "telemetry lookup failed", "error", err)
		return tp, false, err
	}
	s.tcache.put(id, resolveEntry{tp: tp, found: true})
	return tp, true, nil
}

// count records a hit. content dimensions describe what was viewed or
// downloaded (path, asset, version); referrer and country describe the
// visitor and are dropped for DNT/Sec-GPC and Camo requests.
func (s *Server) count(r *http.Request, kind, id string, tp storage.TelemetryProject, content []telemetry.Dim, referrerHost string) {
	if !tp.Enabled || r.Method == http.MethodHead {
		return
	}
	ua := r.UserAgent()
	if telemetry.IsBot(ua) {
		return
	}
	// The IP is only an in-memory key here and in the hash below. GitHub's
	// image proxy fetches for every reader from a few addresses: it gets a
	// larger budget of its own.
	ip := s.clientIP(r)
	limiter := s.tlimiter
	if telemetry.IsCamo(ua) {
		limiter = s.tlimiterCamo
	}
	if !limiter.Allow(ip.String() + "|" + id) {
		return
	}
	h := telemetry.Hit{Scope: tp.Scope, Kind: kind, ID: id}
	switch {
	case telemetry.IsCamo(ua):
		// GitHub's proxy: its IP and UA are GitHub's, not the reader's.
		h.Dims = []telemetry.Dim{{Key: telemetry.DimSource, Value: telemetry.SourceGitHubReadme}}
	case telemetry.OptOut(r.Header):
		h.Dims = content
	default:
		h.Dims = append(h.Dims, content...)
		h.Dims = append(h.Dims, telemetry.Dim{Key: telemetry.DimReferrerHost, Value: referrerHost})
		if s.geo != nil {
			h.Dims = append(h.Dims, telemetry.Dim{Key: telemetry.DimCountry, Value: s.geo.Country(ip)})
		}
		h.IP, h.UA = ip, ua
	}
	s.counter.Record(h)
}

func noStore(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	h.Set("Pragma", "no-cache")
	h.Set("Expires", "0")
}

func (s *Server) policyURL(id string) string {
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/t/" + id
}

// pixel serves the README pixel: a 1×1 transparent SVG, or a "views" badge
// with ?style=badge.
func (s *Server) pixel(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(chi.URLParam(r, "file"), ".svg")
	if !ok {
		http.NotFound(w, r)
		return
	}
	tp, found, _ := s.resolve(r, id)
	if found {
		s.count(r, storage.TelemetryPixel, id, tp, nil, "")
	}
	noStore(w)
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	if r.URL.Query().Get("style") == "badge" {
		msg, color := "n/a", insights.ColorGrey
		if found && tp.Enabled {
			if n, ok := s.viewsTotal(r, id, tp); ok {
				msg, color = insights.Compact(n), insights.ColorBlue
			}
		}
		_, _ = w.Write(renderBadge("views", msg, color))
		return
	}
	title := "liftoss view counter"
	if telemetry.ValidID(id) {
		title += ". What it measures: " + s.policyURL(id)
	}
	_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1" viewBox="0 0 1 1"><title>` +
		template.HTMLEscapeString(title) + `</title></svg>`))
}

// viewsTotal is the all-time pixel count, cached with the ID lookup.
func (s *Server) viewsTotal(r *http.Request, id string, tp storage.TelemetryProject) (int64, bool) {
	e, ok := s.tcache.get(id)
	if ok && e.total != nil {
		return *e.total, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	n, err := s.tstore.TelemetryTotal(ctx, tp.Scope, storage.TelemetryPixel)
	if err != nil {
		if !errors.Is(err, storage.ErrNotFound) {
			s.log.ErrorContext(r.Context(), "telemetry total failed", "error", err)
		}
		return 0, false
	}
	if ok {
		e.total = &n
		s.tcache.put(id, e)
	}
	return n, true
}

// maxBeaconBody caps the beacon body (a path and a referrer host).
const maxBeaconBody = 1 << 10

// beacon counts a docs page view sent with navigator.sendBeacon. The body
// is {"p": "<path>", "r": "<referrer host>"}; anything else is ignored.
func (s *Server) beacon(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "file")
	var in struct {
		P string `json:"p"`
		R string `json:"r"`
	}
	if body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBeaconBody)); err == nil {
		_ = json.Unmarshal(body, &in)
	}
	tp, found, _ := s.resolve(r, id)
	if found {
		ref := telemetry.ReferrerHost(in.R)
		// Navigation within the docs site is not a referrer.
		if origin := telemetry.ReferrerHost(r.Header.Get("Origin")); origin != "" && origin == ref {
			ref = ""
		}
		s.count(r, storage.TelemetryBeacon, id, tp, []telemetry.Dim{{Key: telemetry.DimPath, Value: telemetry.NormalizePath(in.P)}}, ref)
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// transparentGIF is a 1×1 transparent GIF.
var transparentGIF = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00,
	0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3b,
}

// beaconGIF is the no-JS fallback of the beacon (an <img> in <noscript>).
// The page path comes from the Referer header, when the browser sends it.
func (s *Server) beaconGIF(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(chi.URLParam(r, "file"), ".gif")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if tp, found, _ := s.resolve(r, id); found {
		var path string
		if ref := r.Referer(); ref != "" {
			path = telemetry.NormalizePath(ref)
		}
		s.count(r, storage.TelemetryBeacon, id, tp, []telemetry.Dim{{Key: telemetry.DimPath, Value: path}}, "")
	}
	noStore(w)
	w.Header().Set("Content-Type", "image/gif")
	_, _ = w.Write(transparentGIF)
}

// redirect counts a download and redirects to a release asset of the
// project's repository (/r/{id}/{tag}/{file}, tag "latest" for the latest
// release) or to a named link (/r/{id}/{name}). Targets are built from
// validated parts or looked up, never taken from the request, so this is
// not an open redirect. Only verified projects redirect.
func (s *Server) redirect(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tp, found, err := s.resolve(r, id)
	if err != nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if !found || !tp.Verified {
		http.NotFound(w, r)
		return
	}
	var target string
	var dims []telemetry.Dim
	switch parts := strings.Split(chi.URLParam(r, "*"), "/"); len(parts) {
	case 1:
		target = tp.Links[parts[0]]
		dims = []telemetry.Dim{{Key: telemetry.DimAsset, Value: parts[0]}}
	case 2:
		var ok bool
		if target, ok = telemetry.ReleaseAssetURL(tp.RepoOwner, tp.RepoName, parts[0], parts[1]); !ok {
			target = ""
		}
		dims = []telemetry.Dim{{Key: telemetry.DimAsset, Value: parts[1]}, {Key: telemetry.DimVersion, Value: parts[0]}}
	}
	if target == "" {
		http.NotFound(w, r)
		return
	}
	s.count(r, storage.TelemetryRedirect, id, tp, dims, "")
	noStore(w)
	// target is a stored link of the project or a release URL built from
	// validated parts, never request input.
	http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // see above

}

var policyTmpl = template.Must(template.New("policy").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>What {{.Name}} measures</title>
<style>body{font-family:system-ui,sans-serif;max-width:42rem;margin:2rem auto;padding:0 1rem;line-height:1.5;color:#1f2328;background:#fff}
h1{font-size:1.5rem}h2{font-size:1.1rem;margin-top:1.5rem}code{background:#f3f4f6;padding:0 .25rem;border-radius:4px}
.muted{color:#59636e;font-size:.9rem}@media (prefers-color-scheme:dark){body{color:#e6edf3;background:#0d1117}code{background:#262c36}.muted{color:#9198a1}}</style>
</head><body>
<h1>What {{.Name}} measures</h1>
<p>Project: <a href="{{.RepoURL}}" rel="noopener noreferrer">{{.RepoURL}}</a>.
Telemetry is <strong>{{if .Enabled}}on{{else}}off: nothing is counted{{end}}</strong>.</p>
<p>The maintainers use <a href="https://github.com/emmanuelgautier/liftoss" rel="noopener noreferrer">liftoss</a>
to count README views, documentation page views and downloads. Only daily totals are stored, never individual visits.</p>
<h2>What is counted</h2>
<ul>
<li><strong>README views</strong> (an invisible image): a daily count. Views on github.com come through GitHub's image proxy,
which hides who you are; they are counted as such, approximately.</li>
<li><strong>Documentation page views</strong>: a daily count per page path (without query string), the host name of the referring site,
{{if .Country}}the country derived from the IP address, {{end}}and a daily count of distinct visitors.</li>
<li><strong>AI clients</strong>: when the project's MCP server reports it, the name of the AI client that connected (such as <code>cursor</code>),
and the protocol version it speaks, as a daily count. Never a version number, an address or an identifier.</li>
<li><strong>Downloads</strong> through liftoss links: a daily count per file and version{{if .Country}}, and per country{{end}}.</li>
</ul>
<h2>What is never collected</h2>
<ul>
<li>No cookies, no local storage, no fingerprinting, no identifier shared across sites or days.</li>
<li>Your IP address is used in memory only{{if .Country}}, to look up a country in a local database{{end}} and to count distinct
visitors of the day with a hash whose random key is replaced every day at midnight UTC; it is never stored or logged.</li>
<li>No raw events: a page view only adds one to daily counters.</li>
<li>Breakdowns (pages, referrers{{if .Country}}, countries{{end}}) are shown to the maintainers only when a value has at least {{.MinCount}} hits in a day.</li>
</ul>
<h2>Opting out</h2>
<p>If your browser sends <code>DNT: 1</code> (Do Not Track) or <code>Sec-GPC: 1</code> (Global Privacy Control), your visit only adds
one to the daily total: no referrer, no country, no distinct-visitor count. Bots and crawlers are not counted.</p>
{{if .Attribution}}<p class="muted">{{.Attribution}}</p>{{end}}
<p class="muted">More details: <a href="https://github.com/emmanuelgautier/liftoss/blob/main/docs/privacy.md" rel="noopener noreferrer">liftoss privacy notes</a>.</p>
</body></html>
`))

// policy is the public "what this project measures" page.
func (s *Server) policy(w http.ResponseWriter, r *http.Request) {
	tp, found, err := s.resolve(r, chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	attribution := ""
	if s.geo != nil {
		attribution = s.cfg.Telemetry.GeoIPAttribution
	}
	_ = policyTmpl.Execute(w, map[string]any{
		"Name": tp.Name, "RepoURL": tp.RepoURL, "Enabled": tp.Enabled, "Country": s.geo != nil,
		"MinCount": s.cfg.Telemetry.MinBreakdownCount, "Attribution": attribution,
	})
}

// mcpClient counts the AI client (Claude Code, Cursor…) an MCP server of the
// project reports. The body is {"c": "<clientInfo.name>", "p": "<protocol
// version>"}. The caller is a server, often running on a user's machine:
// the IP address is only used to rate-limit, never stored, never hashed and
// no distinct-visitor count is made; the client's version is not read.
func (s *Server) mcpClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in struct {
		C string `json:"c"`
		P string `json:"p"`
	}
	if body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBeaconBody)); err == nil {
		_ = json.Unmarshal(body, &in)
	}
	if tp, found, _ := s.resolve(r, id); found && tp.Enabled {
		s.countClient(r, id, tp, telemetry.NormalizeClient(in.C), telemetry.NormalizeProtocol(in.P))
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// countClient records one client report. Unlike a page view it is not
// filtered by user agent (the caller is a program, not a browser); the rate
// limit per address and project still applies. An opt-out header
// (DNT, Sec-GPC) keeps the count in the total only.
func (s *Server) countClient(r *http.Request, id string, tp storage.TelemetryProject, client, protocol string) {
	if client == "" || !s.tlimiter.Allow(s.clientIP(r).String()+"|"+id) {
		return
	}
	h := telemetry.Hit{Scope: tp.Scope, Kind: storage.TelemetryClient, ID: id}
	if !telemetry.OptOut(r.Header) {
		h.Dims = []telemetry.Dim{{Key: telemetry.DimClient, Value: client}, {Key: telemetry.DimProtocol, Value: protocol}}
	}
	s.counter.Record(h)
}
