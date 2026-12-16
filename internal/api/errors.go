// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/authn"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func badRequest(msg string) error {
	return &apiError{Status: http.StatusBadRequest, Code: "invalid_request", Message: msg}
}

func notFound(msg string) error {
	return &apiError{Status: http.StatusNotFound, Code: "not_found", Message: msg}
}

func forbidden(msg string) error {
	return &apiError{Status: http.StatusForbidden, Code: "forbidden", Message: msg}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSONCacheable(w, status, v)
}

// writeJSONCacheable leaves Cache-Control to the caller (public metadata).
func writeJSONCacheable(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError maps errors to responses. Internal errors are logged with the
// request ID and answered generically: error strings may contain details
// (SQL, URLs) that do not belong in a response.
func writeError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, authn.ErrUnauthenticated):
		ae = &apiError{http.StatusUnauthorized, "unauthenticated", "invalid or missing credentials"}
	case errors.Is(err, authn.ErrInsufficientScope):
		ae = &apiError{http.StatusForbidden, "insufficient_scope", "the access token lacks a required scope"}
	case errors.Is(err, authn.ErrKeyScope):
		ae = &apiError{http.StatusForbidden, "insufficient_scope", "the API key lacks the scope this operation needs"}
	case errors.Is(err, authn.ErrNoWorkspaceAccess):
		ae = &apiError{http.StatusForbidden, "no_workspace_access", "no access to the requested workspace"}
	case errors.Is(err, authn.ErrWorkspaceRequired):
		ae = &apiError{http.StatusBadRequest, "workspace_required", "you belong to several workspaces: set X-Liftoss-Workspace"}
	case errors.Is(err, authn.ErrWorkspaceInactive):
		ae = &apiError{http.StatusForbidden, "workspace_suspended", "the workspace is suspended"}
	case errors.Is(err, authn.ErrProviderUnavailable):
		ae = &apiError{http.StatusServiceUnavailable, "provider_unavailable", "the identity provider is unavailable"}
	case errors.Is(err, storage.ErrNotFound):
		ae = &apiError{http.StatusNotFound, "not_found", "not found"}
	case errors.Is(err, storage.ErrForbidden):
		ae = &apiError{http.StatusForbidden, "forbidden", "your role does not allow this"}
	case errors.Is(err, storage.ErrInvitationInvalid):
		ae = &apiError{http.StatusGone, "invitation_invalid", "this invitation is invalid, expired or already used"}
	case errors.Is(err, storage.ErrConflict):
		ae = &apiError{http.StatusConflict, "conflict", "already exists"}
	case errors.Is(err, errUpstream):
		log.WarnContext(r.Context(), "upstream request failed", "error", err, "request_id", requestID(r.Context()))
		ae = &apiError{http.StatusBadGateway, "upstream_unavailable", "GitHub or a registry did not answer; try again later"}
	case errors.Is(err, storage.ErrInvalid):
		ae = &apiError{http.StatusBadRequest, "invalid_request", "invalid value for " + invalidField(err)}
	default:
		log.ErrorContext(r.Context(), "request failed", "error", err, "request_id", requestID(r.Context()))
		ae = &apiError{http.StatusInternalServerError, "internal", "internal error (request " + requestID(r.Context()) + ")"}
	}
	if ae.Status == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	}
	writeJSON(w, ae.Status, ae)
}

// invalidField names the field of a failed check constraint
// ("storage: invalid value: credentials_kind_check" -> "kind"). Constraint
// names follow Postgres' <table>_<column>_check default.
func invalidField(err error) string {
	_, constraint, ok := strings.Cut(err.Error(), "storage: invalid value: ")
	if !ok {
		return "a field"
	}
	constraint = strings.TrimSuffix(constraint, "_check")
	for _, table := range []string{"credentials_", "notification_channels_", "distributions_", "projects_", "events_", "workspaces_", "api_keys_"} {
		if f, ok := strings.CutPrefix(constraint, table); ok {
			return f
		}
	}
	return "a field"
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}
