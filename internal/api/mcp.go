// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/mcp"
)

const mcpResourceMetadataPath = "/.well-known/oauth-protected-resource/mcp"

// mcpRoutes serves MCP over streamable HTTP at /mcp. Each request is
// authenticated with a bearer token (OIDC access token, or an API key with
// the "mcp" scope) and gets a server bound to the caller's workspace.
// Sessions are stateless: nothing is kept between requests.
func (s *Server) mcpRoutes(r interface {
	Get(string, http.HandlerFunc)
	Handle(string, http.Handler)
}) {
	r.Get("/.well-known/oauth-protected-resource", s.protectedResourceMetadata)
	r.Get(mcpResourceMetadataPath, s.protectedResourceMetadata)
	h := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		return mcp.NewServer(mcp.StoreBackend{Store: s.Store, Scope: principalFrom(r.Context()).Scope,
			MinBreakdownCount: s.Config.Public.Telemetry.MinBreakdownCount}, s.Version)
	}, &sdk.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		Logger:       s.log,
		// The localhost guard defends servers that trust the network
		// position of a browser (DNS rebinding). /mcp requires an explicit
		// bearer token, which a rebinding page cannot obtain, and the guard
		// would reject every request from a reverse proxy on the same host.
		DisableLocalhostProtection: true,
	})
	r.Handle("/mcp", s.authenticateMCP(h))
}

// protectedResourceMetadata is RFC 9728 metadata so MCP clients can find
// the authorization server.
func (s *Server) protectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	md := map[string]any{
		"resource":                 strings.TrimRight(s.cfg.BaseURL, "/") + "/mcp",
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "liftoss",
	}
	if s.verifier.OIDCEnabled() {
		md["authorization_servers"] = []string{s.Config.Auth.OIDC.IssuerURL}
		if sc := s.Config.Auth.OIDC.RequiredScopes; len(sc) > 0 {
			md["scopes_supported"] = sc
		}
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSONCacheable(w, http.StatusOK, md)
}

func (s *Server) authenticateMCP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.verifier.Authenticate(r.Context(), bearer(r), r.Header.Get("X-Liftoss-Workspace"), apikey.ScopeMCP)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+strings.TrimRight(s.cfg.BaseURL, "/")+mcpResourceMetadataPath+`"`)
			s.authFailed(w, r, err)
			return
		}
		if !s.limiter.Allow(p.Identity.Actor()) {
			rateLimited(w)
			return
		}
		ctx := context.WithValue(r.Context(), ctxPrincipal, p)
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, ctxIdentity, p.Identity)))
	})
}
