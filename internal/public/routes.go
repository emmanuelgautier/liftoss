// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// routes registers the rate-limited public endpoints.
//
//	/badge/{workspace}/{project}.svg            combined badge
//	/badge/{workspace}/{project}.json           shields.io endpoint JSON
//	/badge/{workspace}/{project}/{registry}.svg per-registry badge (and .json)
//	/api/v1/projects/{workspace}/{project}      public project data
//	/badge/{workspace}/{project}/adoption.svg   adoption index against the project's own history
//	/p/{workspace}/{project}                    public project page (HTML)
//
// and, when public.telemetry.enabled is set, the telemetry endpoints (see
// telemetry.go).
//
// Badges carry no tracking: no cookies, no per-viewer data, nothing logged
// beyond method, path and status.
func (s *Server) routes(r chi.Router) {
	r.Get("/badge/{workspace}/{file}", s.badge)
	r.Get("/badge/{workspace}/{project}/{file}", s.badge)
	r.Get("/api/v1/projects/{workspace}/{project}", s.projectJSON)
	r.Get("/p/{workspace}/{project}", s.projectPage)
	if s.counter != nil {
		s.telemetryRoutes(r)
	}
}

// cache keeps rendered responses for public.badge_cache_ttl, so a popular
// README costs one set of queries per TTL.
type cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]cacheEntry
}

type cacheEntry struct {
	body        []byte
	contentType string
	status      int
	// short marks answers that may change soon (not found): cached 5 minutes.
	short   bool
	expires time.Time
}

const maxCacheEntries = 10_000

const contentTypeJSON = "application/json"

func (c *cache) get(k string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || time.Now().After(e.expires) {
		return cacheEntry{}, false
	}
	return e, true
}

func (c *cache) put(k string, e cacheEntry) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCacheEntries {
		now := time.Now()
		for key, v := range c.entries {
			if now.After(v.expires) {
				delete(c.entries, key)
			}
		}
		if len(c.entries) >= maxCacheEntries {
			c.entries = map[string]cacheEntry{}
		}
	}
	ttl := c.ttl
	if e.short || e.status != http.StatusOK {
		// Becoming public must show quickly.
		ttl = min(ttl, time.Minute)
	}
	e.expires = time.Now().Add(ttl)
	c.entries[k] = e
}

// cached serves a response from the cache, or computes and caches it.
func (s *Server) cached(w http.ResponseWriter, r *http.Request, compute func(ctx context.Context) (cacheEntry, error)) {
	key := r.URL.Path
	e, ok := s.cache.get(key)
	if !ok {
		var err error
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if e, err = compute(ctx); err != nil {
			s.log.ErrorContext(r.Context(), "public request failed", "path", r.URL.Path, "error", err)
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		s.cache.put(key, e)
	}
	sum := sha256.Sum256(e.body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("Content-Type", e.contentType)
	h.Set("ETag", etag)
	maxAge := int(s.cfg.BadgeCacheTTL.Seconds())
	if e.status != http.StatusOK || e.short {
		maxAge = min(maxAge, 300)
	}
	h.Set("Cache-Control", fmt.Sprintf("public, max-age=%d, stale-while-revalidate=%d", maxAge, maxAge))
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(e.status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(e.body)
	}
}

// badge serves every badge route. A missing, private or unknown project and
// an unknown registry all answer the same "not found" badge, so badges
// cannot be used to probe which private projects exist.
func (s *Server) badge(w http.ResponseWriter, r *http.Request) {
	ws := chi.URLParam(r, "workspace")
	project, registry := chi.URLParam(r, "project"), ""
	file := chi.URLParam(r, "file")
	base, ext, ok := cutExt(file)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if project == "" {
		project = base
	} else {
		registry = base
		if registry != adoptionBadge && !connectors.IsSupported(registry) {
			http.NotFound(w, r)
			return
		}
	}
	s.cached(w, r, func(ctx context.Context) (cacheEntry, error) {
		b, found, err := s.badgeFor(ctx, ws, project, registry)
		if err != nil {
			return cacheEntry{}, err
		}
		// A "not found" badge is still a 200: README renderers and image
		// proxies show nothing at all for an error status.
		if !found {
			b = insights.Badge{Label: "liftoss", Message: "not found", Color: insights.ColorGrey}
		}
		if ext == "json" {
			body, _ := json.Marshal(map[string]any{
				"schemaVersion": 1, "label": b.Label, "message": b.Message,
				"color": strings.TrimPrefix(b.Color, "#"), "cacheSeconds": int(s.cfg.BadgeCacheTTL.Seconds()),
			})
			return cacheEntry{body: body, contentType: contentTypeJSON, status: http.StatusOK, short: !found}, nil
		}
		return cacheEntry{body: renderBadge(b.Label, b.Message, b.Color), contentType: "image/svg+xml; charset=utf-8",
			status: http.StatusOK, short: !found}, nil
	})
}

func cutExt(file string) (string, string, bool) {
	for _, ext := range []string{"svg", "json"} {
		if base, ok := strings.CutSuffix(file, "."+ext); ok && base != "" {
			return base, ext, true
		}
	}
	return "", "", false
}

// adoptionBadge is the badge name that shows the adoption index.
const adoptionBadge = "adoption"

func (s *Server) badgeFor(ctx context.Context, ws, project, registry string) (insights.Badge, bool, error) {
	ps, _, err := s.store.ResolvePublicProject(ctx, ws, project)
	if errors.Is(err, storage.ErrNotFound) {
		return insights.Badge{}, false, nil
	}
	if err != nil {
		return insights.Badge{}, false, err
	}
	view := s.store.ProjectView(ps)
	if registry == adoptionBadge {
		b, err := insights.AdoptionBadge(ctx, view, time.Now())
		return b, err == nil, err
	}
	if registry == "" {
		b, err := insights.CombinedBadge(ctx, view, time.Now())
		return b, err == nil, err
	}
	return insights.RegistryBadge(ctx, view, registry, time.Now())
}

// publicCard is a distribution card without internal fields (schedule,
// errors, credentials).
type publicCard struct {
	Registry        string                 `json:"registry"`
	Identifier      string                 `json:"identifier"`
	URL             string                 `json:"url"`
	Metrics         []insights.MetricValue `json:"metrics"`
	LatestVersion   string                 `json:"latest_version"`
	LatestVersionAt *time.Time             `json:"latest_version_at"`
	Notes           []string               `json:"notes"`
}

func (s *Server) projectJSON(w http.ResponseWriter, r *http.Request) {
	ws, slug := chi.URLParam(r, "workspace"), chi.URLParam(r, "project")
	s.cached(w, r, func(ctx context.Context) (cacheEntry, error) {
		ps, p, err := s.store.ResolvePublicProject(ctx, ws, slug)
		if errors.Is(err, storage.ErrNotFound) {
			return cacheEntry{body: []byte(`{"error":"not_found"}`), contentType: contentTypeJSON, status: http.StatusNotFound, short: true}, nil
		}
		if err != nil {
			return cacheEntry{}, err
		}
		o, err := insights.BuildOverview(ctx, s.store.ProjectView(ps), p, time.Now())
		if err != nil {
			return cacheEntry{}, err
		}
		cards := make([]publicCard, 0, len(o.Cards))
		for _, c := range o.Cards {
			cards = append(cards, publicCard{Registry: c.Distribution.Registry, Identifier: c.Distribution.Identifier, URL: c.URL,
				Metrics: c.Metrics, LatestVersion: c.LatestVersion, LatestVersionAt: c.LatestVersionAt, Notes: c.Notes})
		}
		attribution := o.Attribution
		if attribution == nil {
			attribution = []string{}
		}
		body, err := json.Marshal(map[string]any{
			"project": map[string]any{
				"slug": p.Slug, "name": p.Name, "description": p.Description, "repo_url": p.RepoURL, "ownership_verified": p.Verified(),
			},
			"totals": o.Totals, "cards": cards, "registries": o.Registries,
			"attribution": attribution, "generated_at": time.Now().UTC(),
			"sources": "Registry APIs; " + ecosystems.Attribution + " where noted",
		})
		return cacheEntry{body: body, contentType: contentTypeJSON, status: http.StatusOK}, err
	})
}
