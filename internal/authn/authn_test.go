// SPDX-License-Identifier: AGPL-3.0-only

package authn

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/oidc/oidctest"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

type fakeResolver struct {
	members map[string][]storage.Membership
	keys    map[string]struct {
		k storage.APIKey
		w storage.Workspace
	}
	calls int
}

func (f *fakeResolver) Memberships(_ context.Context, iss, sub string) ([]storage.Membership, error) {
	f.calls++
	return f.members[iss+"|"+sub], nil
}

func (f *fakeResolver) ResolveAPIKey(_ context.Context, hash []byte) (storage.APIKey, storage.Workspace, error) {
	f.calls++
	r, ok := f.keys[string(hash)]
	if !ok {
		return storage.APIKey{}, storage.Workspace{}, storage.ErrNotFound
	}
	return r.k, r.w, nil
}

func (f *fakeResolver) TouchAPIKey(context.Context, uuid.UUID) error { return nil }

func ws(slug string) storage.Workspace {
	return storage.Workspace{ID: uuid.New(), Slug: slug, Name: slug, Status: storage.StatusActive}
}

func setup(t *testing.T) (*Verifier, *oidctest.Provider, *fakeResolver) {
	t.Helper()
	p := oidctest.New(t)
	res := &fakeResolver{members: map[string][]storage.Membership{}, keys: map[string]struct {
		k storage.APIKey
		w storage.Workspace
	}{}}
	cfg := config.AuthConfig{
		Methods: []config.AuthMethod{config.AuthMethodAPIKey, config.AuthMethodOIDC},
		OIDC:    config.OIDCConfig{IssuerURL: p.Issuer(), Audience: oidctest.Audience, JWKSCacheTTL: time.Hour},
	}
	return New(cfg, res, nil), p, res
}

func TestOIDC_SingleMembership(t *testing.T) {
	v, p, res := setup(t)
	a := ws("acme")
	res.members[p.Issuer()+"|alice"] = []storage.Membership{{Workspace: a, Role: role.Owner}}
	claims := p.Claims("alice")
	claims["email"] = "alice@example.com"
	pr, err := v.Authenticate(context.Background(), p.Sign(t, claims), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Workspace.ID != a.ID || pr.Role != role.Owner || pr.Scope.WorkspaceID() != a.ID || pr.Identity.Name != "alice@example.com" {
		t.Fatalf("%+v", pr)
	}
}

func TestOIDC_WorkspaceSelection(t *testing.T) {
	v, p, res := setup(t)
	a, b, c := ws("a"), ws("b"), ws("c")
	res.members[p.Issuer()+"|bob"] = []storage.Membership{{Workspace: a, Role: role.Viewer}, {Workspace: b, Role: role.Maintainer}}
	tok := p.Sign(t, p.Claims("bob"))
	ctx := context.Background()

	if _, err := v.Authenticate(ctx, tok, "", ""); !errors.Is(err, ErrWorkspaceRequired) {
		t.Fatalf("no hint: %v", err)
	}
	pr, err := v.Authenticate(ctx, tok, "b", "")
	if err != nil || pr.Workspace.ID != b.ID || pr.Role != role.Maintainer {
		t.Fatalf("hint by slug: %+v %v", pr, err)
	}
	if pr, err := v.Authenticate(ctx, tok, a.ID.String(), ""); err != nil || pr.Workspace.ID != a.ID {
		t.Fatalf("hint by id: %v", err)
	}
	if _, err := v.Authenticate(ctx, tok, c.Slug, ""); !errors.Is(err, ErrNoWorkspaceAccess) {
		t.Fatalf("hint for a workspace the caller is not in must be refused: %v", err)
	}
	if _, err := v.Authenticate(ctx, p.Sign(t, p.Claims("nobody")), "", ""); !errors.Is(err, ErrNoWorkspaceAccess) {
		t.Fatalf("no membership: %v", err)
	}
}

func TestOIDC_Rejections(t *testing.T) {
	v, p, _ := setup(t)
	ctx := context.Background()
	bad := map[string]func(jwt.MapClaims){
		"wrong audience": func(c jwt.MapClaims) { c["aud"] = "spa-client" },
		"expired":        func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"wrong issuer":   func(c jwt.MapClaims) { c["iss"] = "https://evil.example.com" },
		"no sub":         func(c jwt.MapClaims) { delete(c, "sub") },
	}
	for name, mutate := range bad {
		c := p.Claims("alice")
		mutate(c)
		if _, err := v.AuthenticateSubject(ctx, p.Sign(t, c)); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	hs := jwt.NewWithClaims(jwt.SigningMethodHS256, p.Claims("alice"))
	raw, _ := hs.SignedString([]byte("secret"))
	if _, err := v.AuthenticateSubject(ctx, raw); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("HS256 must be refused: %v", err)
	}
	if _, err := v.AuthenticateSubject(ctx, "opaque-token"); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("opaque without introspection: %v", err)
	}
}

func TestAPIKey(t *testing.T) {
	v, _, res := setup(t)
	ctx := context.Background()
	a := ws("acme")
	add := func(scopes []string, mutate func(*storage.APIKey)) string {
		g, _ := apikey.New()
		k := storage.APIKey{ID: uuid.New(), Scopes: scopes, Name: "ci"}
		if mutate != nil {
			mutate(&k)
		}
		res.keys[string(g.Hash)] = struct {
			k storage.APIKey
			w storage.Workspace
		}{k, a}
		return g.Raw
	}
	readKey := add([]string{"read"}, nil)
	pr, err := v.Authenticate(ctx, readKey, "", apikey.ScopeRead)
	if err != nil || pr.Role != role.Viewer || pr.Workspace.ID != a.ID {
		t.Fatalf("%+v %v", pr, err)
	}
	if _, err := v.Authenticate(ctx, readKey, "", apikey.ScopeWrite); !errors.Is(err, ErrKeyScope) {
		t.Fatalf("read key used for write: %v", err)
	}
	if _, err := v.Authenticate(ctx, readKey, "other", apikey.ScopeRead); !errors.Is(err, ErrNoWorkspaceAccess) {
		t.Fatalf("key hint for another workspace: %v", err)
	}
	writeKey := add([]string{"write"}, nil)
	if pr, err := v.Authenticate(ctx, writeKey, "", apikey.ScopeRead); err != nil || pr.Role != role.Maintainer {
		t.Fatalf("write implies read and maintainer: %v", err)
	}
	mcpKey := add([]string{"mcp"}, nil)
	if _, err := v.Authenticate(ctx, mcpKey, "", apikey.ScopeRead); !errors.Is(err, ErrKeyScope) {
		t.Fatalf("mcp-only key must not use REST: %v", err)
	}
	past := time.Now().Add(-time.Minute)
	expired := add([]string{"read"}, func(k *storage.APIKey) { k.ExpiresAt = &past })
	revoked := add([]string{"read"}, func(k *storage.APIKey) { k.RevokedAt = &past })
	for name, raw := range map[string]string{"expired": expired, "revoked": revoked} {
		if _, err := v.Authenticate(ctx, raw, "", apikey.ScopeRead); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	unknown, _ := apikey.New()
	if _, err := v.Authenticate(ctx, unknown.Raw, "", apikey.ScopeRead); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unknown key: %v", err)
	}
}

func TestSuspendedWorkspace(t *testing.T) {
	v, p, res := setup(t)
	a := ws("acme")
	a.Status = "suspended"
	res.members[p.Issuer()+"|alice"] = []storage.Membership{{Workspace: a, Role: role.Owner}}
	if _, err := v.Authenticate(context.Background(), p.Sign(t, p.Claims("alice")), "", ""); !errors.Is(err, ErrWorkspaceInactive) {
		t.Fatal(err)
	}
}

func TestCache(t *testing.T) {
	res := &fakeResolver{members: map[string][]storage.Membership{"i|s": {{Workspace: ws("a"), Role: role.Viewer}}}}
	c := NewCache(res, time.Minute)
	now := time.Now()
	c.now = func() time.Time { return now }
	ctx := context.Background()
	for range 3 {
		_, _ = c.Memberships(ctx, "i", "s")
		_, _, _ = c.ResolveAPIKey(ctx, []byte("unknown-hash-unknown-hash-unknow"))
	}
	if res.calls != 2 {
		t.Fatalf("expected 2 backend calls, got %d", res.calls)
	}
	now = now.Add(2 * time.Minute)
	_, _ = c.Memberships(ctx, "i", "s")
	if res.calls != 3 {
		t.Fatalf("expired entry must be refreshed, calls=%d", res.calls)
	}
}
