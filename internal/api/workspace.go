// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/authn"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/snapcraft"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func (s *Server) workspaceRoutes(r chi.Router) {
	r.Get("/workspace", s.getWorkspace)
	r.Get("/members", s.listMembers)
	r.Put("/members", s.upsertMember)
	r.Delete("/members", s.removeMember)
	r.Get("/invitations", s.listInvitations)
	r.Post("/invitations", s.createInvitation)
	r.Delete("/invitations/{id}", s.revokeInvitation)
	r.Get("/audit-log", s.listAuditLog)
	r.Get("/api-keys", s.listAPIKeys)
	r.Post("/api-keys", s.createAPIKey)
	r.Delete("/api-keys/{id}", s.revokeAPIKey)
	r.Get("/credentials", s.listCredentials)
	r.Post("/credentials", s.createCredential)
	r.Delete("/credentials/{id}", s.deleteCredential)
	s.notificationRoutes(r)
}

type items[T any] struct {
	Items []T `json:"items"`
}

func list[T any](v []T) items[T] {
	if v == nil {
		v = []T{}
	}
	return items[T]{Items: v}
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	id := identityFrom(r.Context())
	ms, err := s.verifier.Memberships(r.Context(), id)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if ms == nil {
		ms = []storage.Membership{}
	}
	subject := id.Subject
	writeJSON(w, http.StatusOK, map[string]any{
		"method": id.Method, "issuer": id.Issuer, "subject": subject, "name": id.Name, "memberships": ms,
	})
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"workspace": p.Workspace, "role": p.Role, "public_base_url": s.cfg.PublicBaseURL})
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	ms, err := s.Store.ListMembers(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(ms))
}

func (s *Server) upsertMember(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Issuer      string `json:"issuer"`
		Subject     string `json:"subject"`
		Role        string `json:"role"`
		DisplayName string `json:"display_name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	rl, err := role.Parse(in.Role)
	if err != nil || in.Issuer == "" || in.Subject == "" {
		writeError(w, r, s.log, badRequest("issuer, subject and a valid role are required"))
		return
	}
	if err := s.Store.UpsertMember(r.Context(), principalFrom(r.Context()).Scope, storage.Member{
		Issuer: in.Issuer, Subject: in.Subject, Role: rl, DisplayName: in.DisplayName,
	}); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("issuer") == "" || q.Get("subject") == "" {
		writeError(w, r, s.log, badRequest("issuer and subject are required"))
		return
	}
	if err := s.Store.RemoveMember(r.Context(), principalFrom(r.Context()).Scope, q.Get("issuer"), q.Get("subject")); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.Store.ListAPIKeys(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(keys))
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var in struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if err := apikey.ValidateScopes(in.Scopes); err != nil || in.Name == "" {
		writeError(w, r, s.log, badRequest("a name and valid scopes (read, write, mcp) are required"))
		return
	}
	// An API key cannot mint other keys: keys are created by people.
	if p.Identity.Method != authn.MethodOIDC {
		writeError(w, r, s.log, forbidden("API keys can only be created by a signed-in member"))
		return
	}
	g, err := apikey.New()
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	k := storage.APIKey{Name: in.Name, Prefix: g.Display, Scopes: in.Scopes}
	if in.ExpiresInDays > 0 {
		exp := time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		k.ExpiresAt = &exp
	}
	out, err := s.Store.CreateAPIKey(r.Context(), p.Scope, k, g.Hash)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"api_key": out, "key": g.Raw})
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, s.log, notFound("no such API key"))
		return
	}
	if err := s.Store.RevokeAPIKey(r.Context(), principalFrom(r.Context()).Scope, id); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listCredentials(w http.ResponseWriter, r *http.Request) {
	cs, err := s.Store.ListCredentials(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(cs))
}

// githubTokenKind is a fine-grained GitHub token (traffic).
const githubTokenKind = "github_token"

// credentialScopes documents what each credential kind is expected to grant.
// liftoss never asks for more (see docs/connectors/github.md).
var credentialScopes = map[string][]string{
	githubTokenKind:          {"administration:read (traffic)", "metadata:read"},
	snapcraft.CredentialKind: {"package_metrics"},
}

// credentialRegistry is the registry each credential kind can be attached to.
var credentialRegistry = map[string]connectors.Registry{
	githubTokenKind:          connectors.GitHub,
	snapcraft.CredentialKind: connectors.Snapcraft,
}

// maxSecretBytes bounds a stored secret (exported Snapcraft logins are a
// few KB).
const maxSecretBytes = 16 << 10

// credentialLabels name each kind in generated credential names.
var credentialLabels = map[string]string{
	githubTokenKind:          "GitHub token",
	snapcraft.CredentialKind: "Snapcraft login",
}

// normalizeSecret rejects secrets that cannot work, before they are
// stored, and returns the form to store. Errors never echo the secret.
func normalizeSecret(kind, secret string) (string, error) {
	switch kind {
	case snapcraft.CredentialKind:
		norm, err := snapcraft.NormalizeCredential(secret)
		if err != nil {
			return "", badRequest("this is not an exported Snapcraft login: paste the content of the file `snapcraft export-login` wrote")
		}
		return norm, nil
	default:
		s := strings.TrimSpace(secret)
		if strings.ContainsAny(s, " \t\n") {
			return "", badRequest("a token is a single line without spaces")
		}
		return s, nil
	}
}

func (s *Server) createCredential(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	if err := p.Scope.Require(role.Owner); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var in struct {
		Kind      string     `json:"kind"`
		Name      string     `json:"name"`
		Secret    string     `json:"secret"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	scopes, ok := credentialScopes[in.Kind]
	if !ok || strings.TrimSpace(in.Secret) == "" || len(in.Secret) > maxSecretBytes || len(in.Name) > 200 {
		writeError(w, r, s.log, badRequest("kind (github_token or snapcraft_login) and a secret (at most 16 KiB) are required; name is at most 200 characters"))
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = credentialLabels[in.Kind] + " (" + time.Now().UTC().Format(time.DateOnly) + ")"
	}
	norm, err := normalizeSecret(in.Kind, in.Secret)
	in.Secret = norm
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	sealed, err := s.Sealer.Seal(r.Context(), []byte(in.Secret), secrets.CredentialAAD(p.Workspace.ID.String(), in.Kind))
	in.Secret = ""
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out, err := s.Store.CreateCredential(r.Context(), p.Scope, storage.Credential{Kind: in.Kind, Name: in.Name, Scopes: scopes, ExpiresAt: in.ExpiresAt},
		storage.Sealed{KeyID: sealed.KeyID, WrappedKey: sealed.WrappedKey, Ciphertext: sealed.Ciphertext})
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) deleteCredential(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, s.log, notFound("no such credential"))
		return
	}
	if err := s.Store.DeleteCredential(r.Context(), principalFrom(r.Context()).Scope, id); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
