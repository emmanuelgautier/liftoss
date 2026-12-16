// SPDX-License-Identifier: AGPL-3.0-only

// Package connectortest serves recorded registry responses (testdata/) from
// an httptest server, so connector tests never touch the network.
package connectortest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// Route answers one request URI (path plus query, or path alone).
type Route struct {
	// File is served as the body (relative to the test's directory).
	File string
	// Body is served when File is empty.
	Body string
	// Status defaults to 200.
	Status int
	// Header is added to the response (e.g. Location for redirects).
	Header map[string]string
}

// Server is a fake registry.
type Server struct {
	*httptest.Server
	mu   sync.Mutex
	hits []*http.Request
}

// Hits returns the requests received so far.
func (s *Server) Hits() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*http.Request(nil), s.hits...)
}

// New starts a fake registry and returns it with an httpx client allowed to
// reach it. Unknown URIs get a 404.
func New(t *testing.T, routes map[string]Route) (*Server, *httpx.Client) {
	t.Helper()
	s := &Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits = append(s.hits, r.Clone(r.Context()))
		s.mu.Unlock()
		rt, ok := routes[r.URL.RequestURI()]
		if !ok {
			rt, ok = routes[r.URL.EscapedPath()]
		}
		if !ok {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		body := []byte(rt.Body)
		if rt.File != "" {
			b, err := os.ReadFile(rt.File)
			if err != nil {
				t.Errorf("fixture %s: %v", rt.File, err)
				http.Error(w, "fixture missing", http.StatusInternalServerError)
				return
			}
			body = b
		}
		w.Header().Set("Content-Type", "application/json")
		for k, v := range rt.Header {
			w.Header().Set(k, v)
		}
		if rt.Status != 0 {
			w.WriteHeader(rt.Status)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	c := httpx.New(httpx.Options{
		UserAgent: "liftoss-test", Timeout: 5 * time.Second, MaxBodyBytes: 8 << 20,
		AllowedHosts: []string{u.Hostname()}, AllowPrivateIPs: true,
	})
	return s, c
}
