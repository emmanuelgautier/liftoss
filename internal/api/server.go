// SPDX-License-Identifier: AGPL-3.0-only

// Package api is `liftoss serve api`: the authenticated REST API
// (openapi/openapi.yaml), the embedded web UI and the MCP endpoint. It is
// meant for an internal network or behind a reverse proxy; the
// internet-facing endpoints live in internal/public, a separate process.
package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/authn"
	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/ratelimit"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/verify"
)

// Deps are the server's collaborators.
type Deps struct {
	Config   *config.Root
	Store    *storage.Store
	Verifier *authn.Verifier
	// Identity resolves invitations, which belong to no workspace yet.
	Identity *storage.Identity
	Sealer   *secrets.Sealer
	Log      *slog.Logger
	// WebFS is the built SPA (web.Dist()); nil disables the UI.
	WebFS fs.FS
	// Connectors reach GitHub and the registries for discovery and
	// project creation; Verify checks ownership.
	Connectors *all.Set
	Verify     *verify.Verifier
	// Version is reported by the MCP server.
	Version string
}

// Server is the API server.
type Server struct {
	Deps
	cfg      config.APIConfig
	verifier *authn.Verifier
	log      *slog.Logger
	limiter  *ratelimit.Limiter
}

// New builds a Server.
func New(d Deps) *Server {
	return &Server{
		Deps:     d,
		cfg:      d.Config.API,
		verifier: d.Verifier,
		log:      d.Log,
		limiter:  ratelimit.New(d.Config.API.RateLimit.RequestsPerSec, d.Config.API.RateLimit.Burst, 50_000),
	}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(logRequests(s.log))
	r.Use(securityHeaders(strings.HasPrefix(s.cfg.BaseURL, "https://")))
	r.Use(cors(s.cfg.CORSOrigins))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes)
			next.ServeHTTP(w, r)
		})
	})

	r.Get("/healthz", s.healthz)
	r.Get("/config.json", s.webConfig)
	if s.cfg.DevMode {
		r.Get("/openapi.yaml", s.openAPISpec)
		r.Get("/docs", s.apiDocs)
	}

	if s.cfg.MCPEnabled {
		s.mcpRoutes(r)
	}

	r.Route("/api/v1", func(r chi.Router) {
		r.With(s.authenticateSubject).Get("/me", s.getMe)
		r.With(s.authenticateSubject).Post("/invitations/accept", s.acceptInvitation)
		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			s.workspaceRoutes(r)
			s.projectRoutes(r)
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeError(w, r, s.log, notFound("no such endpoint")) })
	})

	if s.WebFS != nil && s.cfg.Web.Enabled {
		r.NotFound(s.spa().ServeHTTP)
	}
	return r
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Handler(),
		ReadTimeout:       s.cfg.ReadTimeout,
		ReadHeaderTimeout: 5 * time.Second,
		// MCP streams responses, so the write timeout only bounds plain
		// requests; streaming handlers extend it themselves.
		WriteTimeout:   s.cfg.WriteTimeout,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
	}
	return serve(ctx, srv, s.log, "api")
}

func serve(ctx context.Context, srv *http.Server, log *slog.Logger, name string) error {
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "server", name, "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if e := <-errCh; e != nil && !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	return err
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// webConfig tells the SPA how to log in. Nothing here is secret.
func (s *Server) webConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	issuer := ""
	if s.verifier.OIDCEnabled() {
		issuer = s.Config.Auth.OIDC.IssuerURL
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"oidc": map[string]any{
			"issuer":    issuer,
			"client_id": s.cfg.Web.OIDCClientID,
			"scopes":    s.cfg.Web.OIDCScopes,
			"resource":  s.cfg.Web.OIDCResource,
		},
		"public_base_url": s.cfg.PublicBaseURL,
	})
}

func (s *Server) openAPISpec(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(s.cfg.OpenAPISpecPath)
	if err != nil {
		writeError(w, r, s.log, notFound("openapi spec not found at api.openapi_spec_path"))
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(b)
}

// apiDocs renders the spec with Scalar (loaded from a pinned CDN version;
// dev mode only).
func (s *Server) apiDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src https://cdn.jsdelivr.net; style-src 'unsafe-inline' https://cdn.jsdelivr.net; "+
			"font-src https://cdn.jsdelivr.net data:; img-src 'self' data: https:; connect-src 'self'; frame-ancestors 'none'")
	_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><title>liftoss API</title></head><body>
<script id="api-reference" data-url="/openapi.yaml"></script>
<script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.25.130"></script></body></html>`))
}
