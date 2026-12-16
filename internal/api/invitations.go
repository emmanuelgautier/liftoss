// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/authn"
	"github.com/emmanuelgautier/liftoss/internal/invitation"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// invitationView adds the derived status to an invitation.
type invitationView struct {
	storage.Invitation
	Status string `json:"status"`
}

func viewInvitation(i storage.Invitation) invitationView {
	return invitationView{Invitation: i, Status: i.Status(time.Now())}
}

func (s *Server) listInvitations(w http.ResponseWriter, r *http.Request) {
	is, err := s.Store.ListInvitations(r.Context(), principalFrom(r.Context()).Scope)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	out := make([]invitationView, 0, len(is))
	for _, i := range is {
		out = append(out, viewInvitation(i))
	}
	writeJSON(w, http.StatusOK, list(out))
}

// createInvitation stores an invitation and returns its link once. People
// create invitations, never API keys: an invitation can grant ownership.
func (s *Server) createInvitation(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var in struct {
		Role      string `json:"role"`
		EmailHint string `json:"email_hint"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	rl, err := role.Parse(in.Role)
	if err != nil || len(in.EmailHint) > 320 {
		writeError(w, r, s.log, badRequest("a valid role is required; email_hint is at most 320 characters"))
		return
	}
	if p.Identity.Method != authn.MethodOIDC {
		writeError(w, r, s.log, forbidden("invitations can only be created by a signed-in member"))
		return
	}
	tok, err := invitation.New()
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	inv, err := s.Store.CreateInvitation(r.Context(), p.Scope, rl, in.EmailHint, tok.Hash)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation": viewInvitation(inv),
		"token":      tok.Raw,
		"url":        strings.TrimRight(s.cfg.BaseURL, "/") + "/invite#" + tok.Raw,
	})
}

func (s *Server) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, s.log, notFound("no such invitation"))
		return
	}
	if err := s.Store.RevokeInvitation(r.Context(), principalFrom(r.Context()).Scope, id); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// acceptInvitation adds the signed-in identity to the invitation's
// workspace. The caller has no membership yet, so this runs behind
// authenticateSubject, not authenticate.
func (s *Server) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	id := identityFrom(r.Context())
	if id.Method != authn.MethodOIDC {
		writeError(w, r, s.log, forbidden("only a signed-in person can accept an invitation"))
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if !invitation.Looks(in.Token) {
		writeError(w, r, s.log, storage.ErrInvitationInvalid)
		return
	}
	// The per-identity limiter in authenticateSubject bounds guessing; the
	// token is 256 random bits anyway.
	out, err := s.Identity.AcceptInvitation(r.Context(), invitation.Hash(in.Token), id.Issuer, id.Subject, id.Name)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	s.verifier.ForgetMemberships(id)
	writeJSON(w, http.StatusOK, out)
}

// auditPage is one page of the audit log.
type auditPage struct {
	Items      []storage.AuditEntry `json:"items"`
	NextCursor any                  `json:"next_cursor"`
}

func (s *Server) listAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := storage.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action"), TargetID: q.Get("target")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, r, s.log, badRequest("limit must be a positive integer"))
			return
		}
		f.Limit = n
	}
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeError(w, r, s.log, badRequest("invalid cursor"))
			return
		}
		f.Before = n
	}
	if f.Limit <= 0 || f.Limit > storage.MaxAuditPage {
		f.Limit = 50
	}
	// Fetch one more to know whether another page exists.
	f.Limit++
	es, err := s.Store.ListAudit(r.Context(), principalFrom(r.Context()).Scope, f)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	var next any
	if len(es) >= f.Limit {
		es = es[:f.Limit-1]
		next = strconv.FormatInt(es[len(es)-1].ID, 10)
	}
	if es == nil {
		es = []storage.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, auditPage{Items: es, NextCursor: next})
}
