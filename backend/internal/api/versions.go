package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/reuien/aetherflow/internal/runservice"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

func (handler *Handler) versionAccess(w http.ResponseWriter, r *http.Request) bool {
	if !handler.catalogReady(w, r) {
		return false
	}
	caller, ok := Caller(r.Context())
	if !ok || caller.PrincipalID == "" || caller.WorkspaceID != handler.catalog.Workspace() {
		writeError(w, 403, "forbidden", errors.New("workspace access required"))
		return false
	}
	return true
}
func releaseNumber(r *http.Request) (int64, error) {
	raw := r.PathValue("version")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != raw {
		return 0, workflowcatalog.ErrInvalid
	}
	return n, nil
}
func (handler *Handler) publishWorkflow(w http.ResponseWriter, r *http.Request) {
	if !handler.versionAccess(w, r) {
		return
	}
	revision, ok := handler.draftVersion(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		writeError(w, 400, errorCodeIdempotencyRequired, errors.New("Idempotency-Key is required"))
		return
	}
	var in struct {
		Notes string `json:"notes"`
	}
	if decodeStrictJSON(w, r, handler.maxRequestBytes, &in) != nil {
		writeError(w, 400, errorCodeInvalidRequest, errors.New("invalid publication payload"))
		return
	}
	release, created, err := handler.catalog.Publish(r.Context(), r.PathValue("id"), revision, in.Notes, key)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.Header().Set("Location", "/v1/workflows/"+release.WorkflowID+"/versions/"+strconv.FormatInt(release.Version, 10))
	writeJSON(w, status, release)
}
func (handler *Handler) listWorkflowVersions(w http.ResponseWriter, r *http.Request) {
	if !handler.versionAccess(w, r) {
		return
	}
	limit, _, query, err := listParameters(r, "before")
	if err != nil || query.Get("cursor") != "" {
		handler.managementError(w, r, workflowcatalog.ErrInvalid)
		return
	}
	before := int64(0)
	if raw, exists := query["before"]; exists {
		before, err = strconv.ParseInt(raw[0], 10, 64)
		if err != nil || before < 1 {
			handler.managementError(w, r, workflowcatalog.ErrInvalid)
			return
		}
	}
	page, err := handler.catalog.ListReleases(r.Context(), r.PathValue("id"), before, limit)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	writeJSON(w, 200, page)
}
func (handler *Handler) getWorkflowVersion(w http.ResponseWriter, r *http.Request) {
	if !handler.versionAccess(w, r) {
		return
	}
	version, err := releaseNumber(r)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	release, err := handler.catalog.GetRelease(r.Context(), r.PathValue("id"), version)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	writeJSON(w, 200, release)
}
func (handler *Handler) restoreWorkflowVersion(w http.ResponseWriter, r *http.Request) {
	if !handler.versionAccess(w, r) {
		return
	}
	revision, ok := handler.draftVersion(w, r)
	if !ok {
		return
	}
	version, err := releaseNumber(r)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	draft, err := handler.catalog.Restore(r.Context(), r.PathValue("id"), version, revision)
	if err != nil {
		handler.managementError(w, r, err)
		return
	}
	draftResponse(w, 200, draft)
}

// Clients select a persisted source; they cannot attach a version label to arbitrary JSON.
func (handler *Handler) resolveWorkflow(w http.ResponseWriter, r *http.Request, in submitRequest) ([]byte, runservice.WorkflowSource, bool) {
	source := runservice.WorkflowSource{Mode: "draft"}
	if caller, ok := Caller(r.Context()); ok {
		source.WorkspaceID = caller.WorkspaceID
	}
	if in.WorkflowID == "" {
		if in.Version != 0 {
			handler.managementError(w, r, workflowcatalog.ErrInvalid)
			return nil, source, false
		}
		return in.Workflow, source, true
	}
	if !handler.versionAccess(w, r) {
		return nil, source, false
	}
	if len(in.Workflow) > 0 || in.Version < 0 {
		handler.managementError(w, r, workflowcatalog.ErrInvalid)
		return nil, source, false
	}
	source.WorkflowID = in.WorkflowID
	if in.Version > 0 {
		release, err := handler.catalog.GetRelease(r.Context(), in.WorkflowID, in.Version)
		if err != nil {
			handler.managementError(w, r, err)
			return nil, source, false
		}
		source.Mode = "published"
		source.Version = release.Version
		return release.Definition, source, true
	}
	draft, err := handler.catalog.Get(r.Context(), in.WorkflowID)
	if err != nil {
		handler.managementError(w, r, err)
		return nil, source, false
	}
	source.DraftVersion = draft.Version
	return draft.Definition, source, true
}
