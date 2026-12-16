// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/emmanuelgautier/liftoss/internal/insights"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// reachTarget loads the project and the checklist item named key, after the
// role check, so a viewer is refused before learning whether a key exists.
func (s *Server) reachTarget(w http.ResponseWriter, r *http.Request, key string) (storage.Project, insights.ReachItem, bool) {
	sc := principalFrom(r.Context()).Scope
	if err := sc.Require(role.Maintainer); err != nil {
		writeError(w, r, s.log, err)
		return storage.Project{}, insights.ReachItem{}, false
	}
	p, ok := s.project(w, r)
	if !ok {
		return p, insights.ReachItem{}, false
	}
	reach, err := insights.ReachFor(r.Context(), s.Store, sc, p)
	if err != nil {
		writeError(w, r, s.log, err)
		return p, insights.ReachItem{}, false
	}
	for _, it := range reach.Items {
		if it.Key == key {
			return p, it, true
		}
	}
	writeError(w, r, s.log, notFound("no such checklist item"))
	return p, insights.ReachItem{}, false
}

// findingOfItem finds the finding behind a finding-backed checklist item.
func (s *Server) findingOfItem(r *http.Request, p storage.Project, key string) (storage.Finding, error) {
	fs, err := s.Store.ListFindings(r.Context(), principalFrom(r.Context()).Scope, p.ID, "lint", "")
	if err != nil {
		return storage.Finding{}, err
	}
	for _, f := range fs {
		if insights.FindingKey(f) == key {
			return f, nil
		}
	}
	return storage.Finding{}, storage.ErrNotFound
}

// putReachItem records that a checklist item is done by hand or not
// applicable. A finding keeps its own status (the check decides when it is
// done); an automatic item can only be declared not applicable.
func (s *Server) putReachItem(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key    string `json:"key"`
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, r, s.log, err)
		return
	}
	if in.Status != insights.ReachDone && in.Status != insights.ReachDismissed {
		writeError(w, r, s.log, badRequest("status must be done or dismissed"))
		return
	}
	p, it, ok := s.reachTarget(w, r, in.Key)
	if !ok {
		return
	}
	if it.SkippedInManifest() {
		writeError(w, r, s.log, badRequest("this item is skipped in .liftoss.yaml: change it there"))
		return
	}
	if it.Kind == insights.ReachAuto && in.Status == insights.ReachDone {
		writeError(w, r, s.log, badRequest("this item is checked automatically: fix it and it is marked done by itself"))
		return
	}
	sc := principalFrom(r.Context()).Scope
	var err error
	if it.Source == insights.SourceFinding {
		var f storage.Finding
		if f, err = s.findingOfItem(r, p, it.Key); err == nil {
			err = s.Store.SetFindingStatus(r.Context(), sc, p.ID, f.ID, "dismissed")
		}
	} else {
		err = s.Store.SetReachState(r.Context(), sc, p.ID, it.Key, in.Status, in.Note)
	}
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteReachItem reopens a dismissed or ticked item.
func (s *Server) deleteReachItem(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	p, it, ok := s.reachTarget(w, r, key)
	if !ok {
		return
	}
	if it.SkippedInManifest() {
		writeError(w, r, s.log, badRequest("this item is skipped in .liftoss.yaml: change it there"))
		return
	}
	sc := principalFrom(r.Context()).Scope
	var err error
	if it.Source == insights.SourceFinding {
		if it.Status != insights.ReachDismissed {
			writeError(w, r, s.log, notFound("nothing to reopen"))
			return
		}
		var f storage.Finding
		if f, err = s.findingOfItem(r, p, it.Key); err == nil {
			err = s.Store.SetFindingStatus(r.Context(), sc, p.ID, f.ID, "open")
		}
	} else {
		err = s.Store.ClearReachState(r.Context(), sc, p.ID, it.Key)
	}
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
