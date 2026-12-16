// SPDX-License-Identifier: AGPL-3.0-only

// Package public is `liftoss serve public`: the internet-facing, untrusted
// edge. It serves badges, public project data and, when turned on, project
// telemetry (README pixel, docs beacon, download redirect). It has its own
// process and Postgres pool, reads only through storage.PublicStore
// (projects marked public, or telemetry IDs), writes nothing but daily
// telemetry counters, never sets cookies, and never stores client IP
// addresses.
package public

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/ratelimit"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
)

// Server is the public server.
type Server struct {
	cfg     config.PublicConfig
	store   *storage.PublicStore
	log     *slog.Logger
	limiter *ratelimit.Limiter
	proxies []netip.Prefix
	cache   *cache

	// Telemetry (nil counter when public.telemetry.enabled is false).
	counter  *telemetry.Counter
	tstore   telemetryStore
	tlimiter *ratelimit.Limiter
	// tlimiterCamo is tlimiter for GitHub's image proxy.
	tlimiterCamo *ratelimit.Limiter
	tcache       *resolveCache
	geo          telemetry.Geo
}

// camoRate multiplies the telemetry rate limit for GitHub's image proxy.
const camoRate = 20

// Option configures a Server.
type Option func(*Server)

// WithGeo enables the country dimension of telemetry.
func WithGeo(g telemetry.Geo) Option { return func(s *Server) { s.geo = g } }

// New builds a Server.
func New(cfg config.PublicConfig, store *storage.PublicStore, log *slog.Logger, opts ...Option) *Server {
	s := &Server{
		cfg: cfg, store: store, log: log,
		limiter: ratelimit.New(cfg.RateLimit.RequestsPerSec, cfg.RateLimit.Burst, 100_000),
		cache:   &cache{ttl: cfg.BadgeCacheTTL, entries: map[string]cacheEntry{}},
	}
	for _, p := range cfg.TrustedProxies {
		if pr, err := netip.ParsePrefix(p); err == nil {
			s.proxies = append(s.proxies, pr)
		}
	}
	if cfg.Telemetry.Enabled {
		s.tstore = store
		s.counter = telemetry.NewCounter(store, log)
		s.tlimiter = ratelimit.New(cfg.Telemetry.RateLimit.RequestsPerSec, cfg.Telemetry.RateLimit.Burst, 100_000)
		s.tlimiterCamo = ratelimit.New(camoRate*cfg.Telemetry.RateLimit.RequestsPerSec, camoRate*cfg.Telemetry.RateLimit.Burst, 10_000)
		s.tcache = &resolveCache{entries: map[string]resolveEntry{}}
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// FlushTelemetry writes buffered telemetry counters now.
func (s *Server) FlushTelemetry(ctx context.Context) error {
	if s.counter == nil {
		return nil
	}
	return s.counter.Flush(ctx)
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.headers)
	r.Get("/healthz", s.healthz)
	r.Group(func(r chi.Router) {
		r.Use(s.rateLimit)
		s.routes(r)
	})
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	return r
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Handler(),
		ReadTimeout:       s.cfg.ReadTimeout,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		s.log.Info("listening", "server", "public", "addr", srv.Addr, "telemetry", s.counter != nil)
		errCh <- srv.ListenAndServe()
	}()
	flushCtx, stopFlush := context.WithCancel(context.Background())
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		if s.counter != nil {
			s.counter.Run(flushCtx, s.cfg.Telemetry.FlushInterval)
		}
	}()
	// The last flush runs after the HTTP server stopped accepting hits.
	defer func() { stopFlush(); <-flushed }()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := srv.Shutdown(sctx)
	if e := <-errCh; e != nil && !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	return err
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; sandbox")
		// Badges are embedded everywhere: allow cross-origin reads, no cookies.
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Access-Control-Allow-Origin", "*")
		// The docs beacon is the only endpoint taking a body (POST, from
		// navigator.sendBeacon); OPTIONS answers a preflight if a page sends
		// it with a non-simple content type.
		// The MCP client report (/m/) is also a POST, from servers.
		beacon := s.counter != nil && (strings.HasPrefix(r.URL.Path, "/b/") || strings.HasPrefix(r.URL.Path, "/m/"))
		switch {
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
		case beacon && r.Method == http.MethodPost:
		case beacon && r.Method == http.MethodOptions:
			h.Set("Access-Control-Allow-Methods", "POST")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The IP is only used as an in-memory bucket key, never logged or stored.
		if !s.limiter.Allow(s.clientIP(r).String()) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP is the TCP peer, or, when the peer is a trusted proxy, the
// right-most X-Forwarded-For address that is not itself a trusted proxy.
func (s *Server) clientIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	peer = peer.Unmap()
	if !s.trusted(peer) {
		return peer
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			break
		}
		a = a.Unmap()
		if !s.trusted(a) {
			return a
		}
	}
	return peer
}

func (s *Server) trusted(a netip.Addr) bool {
	for _, p := range s.proxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	if err := s.store.Ping(ctx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}
