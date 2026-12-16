// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/discover"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
	"github.com/emmanuelgautier/liftoss/internal/verify"
)

func (s *Server) projectRoutes(r chi.Router) {
	r.Post("/discover", s.discoverRepo)
	r.Get("/projects", s.listProjects)
	r.Post("/projects", s.createProject)
	r.Route("/projects/{project}", func(r chi.Router) {
		r.Get("/", s.getProject)
		r.Patch("/", s.updateProject)
		r.Delete("/", s.deleteProject)
		r.Get("/verification", s.getVerification)
		r.Post("/verification", s.verifyProject)
		r.Post("/collect", s.collectProject)
		r.Get("/discover", s.discoverProject)
		r.Get("/distributions", s.listDistributions)
		r.Post("/distributions", s.createDistribution)
		r.Patch("/distributions/{id}", s.updateDistribution)
		r.Delete("/distributions/{id}", s.deleteDistribution)
		r.Get("/overview", s.getOverview)
		r.Get("/series", s.getSeries)
		r.Get("/export", s.exportProject)
		r.Get("/breakdowns", s.getBreakdowns)
		r.Get("/propagation", s.getPropagation)
		r.Get("/coverage", s.getCoverage)
		r.Get("/milestones", s.getMilestones)
		r.Get("/adoption", s.getAdoption)
		r.Get("/activity", s.listProjectActivity)
		r.Get("/listings", s.getListings)
		r.Get("/listings/kit", s.getListingKit)
		r.Get("/reach", s.getReach)
		r.Put("/reach/items", s.putReachItem)
		r.Delete("/reach/items", s.deleteReachItem)
		r.Get("/findings", s.listFindings)
		r.Patch("/findings/{id}", s.updateFinding)
		r.Get("/events", s.listEvents)
		r.Post("/events", s.createAnnotation)
		r.Delete("/events/{id}", s.deleteAnnotation)
		s.telemetryRoutes(r)
	})
}

// project loads the {project} of the URL in the caller's workspace.
func (s *Server) project(w http.ResponseWriter, r *http.Request) (storage.Project, bool) {
	p, err := s.Store.GetProject(r.Context(), principalFrom(r.Context()).Scope, chi.URLParam(r, "project"))
	if err != nil {
		writeError(w, r, s.log, err)
		return storage.Project{}, false
	}
	return p, true
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(ps))
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.project(w, r); ok {
		writeJSON(w, http.StatusOK, p)
	}
}

type distributionInput struct {
	Registry       string   `json:"registry"`
	Identifier     string   `json:"identifier"`
	DiscoveredFrom string   `json:"discovered_from"`
	Confidence     *float32 `json:"confidence"`
	Enabled        *bool    `json:"enabled"`
}

// normalize validates a distribution input.
func (in distributionInput) normalize() (storage.Distribution, error) {
	if !connectors.IsSupported(in.Registry) || in.Registry == string(connectors.GitHub) {
		return storage.Distribution{}, badRequest("registry must be one of npm, pypi, crates, dockerhub, ghcr, go, homebrew, snapcraft, chocolatey, nuget, winget, scoop, mcp, githubmcp, smithery (the GitHub repository is added with the project)")
	}
	id, err := connectors.NormalizeIdentifier(connectors.Registry(in.Registry), in.Identifier)
	if err != nil {
		return storage.Distribution{}, badRequest(err.Error())
	}
	d := storage.Distribution{Registry: in.Registry, Identifier: id, DiscoveredFrom: truncateStr(in.DiscoveredFrom, 200), Enabled: true}
	if in.Confidence != nil {
		if *in.Confidence < 0 || *in.Confidence > 1 {
			return d, badRequest("confidence must be between 0 and 1")
		}
		d.Confidence = *in.Confidence
	}
	if in.Enabled != nil {
		d.Enabled = *in.Enabled
	}
	return d, nil
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	sc := principalFrom(r.Context()).Scope
	if err := sc.Require(role.Maintainer); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var in struct {
		RepoURL       string              `json:"repo_url"`
		Slug          string              `json:"slug"`
		Name          string              `json:"name"`
		Description   *string             `json:"description"`
		Distributions []distributionInput `json:"distributions"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	owner, name, err := github.ParseRepoURL(in.RepoURL)
	if err != nil {
		writeError(w, r, s.log, badRequest("repo_url must be a github.com repository URL"))
		return
	}
	var dists []storage.Distribution
	for _, di := range in.Distributions {
		if di.Registry == string(connectors.GitHub) {
			continue // always added with the project
		}
		d, err := di.normalize()
		if err != nil {
			writeError(w, r, s.log, err)
			return
		}
		dists = append(dists, d)
	}
	repo, err := s.Connectors.GitHub.GetRepo(r.Context(), owner+"/"+name)
	switch {
	case errors.Is(err, connectors.ErrNotFound):
		writeError(w, r, s.log, badRequest("repository not found on GitHub (private repositories are not supported)"))
		return
	case err != nil:
		writeError(w, r, s.log, upstream(err))
		return
	}
	slug := strings.ToLower(in.Slug)
	if slug == "" {
		slug = strings.ToLower(name)
	}
	if !slugRe.MatchString(slug) {
		writeError(w, r, s.log, badRequest("slug must be lowercase letters, digits, '.', '_' or '-' (at most 100)"))
		return
	}
	p := storage.Project{Slug: slug, Name: firstNonEmpty(strings.TrimSpace(in.Name), name), RepoURL: "https://github.com/" + owner + "/" + name,
		RepoOwner: owner, RepoName: name, Description: truncateStr(repo.Description, 1000)}
	if in.Description != nil {
		p.Description = truncateStr(*in.Description, 1000)
	}
	if p.VerificationToken, err = manifest.NewToken(); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out, err := s.Store.CreateProject(r.Context(), sc, p)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	for _, d := range dists {
		d.ProjectID = out.ID
		if _, err := s.Store.CreateDistribution(r.Context(), sc, d); err != nil && !errors.Is(err, storage.ErrConflict) {
			writeError(w, r, s.log, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var in struct {
		Name             *string `json:"name"`
		Description      *string `json:"description"`
		Visibility       *string `json:"visibility"`
		TelemetryEnabled *bool   `json:"telemetry_enabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if in.Visibility != nil && *in.Visibility != storage.VisibilityPublic && *in.Visibility != storage.VisibilityPrivate {
		writeError(w, r, s.log, badRequest("visibility must be private or public"))
		return
	}
	var telemetryID *string
	if in.TelemetryEnabled != nil && *in.TelemetryEnabled {
		if !s.Config.Public.Telemetry.Enabled {
			writeError(w, r, s.log, badRequest("telemetry is turned off on this liftoss instance (public.telemetry.enabled)"))
			return
		}
		// Kept if the project already has one.
		id := telemetry.NewID()
		telemetryID = &id
	}
	if in.Description != nil {
		d := truncateStr(*in.Description, 1000)
		in.Description = &d
	}
	out, err := s.Store.UpdateProject(r.Context(), principalFrom(r.Context()).Scope, p.ID,
		storage.ProjectPatch{Name: in.Name, Description: in.Description, Visibility: in.Visibility, TelemetryEnabled: in.TelemetryEnabled,
			TelemetryID: telemetryID})
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteProject(r.Context(), principalFrom(r.Context()).Scope, p.ID); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// verification is the Verification schema.
type verification struct {
	Verified   bool    `json:"verified"`
	VerifiedAt any     `json:"verified_at"`
	Method     *string `json:"method"`
	Token      string  `json:"token"`
	RepoFile   struct {
		Path    string `json:"path"`
		Snippet string `json:"snippet"`
	} `json:"repo_file"`
	DNSRecord struct {
		Name  string `json:"name"`
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"dns_record"`
}

func (s *Server) getVerification(w http.ResponseWriter, r *http.Request) {
	if err := principalFrom(r.Context()).Scope.Require(role.Owner); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	v := verification{Verified: p.Verified(), VerifiedAt: p.OwnershipVerifiedAt, Method: p.VerificationMethod, Token: p.VerificationToken}
	v.RepoFile.Path = manifest.FileName
	v.RepoFile.Snippet = manifest.Snippet(p.VerificationToken)
	v.DNSRecord.Name, v.DNSRecord.Type, v.DNSRecord.Value = manifest.DNSLabel, "TXT", manifest.VerificationPrefix+p.VerificationToken
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) verifyProject(w http.ResponseWriter, r *http.Request) {
	sc := principalFrom(r.Context()).Scope
	if err := sc.Require(role.Owner); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var in struct {
		Method string `json:"method"`
		Domain string `json:"domain"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	repo := p.RepoOwner + "/" + p.RepoName
	var res verify.Result
	var err error
	switch in.Method {
	case verify.MethodRepoFile:
		res, err = s.Verify.RepoFile(r.Context(), repo, p.VerificationToken)
	case verify.MethodDNSTXT:
		res, err = s.Verify.DNS(r.Context(), repo, in.Domain, p.VerificationToken)
	default:
		writeError(w, r, s.log, badRequest("method must be repo_file or dns_txt"))
		return
	}
	if err != nil {
		writeError(w, r, s.log, upstream(err))
		return
	}
	if res.Verified {
		if p, err = s.Store.MarkProjectVerified(r.Context(), sc, p.ID, in.Method, res.Domain); err != nil {
			writeError(w, r, s.log, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"verified": res.Verified, "message": res.Message, "project": p})
}

func (s *Server) collectProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if err := s.Store.RequestCollection(r.Context(), principalFrom(r.Context()).Scope, p.ID); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) discoverer() *discover.Discoverer { return &discover.Discoverer{Set: s.Connectors} }

func (s *Server) discoverRepo(w http.ResponseWriter, r *http.Request) {
	if err := principalFrom(r.Context()).Scope.Require(role.Maintainer); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var in struct {
		RepoURL string `json:"repo_url"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	s.runDiscovery(w, r, in.RepoURL, nil)
}

func (s *Server) discoverProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	ds, err := s.Store.ListDistributions(r.Context(), principalFrom(r.Context()).Scope, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	s.runDiscovery(w, r, p.RepoURL, ds)
}

func (s *Server) runDiscovery(w http.ResponseWriter, r *http.Request, repoURL string, existing []storage.Distribution) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.WriteTimeout-time5s)
	defer cancel()
	res, err := s.discoverer().Repo(ctx, repoURL)
	switch {
	case errors.Is(err, connectors.ErrInvalidIdentifier):
		writeError(w, r, s.log, badRequest("repo_url must be a github.com repository URL"))
		return
	case errors.Is(err, connectors.ErrNotFound):
		writeError(w, r, s.log, notFound("repository not found on GitHub (private repositories are not supported)"))
		return
	case err != nil:
		writeError(w, r, s.log, upstream(err))
		return
	}
	for i, c := range res.Candidates {
		for _, d := range existing {
			if d.Registry == c.Registry && strings.EqualFold(d.Identifier, c.Identifier) {
				res.Candidates[i].AlreadyAdded = true
			}
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) listDistributions(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	ds, err := s.Store.ListDistributions(r.Context(), principalFrom(r.Context()).Scope, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list(ds))
}

func (s *Server) createDistribution(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var in distributionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	d, err := in.normalize()
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	d.ProjectID = p.ID
	out, err := s.Store.CreateDistribution(r.Context(), principalFrom(r.Context()).Scope, d)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// distribution loads {id} and checks it belongs to {project}.
func (s *Server) distribution(w http.ResponseWriter, r *http.Request) (storage.Distribution, bool) {
	p, ok := s.project(w, r)
	if !ok {
		return storage.Distribution{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, s.log, notFound("no such distribution"))
		return storage.Distribution{}, false
	}
	d, err := s.Store.GetDistribution(r.Context(), principalFrom(r.Context()).Scope, id)
	if err == nil && d.ProjectID != p.ID {
		err = storage.ErrNotFound
	}
	if err != nil {
		writeError(w, r, s.log, err)
		return storage.Distribution{}, false
	}
	return d, true
}

func (s *Server) updateDistribution(w http.ResponseWriter, r *http.Request) {
	d, ok := s.distribution(w, r)
	if !ok {
		return
	}
	var in struct {
		Enabled      *bool          `json:"enabled"`
		CredentialID optionalString `json:"credential_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	patch := storage.DistributionPatch{Enabled: in.Enabled}
	if in.CredentialID.set {
		if in.CredentialID.value == nil {
			patch.ClearCredential = true
		} else {
			id, err := uuid.Parse(*in.CredentialID.value)
			if err != nil {
				writeError(w, r, s.log, badRequest("credential_id must be a UUID or null"))
				return
			}
			if err := s.checkCredentialFits(r, id, d.Registry); err != nil {
				writeError(w, r, s.log, err)
				return
			}
			patch.CredentialID = &id
		}
	}
	out, err := s.Store.UpdateDistribution(r.Context(), principalFrom(r.Context()).Scope, d.ID, patch)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteDistribution(w http.ResponseWriter, r *http.Request) {
	d, ok := s.distribution(w, r)
	if !ok {
		return
	}
	if d.Registry == string(connectors.GitHub) && d.DiscoveredFrom == "project" {
		writeError(w, r, s.log, badRequest("the project's GitHub repository cannot be removed; disable it instead"))
		return
	}
	if err := s.Store.DeleteDistribution(r.Context(), principalFrom(r.Context()).Scope, d.ID); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkCredentialFits verifies a credential exists in the workspace and is
// of the kind the distribution's registry uses (GitHub token on GitHub,
// Snapcraft login on Snapcraft).
func (s *Server) checkCredentialFits(r *http.Request, id uuid.UUID, registry string) error {
	cs, err := s.Store.ListCredentials(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.ID != id {
			continue
		}
		if want, ok := credentialRegistry[c.Kind]; !ok || string(want) != registry {
			return badRequest("a " + c.Kind + " credential cannot be attached to a " + registry + " distribution")
		}
		return nil
	}
	return notFound("no such credential")
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
