// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/authn"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxPrincipal
	ctxIdentity
)

func requestID(ctx context.Context) string {
	s, _ := ctx.Value(ctxRequestID).(string)
	return s
}

func principalFrom(ctx context.Context) authn.Principal {
	p, _ := ctx.Value(ctxPrincipal).(authn.Principal)
	return p
}

func identityFrom(ctx context.Context) authn.Identity {
	id, _ := ctx.Value(ctxIdentity).(authn.Identity)
	return id
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logRequests logs method, path, status and duration. Never headers,
// bodies or query strings, which may carry tokens.
func logRequests(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id := hex.EncodeToString(b)
			w.Header().Set("X-Request-Id", id)
			ctx := context.WithValue(r.Context(), ctxRequestID, id)
			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			start := time.Now()
			defer func() {
				if rec := recover(); rec != nil {
					log.ErrorContext(ctx, "panic", "request_id", id, "panic", rec)
					if sw.status == http.StatusOK {
						http.Error(sw, `{"error":"internal","message":"internal error"}`, http.StatusInternalServerError)
					}
				}
				if r.URL.Path == "/healthz" {
					return
				}
				log.InfoContext(ctx, "request", "request_id", id, "method", r.Method, "path", r.URL.Path,
					"status", sw.status, "duration_ms", time.Since(start).Milliseconds())
			}()
			next.ServeHTTP(sw, r.WithContext(ctx))
		})
	}
}

// securityHeaders sets headers every response carries. The HTML document of
// the SPA gets its own CSP (see spa.go); API responses get a deny-all one.
func securityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// cors allows exactly the configured origins, never credentials (the API
// uses bearer tokens, not cookies).
func cors(origins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" || !slices.Contains(origins, origin) {
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", "WWW-Authenticate, X-Request-Id")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Liftoss-Workspace, Mcp-Session-Id, Mcp-Protocol-Version")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// keyScopeFor maps an HTTP method to the API-key scope it needs.
func keyScopeFor(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return apikey.ScopeRead
	default:
		return apikey.ScopeWrite
	}
}

// authenticateSubject verifies the bearer token without choosing a
// workspace (for /api/v1/me).
func (s *Server) authenticateSubject(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := s.verifier.AuthenticateSubject(r.Context(), bearer(r))
		if err != nil {
			s.authFailed(w, r, err)
			return
		}
		if !s.limiter.Allow(id.Actor()) {
			rateLimited(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxIdentity, id)))
	})
}

// authenticate resolves the caller and the workspace it acts in; every
// workspace-scoped handler runs behind it and reads the Principal (and its
// WorkspaceScope) from the context.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.verifier.Authenticate(r.Context(), bearer(r), r.Header.Get("X-Liftoss-Workspace"), keyScopeFor(r.Method))
		if err != nil {
			s.authFailed(w, r, err)
			return
		}
		if !s.limiter.Allow(p.Identity.Actor()) {
			rateLimited(w)
			return
		}
		ctx := context.WithValue(r.Context(), ctxPrincipal, p)
		ctx = context.WithValue(ctx, ctxIdentity, p.Identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) authFailed(w http.ResponseWriter, r *http.Request, err error) {
	if !isClientAuthError(err) {
		s.log.WarnContext(r.Context(), "authentication error", "error", err, "request_id", requestID(r.Context()))
	}
	writeError(w, r, s.log, err)
}

func isClientAuthError(err error) bool {
	for _, e := range []error{authn.ErrUnauthenticated, authn.ErrNoWorkspaceAccess, authn.ErrWorkspaceRequired, authn.ErrKeyScope, authn.ErrInsufficientScope, authn.ErrWorkspaceInactive} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// rateLimited answers 429.
func rateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	writeJSON(w, http.StatusTooManyRequests, &apiError{Code: "rate_limited", Message: "too many requests"})
}
