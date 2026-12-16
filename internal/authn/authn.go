// SPDX-License-Identifier: AGPL-3.0-only

// Package authn resolves a bearer credential to a caller and the workspace
// it acts in. Two methods exist: scoped API keys (lft_…) and OIDC access
// tokens from any provider (JWTs verified against the JWKS, opaque tokens
// through RFC 7662 introspection).
//
// Workspaces come from memberships, never from token claims: an OIDC
// identity is its verified (issuer, subject), looked up in
// workspace_members. The X-Liftoss-Workspace header only chooses among the
// caller's own memberships.
package authn

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/oidc"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Method is how a caller authenticated.
type Method string

// Methods.
const (
	MethodAPIKey Method = "api_key"
	MethodOIDC   Method = "oidc"
)

// Errors, by how a caller should react.
var (
	ErrUnauthenticated   = errors.New("authn: invalid or missing credentials")
	ErrNoWorkspaceAccess = errors.New("authn: no access to the requested workspace")
	ErrWorkspaceRequired = errors.New("authn: workspace selection required")
	ErrWorkspaceInactive = errors.New("authn: workspace suspended")
	ErrKeyScope          = errors.New("authn: API key lacks the required scope")

	ErrInsufficientScope   = oidc.ErrInsufficientScope
	ErrProviderUnavailable = oidc.ErrProviderUnavailable
)

// Identity is a verified caller, before a workspace is chosen.
type Identity struct {
	Method  Method
	Issuer  string
	Subject string
	// Name is a display hint from the token (email, name or
	// preferred_username). Never used for authorization.
	Name string
	// APIKey and KeyWorkspace are set for MethodAPIKey: a key is bound to
	// one workspace.
	APIKey       *storage.APIKey
	KeyWorkspace *storage.Workspace
}

// Actor is how the identity appears in the audit log.
func (id Identity) Actor() string {
	if id.Method == MethodAPIKey && id.APIKey != nil {
		return "apikey:" + id.APIKey.ID.String()
	}
	return "oidc:" + id.Issuer + "|" + id.Subject
}

// Principal is an identity acting in one workspace.
type Principal struct {
	Identity  Identity
	Workspace storage.Workspace
	Role      role.Role
	Scope     storage.WorkspaceScope
}

// Resolver looks up memberships and API keys (storage.Identity, usually
// behind a Cache).
type Resolver interface {
	Memberships(ctx context.Context, issuer, subject string) ([]storage.Membership, error)
	ResolveAPIKey(ctx context.Context, hash []byte) (storage.APIKey, storage.Workspace, error)
	TouchAPIKey(ctx context.Context, id uuid.UUID) error
}

// Verifier authenticates bearer tokens.
type Verifier struct {
	methods  map[Method]bool
	oidc     *oidc.Verifier
	resolver Resolver
	now      func() time.Time
}

// New builds a Verifier. httpClient is used for discovery, JWKS and
// introspection (nil uses a default with a timeout).
func New(cfg config.AuthConfig, resolver Resolver, httpClient *http.Client) *Verifier {
	v := &Verifier{methods: map[Method]bool{}, resolver: resolver, now: time.Now}
	for _, m := range cfg.Methods {
		v.methods[Method(m)] = true
	}
	if v.methods[MethodOIDC] {
		ov := oidc.NewVerifier(cfg.OIDC.IssuerURL, cfg.OIDC.Audience, cfg.OIDC.RequiredScopes, cfg.OIDC.JWKSCacheTTL)
		ov.RequireAccessTokenTyp = cfg.OIDC.RequireAccessTokenTyp
		ov.Introspection = oidc.IntrospectionConfig{
			Enabled:          cfg.OIDC.Introspection.Enabled,
			Endpoint:         cfg.OIDC.Introspection.Endpoint,
			ClientID:         cfg.OIDC.Introspection.ClientID,
			ClientSecret:     cfg.OIDC.Introspection.ClientSecret,
			CacheTTL:         cfg.OIDC.Introspection.CacheTTL,
			NegativeCacheTTL: cfg.OIDC.Introspection.NegativeCacheTTL,
		}
		if httpClient != nil {
			ov.HTTPClient = httpClient
		}
		v.oidc = ov
	}
	return v
}

// OIDCEnabled reports whether OIDC tokens are accepted.
func (v *Verifier) OIDCEnabled() bool { return v.oidc != nil }

// CheckStartup fails fast when the OIDC provider cannot be used.
func (v *Verifier) CheckStartup(ctx context.Context) error {
	if v.oidc == nil {
		return nil
	}
	return v.oidc.CheckStartup(ctx)
}

// AuthenticateSubject verifies a credential without choosing a workspace.
// The method is picked by the token's shape: an lft_ prefix is an API key, a
// JWS goes to OIDC, anything else is introspected when enabled.
func (v *Verifier) AuthenticateSubject(ctx context.Context, raw string) (Identity, error) {
	if raw == "" {
		return Identity{}, ErrUnauthenticated
	}
	if strings.HasPrefix(raw, apikey.Prefix) {
		return v.authenticateAPIKey(ctx, raw)
	}
	if v.oidc == nil {
		return Identity{}, ErrUnauthenticated
	}
	if alg, ok := peekAlg(raw); ok {
		if !isAsymmetricAlg(alg) {
			return Identity{}, ErrUnauthenticated
		}
		return v.verifyOIDC(ctx, raw, v.oidc.Verify)
	}
	if v.oidc.IntrospectionEnabled() {
		return v.verifyOIDC(ctx, raw, v.oidc.Introspect)
	}
	return Identity{}, ErrUnauthenticated
}

// Authenticate verifies a credential and resolves the workspace it acts in.
// hint (a workspace slug or ID, from X-Liftoss-Workspace) chooses among the
// caller's memberships and never grants access. keyScope is the API-key
// scope the operation needs (apikey.ScopeRead/Write/MCP); OIDC callers are
// authorized by role instead.
func (v *Verifier) Authenticate(ctx context.Context, raw, hint, keyScope string) (Principal, error) {
	id, err := v.AuthenticateSubject(ctx, raw)
	if err != nil {
		return Principal{}, err
	}
	return v.Resolve(ctx, id, hint, keyScope)
}

// Resolve picks the workspace for an already verified identity.
func (v *Verifier) Resolve(ctx context.Context, id Identity, hint, keyScope string) (Principal, error) {
	if id.Method == MethodAPIKey {
		w := *id.KeyWorkspace
		if hint != "" && !matchesWorkspace(hint, w) {
			return Principal{}, ErrNoWorkspaceAccess
		}
		if keyScope != "" && !keyAllows(id.APIKey.Scopes, keyScope) {
			return Principal{}, ErrKeyScope
		}
		r := role.Viewer
		if slices.Contains(id.APIKey.Scopes, apikey.ScopeWrite) {
			r = role.Maintainer
		}
		return principal(id, w, r)
	}

	members, err := v.resolver.Memberships(ctx, id.Issuer, id.Subject)
	if err != nil {
		return Principal{}, err
	}
	var chosen *storage.Membership
	switch {
	case hint != "":
		for i := range members {
			if matchesWorkspace(hint, members[i].Workspace) {
				chosen = &members[i]
				break
			}
		}
		if chosen == nil {
			return Principal{}, ErrNoWorkspaceAccess
		}
	case len(members) == 0:
		return Principal{}, ErrNoWorkspaceAccess
	case len(members) > 1:
		return Principal{}, ErrWorkspaceRequired
	default:
		chosen = &members[0]
	}
	return principal(id, chosen.Workspace, chosen.Role)
}

// ForgetMemberships drops what the resolver cached about an identity's
// workspaces, after this process changed them.
func (v *Verifier) ForgetMemberships(id Identity) {
	if f, ok := v.resolver.(interface{ Forget(issuer, subject string) }); ok {
		f.Forget(id.Issuer, id.Subject)
	}
}

// Memberships lists an OIDC identity's workspaces (an API key has exactly one).
func (v *Verifier) Memberships(ctx context.Context, id Identity) ([]storage.Membership, error) {
	if id.Method == MethodAPIKey {
		r := role.Viewer
		if slices.Contains(id.APIKey.Scopes, apikey.ScopeWrite) {
			r = role.Maintainer
		}
		return []storage.Membership{{Workspace: *id.KeyWorkspace, Role: r}}, nil
	}
	return v.resolver.Memberships(ctx, id.Issuer, id.Subject)
}

func principal(id Identity, w storage.Workspace, r role.Role) (Principal, error) {
	if w.Status != storage.StatusActive {
		return Principal{}, ErrWorkspaceInactive
	}
	sc, err := storage.NewWorkspaceScope(w.ID, r, id.Actor())
	if err != nil {
		return Principal{}, err
	}
	return Principal{Identity: id, Workspace: w, Role: r, Scope: sc}, nil
}

// keyAllows: write implies read; mcp is separate so a key handed to an AI
// assistant can be limited to the read-only MCP tools.
func keyAllows(scopes []string, need string) bool {
	if slices.Contains(scopes, need) {
		return true
	}
	return need == apikey.ScopeRead && slices.Contains(scopes, apikey.ScopeWrite)
}

func matchesWorkspace(hint string, w storage.Workspace) bool {
	if hint == w.Slug {
		return true
	}
	u, err := uuid.Parse(hint)
	return err == nil && u == w.ID
}

func (v *Verifier) authenticateAPIKey(ctx context.Context, raw string) (Identity, error) {
	if !v.methods[MethodAPIKey] || !apikey.Looks(raw) {
		return Identity{}, ErrUnauthenticated
	}
	k, w, err := v.resolver.ResolveAPIKey(ctx, apikey.Hash(raw))
	if errors.Is(err, storage.ErrNotFound) {
		return Identity{}, ErrUnauthenticated
	}
	if err != nil {
		return Identity{}, err
	}
	if k.RevokedAt != nil || (k.ExpiresAt != nil && !v.now().Before(*k.ExpiresAt)) {
		return Identity{}, ErrUnauthenticated
	}
	// Best effort: a failed touch must not fail the request.
	_ = v.resolver.TouchAPIKey(ctx, k.ID)
	return Identity{Method: MethodAPIKey, Subject: k.ID.String(), Name: k.Name, APIKey: &k, KeyWorkspace: &w}, nil
}

func (v *Verifier) verifyOIDC(ctx context.Context, raw string, verify func(context.Context, string) (jwt.MapClaims, error)) (Identity, error) {
	claims, err := verify(ctx, raw)
	switch {
	case err == nil:
	case errors.Is(err, oidc.ErrInvalidToken):
		return Identity{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	default:
		return Identity{}, err
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return Identity{}, fmt.Errorf("%w: token has no sub", ErrUnauthenticated)
	}
	// iss is the configured issuer the verifier checked, which is what
	// memberships are keyed on.
	return Identity{Method: MethodOIDC, Issuer: v.oidc.IssuerURL, Subject: sub, Name: displayName(claims)}, nil
}

func displayName(c jwt.MapClaims) string {
	for _, k := range []string{"email", "preferred_username", "name"} {
		if s, ok := c[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// peekAlg is unverified and only used to route; the verifier re-checks alg.
func peekAlg(raw string) (string, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", false
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return "", false
	}
	return header.Alg, true
}

func isAsymmetricAlg(alg string) bool {
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512":
		return true
	}
	return false
}
