// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/notify"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func (s *Server) notificationRoutes(r chi.Router) {
	r.Get("/notification-channels", s.listChannels)
	r.Post("/notification-channels", s.createChannel)
	r.Patch("/notification-channels/{id}", s.updateChannel)
	r.Delete("/notification-channels/{id}", s.deleteChannel)
	r.Post("/notification-channels/{id}/test", s.testChannel)
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	chs, err := s.Store.ListChannels(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if chs == nil {
		chs = []storage.Channel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": chs, "allowed_hosts": s.Config.Notifications.AllowedHosts, "events": notify.Events(), "kinds": notify.Kinds(),
		"email_enabled": s.Config.Notifications.SMTP.Host != "",
	})
}

// normalizeEvents validates the subscribed events (at least one, no
// duplicates, and the automation events only on a generic webhook).
func normalizeEvents(kind string, in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, badRequest("events must name at least one of " + strings.Join(notify.Events(), ", "))
	}
	var out []string
	for _, e := range in {
		if !slices.Contains(notify.Events(), e) {
			return nil, badRequest("unknown event " + e + ": use " + strings.Join(notify.Events(), ", "))
		}
		if notify.WebhookOnly(e) && kind != notify.KindWebhook {
			return nil, badRequest(e + " can only be sent to a generic webhook")
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	if err := p.Scope.Require(role.Owner); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var in struct {
		Kind     string   `json:"kind"`
		Name     string   `json:"name"`
		URL      string   `json:"url"`
		Secret   string   `json:"secret"`
		Room     string   `json:"room"`
		To       string   `json:"to"`
		Events   []string `json:"events"`
		Projects []string `json:"projects"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, r, s.log, badRequest("name is required (at most 200 characters)"))
		return
	}
	events, err := normalizeEvents(in.Kind, in.Events)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	projects, err := s.projectIDs(r, in.Projects)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	target := notify.Target{URL: strings.TrimSpace(in.URL), Secret: in.Secret, Room: strings.TrimSpace(in.Room), To: strings.TrimSpace(in.To)}
	host, err := notify.ValidateTarget(in.Kind, target, s.Config.Notifications)
	if err != nil {
		writeError(w, r, s.log, badRequest(err.Error()))
		return
	}
	plain, err := json.Marshal(target) //nolint:gosec // the target is sealed right below, never returned
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	sealed, err := s.Sealer.Seal(r.Context(), plain, notify.AAD(p.Workspace.ID))
	in.URL, in.Secret, in.To = "", "", ""
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out, err := s.Store.CreateChannel(r.Context(), p.Scope, storage.Channel{Kind: in.Kind, Name: in.Name, Host: host, Events: events, ProjectIDs: projects},
		storage.Sealed{KeyID: sealed.KeyID, WrappedKey: sealed.WrappedKey, Ciphertext: sealed.Ciphertext})
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// projectIDs resolves project slugs of the workspace (empty: every project).
func (s *Server) projectIDs(r *http.Request, slugs []string) ([]uuid.UUID, error) {
	ids := []uuid.UUID{}
	if len(slugs) == 0 {
		return ids, nil
	}
	ps, err := s.Store.ListProjects(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		i := slices.IndexFunc(ps, func(p storage.Project) bool { return p.Slug == slug })
		if i < 0 {
			return nil, badRequest("unknown project " + slug)
		}
		if !slices.Contains(ids, ps[i].ID) {
			ids = append(ids, ps[i].ID)
		}
	}
	return ids, nil
}

func channelID(w http.ResponseWriter, r *http.Request, s *Server) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, s.log, notFound("no such notification channel"))
		return uuid.Nil, false
	}
	return id, true
}

// channelKind finds the kind of a channel of the caller's workspace.
func (s *Server) channelKind(r *http.Request, id uuid.UUID) (string, error) {
	chs, err := s.Store.ListChannels(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		return "", err
	}
	for _, c := range chs {
		if c.ID == id {
			return c.Kind, nil
		}
	}
	return "", notFound("no such notification channel")
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := channelID(w, r, s)
	if !ok {
		return
	}
	var in struct {
		Enabled  *bool     `json:"enabled"`
		Events   []string  `json:"events"`
		Projects *[]string `json:"projects"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var events []string
	if in.Events != nil {
		kind, err := s.channelKind(r, id)
		if err != nil {
			writeError(w, r, s.log, err)
			return
		}
		if events, err = normalizeEvents(kind, in.Events); err != nil {
			writeError(w, r, s.log, err)
			return
		}
	}
	patch := storage.ChannelPatch{Enabled: in.Enabled, Events: events}
	if in.Projects != nil {
		ids, err := s.projectIDs(r, *in.Projects)
		if err != nil {
			writeError(w, r, s.log, err)
			return
		}
		patch.ProjectIDs = &ids
	}
	out, err := s.Store.UpdateChannel(r.Context(), principalFrom(r.Context()).Scope, id, patch)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := channelID(w, r, s)
	if !ok {
		return
	}
	if err := s.Store.DeleteChannel(r.Context(), principalFrom(r.Context()).Scope, id); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testChannel queues a test message: only the worker decrypts a channel's
// target. The outcome shows as the channel's last status.
func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := channelID(w, r, s)
	if !ok {
		return
	}
	sc := principalFrom(r.Context()).Scope
	chs, err := s.Store.ListChannels(r.Context(), sc) // owners only
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if !slices.ContainsFunc(chs, func(c storage.Channel) bool { return c.ID == id }) {
		writeError(w, r, s.log, notFound("no such notification channel"))
		return
	}
	if _, err := s.Store.Enqueue(r.Context(), sc, storage.JobNotifyTest, map[string]any{"channel_id": id}, "notify_test:"+id.String(), time.Now(), 2); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// listProjectActivity lists the milestones and alerts that were announced.
func (s *Server) listProjectActivity(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	evs, err := s.Store.ListProjectEvents(r.Context(), principalFrom(r.Context()).Scope, p.ID, 50)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": evs})
}
