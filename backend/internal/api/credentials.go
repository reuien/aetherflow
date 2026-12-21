package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/reuien/aetherflow/internal/credentials"
)

func registerCredentials(mux *http.ServeMux, store *credentials.Store, maxBytes int64) {
	if store == nil {
		return
	}
	manage := func(w http.ResponseWriter, r *http.Request) {
		caller, ok := Caller(r.Context())
		if !ok || caller.PrincipalID == "" || caller.WorkspaceID != store.Workspace() {
			writeError(w, 403, "forbidden", errors.New("workspace access required"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		id := r.PathValue("id")
		status := http.StatusOK
		var result any
		var err error
		decode := func(dst any) bool {
			if decodeStrictJSON(w, r, min(maxBytes, 16384), dst) != nil {
				writeError(w, 400, "invalid_request", errors.New("invalid credential payload"))
				return false
			}
			return true
		}
		switch r.Method {
		case http.MethodPost:
			var in struct{ Name, Type, Endpoint, Secret string }
			if !decode(&in) {
				return
			}
			result, err = store.Create(ctx, in.Name, in.Type, in.Endpoint, in.Secret)
			status = http.StatusCreated
		case http.MethodGet, http.MethodHead:
			if id == "" {
				result, err = store.List(ctx)
			} else {
				result, err = store.Get(ctx, id)
			}
		case http.MethodPatch:
			var in struct{ Name, Secret *string }
			if !decode(&in) {
				return
			}
			result, err = store.Update(ctx, id, in.Name, in.Secret)
		case http.MethodDelete:
			err = store.Delete(ctx, id)
			if err == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		switch err {
		case nil:
			writeJSON(w, status, result)
		case credentials.ErrInvalid:
			writeError(w, 400, "invalid_credential", err)
		case credentials.ErrMissing:
			writeError(w, 404, "credential_not_found", err)
		case credentials.ErrConflict:
			writeError(w, 409, "credential_conflict", err)
		default:
			writeError(w, 503, "credential_unavailable", credentials.ErrUnavailable)
		}
	}
	for _, pattern := range []string{"GET /v1/credentials", "POST /v1/credentials", "GET /v1/credentials/{id}", "PATCH /v1/credentials/{id}", "DELETE /v1/credentials/{id}"} {
		mux.HandleFunc(pattern, manage)
	}
}
