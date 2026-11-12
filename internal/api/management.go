package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/reuien/aetherflow/internal/pagination"
	"github.com/reuien/aetherflow/internal/runservice"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

func (handler *Handler) listRuns(writer http.ResponseWriter, request *http.Request) {
	limit, cursor, query, err := listParameters(request, "status", "workflow")
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	service, ok := handler.service.(interface {
		ListRuns(context.Context, runservice.RunListRequest) (runservice.RunPage, error)
	})
	if !ok {
		handler.managementError(writer, request, workflowcatalog.ErrPersistence)
		return
	}
	page, err := service.ListRuns(request.Context(), runservice.RunListRequest{
		Limit: limit, Cursor: cursor, Status: rt.RunStatus(query.Get("status")), Workflow: query.Get("workflow"),
	})
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, page)
}

func (handler *Handler) createWorkflow(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	key := request.Header.Get("Idempotency-Key")
	if key == "" {
		handler.writeError(request, writer, 400, errorCodeIdempotencyRequired, runservice.ErrIdempotencyRequired)
		return
	}
	input, ok := handler.draftInput(writer, request)
	if !ok {
		return
	}
	draft, created, err := handler.catalog.Create(request.Context(), input, key)
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writer.Header().Set("Location", "/v1/workflows/"+draft.ID)
	draftResponse(writer, status, draft)
}

func (handler *Handler) listWorkflows(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	limit, cursor, _, err := listParameters(request)
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	page, err := handler.catalog.List(request.Context(), limit, cursor)
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, page)
}

func (handler *Handler) getWorkflow(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	draft, err := handler.catalog.Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	draftResponse(writer, http.StatusOK, draft)
}

func (handler *Handler) updateWorkflow(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	version, ok := handler.draftVersion(writer, request)
	if !ok {
		return
	}
	input, ok := handler.draftInput(writer, request)
	if !ok {
		return
	}
	draft, err := handler.catalog.Update(request.Context(), request.PathValue("id"), input, version)
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	draftResponse(writer, http.StatusOK, draft)
}

func (handler *Handler) deleteWorkflow(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	version, ok := handler.draftVersion(writer, request)
	if !ok {
		return
	}
	if err := handler.catalog.Delete(request.Context(), request.PathValue("id"), version); err != nil {
		handler.managementError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler *Handler) validateWorkflow(writer http.ResponseWriter, request *http.Request) {
	if !handler.catalogReady(writer, request) {
		return
	}
	report, err := handler.catalog.Validate(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.managementError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, report)
}

func (handler *Handler) catalogReady(writer http.ResponseWriter, request *http.Request) bool {
	if handler.catalog != nil {
		return true
	}
	handler.managementError(writer, request, workflowcatalog.ErrPersistence)
	return false
}

func (handler *Handler) draftInput(writer http.ResponseWriter, request *http.Request) (workflowcatalog.Input, bool) {
	var input workflowcatalog.Input
	if err := decodeStrictJSON(writer, request, handler.maxRequestBytes, &input); err != nil {
		var maximum *http.MaxBytesError
		if errors.As(err, &maximum) {
			handler.writeDiagnosticError(request, writer, 413, errorCodeRequestTooLarge, errors.New("request body is too large"), err)
		} else {
			handler.writeDiagnosticError(request, writer, 400, errorCodeInvalidRequest, errors.New("request body is invalid"), err)
		}
		return input, false
	}
	return input, true
}

func (handler *Handler) draftVersion(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	values := request.Header.Values("If-Match")
	if len(values) == 0 || strings.TrimSpace(request.Header.Get("If-Match")) == "" {
		handler.writeError(request, writer, http.StatusPreconditionRequired, "version_required", errors.New("If-Match is required"))
		return 0, false
	}
	value := strings.TrimSpace(values[0])
	if len(values) != 1 || len(value) < 3 || value[0] != '"' || value[len(value)-1] != '"' {
		handler.writeError(request, writer, 400, "invalid_version", errors.New("If-Match must contain one quoted positive version"))
		return 0, false
	}
	number := value[1 : len(value)-1]
	version, err := strconv.ParseInt(number, 10, 64)
	if err != nil || version <= 0 || strconv.FormatInt(version, 10) != number {
		handler.writeError(request, writer, 400, "invalid_version", errors.New("If-Match must contain one quoted positive version"))
		return 0, false
	}
	return version, true
}

func draftResponse(writer http.ResponseWriter, status int, draft workflowcatalog.Draft) {
	writer.Header().Set("ETag", strconv.Quote(strconv.FormatInt(draft.Version, 10)))
	writeJSON(writer, status, draft)
}

func listParameters(request *http.Request, extra ...string) (int, string, url.Values, error) {
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		return 0, "", nil, pagination.ErrInvalid
	}
	allowed := map[string]bool{"limit": true, "cursor": true}
	for _, key := range extra {
		allowed[key] = true
	}
	for key, values := range query {
		if !allowed[key] || len(values) != 1 {
			return 0, "", nil, pagination.ErrInvalid
		}
	}
	limit := 0
	if value, exists := query["limit"]; exists {
		limit, err = strconv.Atoi(value[0])
		if err != nil || limit < 1 || limit > 100 {
			return 0, "", nil, pagination.ErrInvalid
		}
	}
	return limit, query.Get("cursor"), query, nil
}

func (handler *Handler) managementError(writer http.ResponseWriter, request *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "internal_error", "management operation failed"
	switch {
	case errors.Is(err, pagination.ErrInvalid):
		status, code, message = 400, "invalid_query", "pagination or filter is invalid"
	case errors.Is(err, workflowcatalog.ErrInvalid):
		status, code, message = 400, "invalid_workflow_draft", "workflow draft is invalid"
	case errors.Is(err, workflowcatalog.ErrNotFound):
		status, code, message = 404, "workflow_not_found", "workflow draft not found"
	case errors.Is(err, workflowcatalog.ErrConflict):
		status, code, message = 412, "workflow_version_conflict", "workflow draft version changed"
	case errors.Is(err, workflowcatalog.ErrIdempotencyConflict):
		status, code, message = 409, errorCodeIdempotencyConflict, "idempotency key conflicts with an existing draft"
	case errors.Is(err, workflowcatalog.ErrCapacity):
		status, code, message = 429, errorCodeCapacityExceeded, "workflow draft capacity reached"
	case errors.Is(err, workflowcatalog.ErrPersistence), errors.Is(err, runservice.ErrPersistence), errors.Is(err, runservice.ErrReconstructionUnavailable):
		status, code, message = 503, errorCodeServiceUnavailable, "management storage unavailable"
	}
	handler.writeDiagnosticError(request, writer, status, code, errors.New(message), err)
}
