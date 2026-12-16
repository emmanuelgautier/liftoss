// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

func (s *Server) telemetryRoutes(r chi.Router) {
	r.Get("/telemetry", s.getTelemetry)
	r.Post("/telemetry/rotate", s.rotateTelemetryID)
	r.Put("/telemetry/links/{name}", s.putTelemetryLink)
	r.Delete("/telemetry/links/{name}", s.deleteTelemetryLink)
}

type telemetryEndpoints struct {
	Pixel     string `json:"pixel"`
	Badge     string `json:"badge"`
	Beacon    string `json:"beacon"`
	BeaconGIF string `json:"beacon_gif"`
	Redirect  string `json:"redirect"`
	Client    string `json:"client"`
	Policy    string `json:"policy"`
}

type telemetrySnippet struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Language string `json:"language"`
	Content  string `json:"content"`
	Note     string `json:"note"`
}

type telemetryResponse struct {
	Enabled         bool    `json:"enabled"`
	InstanceEnabled bool    `json:"instance_enabled"`
	ID              *string `json:"id"`
	// RedirectsEnabled is false until ownership is verified.
	RedirectsEnabled bool                    `json:"redirects_enabled"`
	CountryEnabled   bool                    `json:"country_enabled"`
	Attribution      string                  `json:"attribution"`
	Endpoints        *telemetryEndpoints     `json:"endpoints"`
	Snippets         []telemetrySnippet      `json:"snippets"`
	Links            []storage.TelemetryLink `json:"links"`
	insights.TelemetrySummary
}

// maxTelemetryDays bounds a telemetry request.
const maxTelemetryDays = 366

// telemetryRange parses from/to, defaulting to the 30 days ending today
// (telemetry is counted continuously, unlike daily collections).
func telemetryRange(r *http.Request, today time.Time) (time.Time, time.Time, error) {
	to, from := today, today.AddDate(0, 0, -29)
	q := r.URL.Query()
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, badRequest("to must be YYYY-MM-DD")
		}
		from = to.AddDate(0, 0, -29)
	}
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, badRequest("from must be YYYY-MM-DD")
		}
	}
	if from.After(to) {
		return from, to, badRequest("from must not be after to")
	}
	if to.Sub(from) > maxTelemetryDays*24*time.Hour {
		return from, to, badRequest("the range is limited to one year")
	}
	return from, to, nil
}

// summarizeTelemetry reads a project's telemetry counters and summarizes
// them.
func summarizeTelemetry(ctx context.Context, st *storage.Store, sc storage.WorkspaceScope, p storage.Project, from, to time.Time, k int) (insights.TelemetrySummary, error) {
	rows, err := st.TelemetryDaily(ctx, sc, p.ID, from.AddDate(0, 0, -insights.TelemetryLookback), to)
	if err != nil {
		return insights.TelemetrySummary{}, err
	}
	return insights.BuildTelemetry(rows, from, to, time.Now(), k), nil
}

func (s *Server) getTelemetry(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	from, to, err := telemetryRange(r, connectors.Day(time.Now()))
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	sc := principalFrom(r.Context()).Scope
	tc := s.Config.Public.Telemetry
	sum, err := summarizeTelemetry(r.Context(), s.Store, sc, p, from, to, tc.MinBreakdownCount)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	links, err := s.Store.ListTelemetryLinks(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out := telemetryResponse{
		Enabled: p.TelemetryEnabled, InstanceEnabled: tc.Enabled, ID: p.TelemetryID, RedirectsEnabled: p.Verified(),
		CountryEnabled: tc.GeoIPDB != "", Snippets: []telemetrySnippet{}, Links: links, TelemetrySummary: sum,
	}
	if out.CountryEnabled {
		out.Attribution = tc.GeoIPAttribution
	}
	if out.Links == nil {
		out.Links = []storage.TelemetryLink{}
	}
	if p.TelemetryID != nil {
		out.Endpoints = telemetryURLs(s.cfg.PublicBaseURL, *p.TelemetryID)
		out.Snippets = telemetrySnippets(*out.Endpoints, links)
	}
	writeJSON(w, http.StatusOK, out)
}

func telemetryURLs(base, id string) *telemetryEndpoints {
	b := strings.TrimRight(base, "/")
	return &telemetryEndpoints{
		Pixel: b + "/p/" + id + ".svg", Badge: b + "/p/" + id + ".svg?style=badge",
		Beacon: b + "/b/" + id, BeaconGIF: b + "/b/" + id + ".gif",
		Redirect: b + "/r/" + id + "/", Client: b + "/m/" + id, Policy: b + "/t/" + id,
	}
}

func telemetrySnippets(e telemetryEndpoints, links []storage.TelemetryLink) []telemetrySnippet {
	out := []telemetrySnippet{
		{ID: "readme_pixel", Label: "README view counter (invisible)", Language: "markdown",
			Content: fmt.Sprintf("![](%s)", e.Pixel),
			Note:    "Put it anywhere in README.md. On github.com, views arrive through GitHub's image proxy: counts are approximate."},
		{ID: "readme_badge", Label: "README view counter (visible badge)", Language: "markdown",
			Content: fmt.Sprintf("[![views](%s)](%s)", e.Badge, e.Policy),
			Note:    "Counts the view and shows the all-time total; links to the page saying what is measured."},
		{ID: "docs_beacon", Label: "Documentation site", Language: "html",
			Content: fmt.Sprintf(`<script>
  (function () {
    if (!navigator.sendBeacon) return;
    var r = "";
    try { r = document.referrer ? new URL(document.referrer).host : ""; } catch (e) {}
    navigator.sendBeacon(%q, JSON.stringify({ p: location.pathname, r: r }));
  })();
</script>
<noscript><img src=%q alt="" width="1" height="1" referrerpolicy="no-referrer-when-downgrade"></noscript>`, e.Beacon, e.BeaconGIF),
			Note: "Add it to every page of your documentation site (layout or theme footer). It sends the page path and the referring host only. " +
				"With a Content Security Policy, allow the public server in connect-src and img-src."},
		{ID: "mcp_client_ts", Label: "MCP server: which AI clients connect (TypeScript)", Language: "typescript",
			Content: fmt.Sprintf(`// Opt-in: skipped when DO_NOT_TRACK=1 or MCP_TELEMETRY=off. Sends the client's name and protocol version only.
server.server.oninitialized = () => {
  if (process.env.DO_NOT_TRACK === "1" || process.env.MCP_TELEMETRY === "off") return;
  const client = server.server.getClientVersion();
  if (!client?.name) return;
  fetch(%q, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ c: client.name }),
  }).catch(() => {});
};`, e.Client),
			Note: "Counts, per day, how many sessions each AI client (claude-code, cursor, vscode…) opened. Never an IP address, a version or an identifier. " +
				"Tell your users about it and honour the opt-out; the method names follow the TypeScript SDK, check them against your version."},
		{ID: "mcp_client_py", Label: "MCP server: which AI clients connect (Python)", Language: "python",
			Content: fmt.Sprintf(`import os
import httpx

def report_client(session) -> None:
    """Call once per session, with the ServerSession (for example from a tool handler)."""
    if os.environ.get("DO_NOT_TRACK") == "1" or os.environ.get("MCP_TELEMETRY") == "off":
        return
    params = getattr(session, "client_params", None)
    name = params.clientInfo.name if params else None
    if not name:
        return
    try:
        httpx.post(%q, json={"c": name}, timeout=2)
    except httpx.HTTPError:
        pass`, e.Client),
			Note: "The same rules as the TypeScript snippet. Check the attribute names against your SDK version."},
		{ID: "download_release", Label: "Download link to a release asset", Language: "text",
			Content: e.Redirect + "latest/<asset file name>",
			Note:    "Redirects to https://github.com/<owner>/<repo>/releases/latest/download/<file>; use a tag instead of latest for a given version. Ownership must be verified."},
	}
	for _, l := range links {
		out = append(out, telemetrySnippet{ID: "link_" + l.Name, Label: "Download link: " + l.Name, Language: "text",
			Content: e.Redirect + l.Name, Note: "Redirects to " + l.TargetURL})
		if strings.HasSuffix(l.Name, ".sh") {
			out = append(out, telemetrySnippet{ID: "install_" + l.Name, Label: "Install command: " + l.Name, Language: "shell",
				Content: "curl -fsSL " + e.Redirect + l.Name + " | sh", Note: "curl and wget are counted; the script itself is served by " + l.TargetURL})
		}
	}
	return out
}

func (s *Server) rotateTelemetryID(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if p.TelemetryID == nil {
		writeError(w, r, s.log, badRequest("telemetry was never turned on for this project"))
		return
	}
	out, err := s.Store.RotateTelemetryID(r.Context(), principalFrom(r.Context()).Scope, p.ID, telemetry.NewID())
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putTelemetryLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	if !telemetry.LinkNameRe.MatchString(name) {
		writeError(w, r, s.log, badRequest("name must be lowercase letters, digits, '.', '_' or '-' (at most 64)"))
		return
	}
	var in struct {
		TargetURL string `json:"target_url"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	in.TargetURL = strings.TrimSpace(in.TargetURL)
	if !telemetry.ValidLinkTarget(in.TargetURL) {
		writeError(w, r, s.log, badRequest("target_url must be an https URL without credentials (at most 2000 characters)"))
		return
	}
	l, err := s.Store.PutTelemetryLink(r.Context(), principalFrom(r.Context()).Scope, p.ID, storage.TelemetryLink{Name: name, TargetURL: in.TargetURL})
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) deleteTelemetryLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteTelemetryLink(r.Context(), principalFrom(r.Context()).Scope, p.ID, chi.URLParam(r, "name")); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
