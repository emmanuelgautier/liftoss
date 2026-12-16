// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// spa serves the embedded web app: real files as-is (hashed assets are
// immutable), everything else falls back to index.html for client-side
// routing. The HTML gets a strict CSP: scripts and styles only from this
// origin, API calls to this origin and the OIDC issuer (token endpoint),
// badge previews from the public server.
func (s *Server) spa() http.Handler {
	files := http.FileServerFS(s.WebFS)
	index, err := fs.ReadFile(s.WebFS, "index.html")
	csp := s.spaCSP()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, r, s.log, notFound("not found"))
			return
		}
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("The web UI was not built into this binary. Run `pnpm -C web build` and rebuild, or use the API.\n"))
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if st, statErr := fs.Stat(s.WebFS, p); statErr == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
				files.ServeHTTP(w, r)
				return
			}
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", csp)
		_, _ = w.Write(index)
	})
}

func (s *Server) spaCSP() string {
	connect := []string{"'self'"}
	if o := origin(s.Config.Auth.OIDC.IssuerURL); o != "" {
		connect = append(connect, o)
	}
	img := []string{"'self'", "data:"}
	if o := origin(s.cfg.PublicBaseURL); o != "" {
		img = append(img, o)
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		// Recharts and Radix set inline style attributes.
		"style-src 'self' 'unsafe-inline'",
		"img-src " + strings.Join(img, " "),
		"connect-src " + strings.Join(connect, " "),
		"font-src 'self'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
