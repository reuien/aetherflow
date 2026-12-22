// Package api 提供 AetherFlow 的 HTTP 接口和统一错误响应。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/reuien/aetherflow/internal/credentials"
	"github.com/reuien/aetherflow/internal/runservice"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/safelog"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

type RunService interface {
	Submit(runservice.SubmitRequest) (runservice.Record, bool, error)
	Get(string) (runservice.Record, error)
	Checkpoints(string) ([]runservice.NodeCheckpoint, error)
	ResumePlan(string) (runservice.ResumePlan, error)
	PrepareResume(string) (runservice.ResumePreparation, error)
	Resume(string) (runservice.ResumePreparation, error)
	Cancel(string) error
}

type Config struct {
	Credentials     *credentials.Store
	Debugger        *scheduler.Scheduler
	Sessions        ConversationStore
	Catalog         *workflowcatalog.Service
	Readiness       func(context.Context) error
	MaxRequestBytes int64
	Logger          *slog.Logger
}

type Handler struct {
	debugger        *scheduler.Scheduler
	debugSlots      chan struct{}
	sessions        ConversationStore
	catalog         *workflowcatalog.Service
	readiness       func(context.Context) error
	service         RunService
	maxRequestBytes int64
	logger          *slog.Logger
	handler         http.Handler
}

type submitRequest struct {
	WorkflowID string          `json:"workflow_id,omitempty"`
	Version    int64           `json:"version,omitempty"`
	Workflow   json.RawMessage `json:"workflow"`
	Input      map[string]any  `json:"input"`
}

type submitResponse struct {
	Run     runservice.Record `json:"run"`
	Created bool              `json:"created"`
}

type diagnosticResponse struct {
	errorResponse
	Diagnostic *rt.Diagnostic `json:"diagnostic,omitempty"`
}

type errorResponse struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

const (
	errorCodeInvalidRequest      = "invalid_request"
	errorCodeRequestTooLarge     = "request_too_large"
	errorCodeInvalidWorkflow     = "invalid_workflow"
	errorCodeInvalidInput        = "invalid_input"
	errorCodeRunNotFound         = "run_not_found"
	errorCodeCapacityExceeded    = "capacity_exceeded"
	errorCodeIdempotencyRequired = "idempotency_key_required"
	errorCodeIdempotencyConflict = "idempotency_conflict"
	errorCodeRunTerminal         = "run_already_terminal"
	errorCodeServiceUnavailable  = "service_unavailable"
	errorCodeResumeManualReview  = "resume_manual_review"
	errorCodeResumeUnsafe        = "resume_unsafe"
	errorCodeResumeConflict      = "resume_conflict"
	errorCodeCorruptCheckpoint   = "corrupt_checkpoint"
)

const overviewPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="dark light">
  <link rel="icon" href="data:,">
  <title>AetherFlow API</title>
  <style>
    :root { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; color-scheme: dark; }
    body { margin: 0; background: #0b1020; color: #dbeafe; }
    main { width: min(760px, calc(100% - 40px)); margin: 10vh auto; }
    h1 { margin-bottom: 8px; font-size: clamp(32px, 6vw, 58px); letter-spacing: -0.06em; }
    .tagline { color: #93c5fd; line-height: 1.6; }
    .status { display: inline-block; margin: 24px 0; padding: 7px 11px; border: 1px solid #166534; border-radius: 999px; background: #052e16; color: #86efac; }
    section { margin-top: 32px; padding: 24px; border: 1px solid #1e3a5f; border-radius: 14px; background: #111827; }
    h2 { margin-top: 0; font-size: 15px; color: #bfdbfe; text-transform: uppercase; letter-spacing: .12em; }
    ul { margin: 0; padding: 0; list-style: none; }
    li { display: grid; grid-template-columns: 80px 1fr; gap: 14px; padding: 10px 0; border-bottom: 1px solid #1f2937; }
    li:last-child { border-bottom: 0; }
    code { color: #f8fafc; }
    .method { color: #67e8f9; font-weight: 700; }
    footer { margin-top: 24px; color: #64748b; font-size: 13px; }
  </style>
</head>
<body>
  <main>
    <h1>AetherFlow</h1>
    <p class="tagline">High-performance AI workflow orchestration engine written in Go.</p>
    <div class="status">● API online · V0.1</div>
    <section>
      <h2>Available endpoints</h2>
      <ul>
        <li><span class="method">GET</span><code>/healthz</code></li>
        <li><span class="method">GET / POST</span><code>/v1/workflows</code></li>
        <li><span class="method">GET / PUT / DELETE</span><code>/v1/workflows/{id}</code></li>
        <li><span class="method">POST</span><code>/v1/workflows/{id}/validate</code></li>
        <li><span class="method">GET</span><code>/v1/runs</code></li>
        <li><span class="method">POST</span><code>/v1/runs</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}/checkpoints</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}/resume-plan</code></li>
		<li><span class="method">POST</span><code>/v1/runs/{id}/resume</code></li>
        <li><span class="method">POST</span><code>/v1/runs/{id}/retry</code></li>
        <li><span class="method">DELETE</span><code>/v1/runs/{id}</code></li>
      </ul>
    </section>
    <footer>POST /v1/runs requires an Idempotency-Key header.</footer>
  </main>
</body>
</html>
`

func New(service RunService, config Config) (*Handler, error) {
	if service == nil {
		return nil, errors.New("api: run service is required")
	}
	if config.MaxRequestBytes <= 0 {
		return nil, errors.New("api: maximum request bytes must be positive")
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	handler := &Handler{debugger: config.Debugger, debugSlots: make(chan struct{}, 2), sessions: config.Sessions, catalog: config.Catalog, readiness: config.Readiness, service: service, maxRequestBytes: config.MaxRequestBytes, logger: config.Logger}
	mux := http.NewServeMux()
	registerCredentials(mux, config.Credentials, config.MaxRequestBytes)
	mux.HandleFunc("GET /{$}", handler.overview)
	mux.HandleFunc("GET /healthz", handler.health)
	mux.HandleFunc("GET /readyz", handler.ready)
	mux.HandleFunc("GET /v1/status", handler.status)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" /v1/sessions/chat/{id}", handler.conversation)
	}
	mux.HandleFunc("POST /v1/runs", handler.submit)
	mux.HandleFunc("GET /v1/runs", handler.listRuns)
	mux.HandleFunc("POST /v1/workflows/debug", handler.debugNode)
	mux.HandleFunc("POST /v1/workflows", handler.createWorkflow)
	mux.HandleFunc("GET /v1/workflows", handler.listWorkflows)
	mux.HandleFunc("GET /v1/workflows/{id}", handler.getWorkflow)
	mux.HandleFunc("PUT /v1/workflows/{id}", handler.updateWorkflow)
	mux.HandleFunc("DELETE /v1/workflows/{id}", handler.deleteWorkflow)
	mux.HandleFunc("POST /v1/workflows/{id}/validate", handler.validateWorkflow)
	mux.HandleFunc("POST /v1/workflows/{id}/publish", handler.publishWorkflow)
	mux.HandleFunc("GET /v1/workflows/{id}/versions", handler.listWorkflowVersions)
	mux.HandleFunc("GET /v1/workflows/{id}/versions/{version}", handler.getWorkflowVersion)
	mux.HandleFunc("POST /v1/workflows/{id}/versions/{version}/restore", handler.restoreWorkflowVersion)
	mux.HandleFunc("GET /v1/runs/{id}/checkpoints", handler.checkpoints)
	mux.HandleFunc("GET /v1/runs/{id}/resume-plan", handler.resumePlan)
	mux.HandleFunc("POST /v1/runs/{id}/retry", handler.retryNode)
	mux.HandleFunc("POST /v1/runs/{id}/resume", handler.resume)
	mux.HandleFunc("GET /v1/runs/{id}/events", handler.events)
	mux.HandleFunc("GET /v1/runs/{id}", handler.get)
	mux.HandleFunc("DELETE /v1/runs/{id}", handler.cancel)
	handler.handler = handler.accessLog(mux)
	return handler, nil
}

func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	secureHeaders(writer)
	handler.handler.ServeHTTP(writer, request)
}

func (handler *Handler) overview(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(writer, overviewPage)
}

func (handler *Handler) health(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
}

func (handler *Handler) submit(writer http.ResponseWriter, request *http.Request) {
	idempotencyKey := request.Header.Get("Idempotency-Key")
	if idempotencyKey == "" {
		handler.writeError(request, writer, http.StatusBadRequest, errorCodeIdempotencyRequired, runservice.ErrIdempotencyRequired)
		return
	}
	var payload submitRequest
	if err := decodeStrictJSON(writer, request, handler.maxRequestBytes, &payload); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			handler.writeDiagnosticError(request, writer, http.StatusRequestEntityTooLarge, errorCodeRequestTooLarge, errors.New("request body is too large"), err)
			return
		}
		handler.writeDiagnosticError(request, writer, http.StatusBadRequest, errorCodeInvalidRequest, errors.New("request body is invalid"), err)
		return
	}
	raw, source, ok := handler.resolveWorkflow(writer, request, payload)
	if !ok {
		return
	}
	definition, err := workflow.Parse(raw, workflow.FormatJSON)
	if err != nil {
		handler.writeDiagnosticError(request, writer, http.StatusBadRequest, errorCodeInvalidWorkflow, errors.New("workflow definition is invalid"), err)
		return
	}
	record, created, err := handler.service.Submit(runservice.SubmitRequest{
		IdempotencyKey: idempotencyKey, Definition: definition, Input: payload.Input, Source: source,
	})
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	writer.Header().Set("Location", "/v1/runs/"+record.ID)
	writeJSON(writer, status, submitResponse{Run: record, Created: created})
}

func (handler *Handler) get(writer http.ResponseWriter, request *http.Request) {
	record, err := handler.getRecord(request)
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, record)
}

func (handler *Handler) checkpoints(writer http.ResponseWriter, request *http.Request) {
	checkpoints, err := handler.readCheckpoints(request)
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"run_id": request.PathValue("id"), "checkpoints": checkpoints})
}

func (handler *Handler) resumePlan(writer http.ResponseWriter, request *http.Request) {
	plan, err := handler.readPlan(request)
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, plan)
}

func (handler *Handler) resume(writer http.ResponseWriter, request *http.Request) {
	// A synchronous resume can wait for quota longer than the default write deadline.
	_ = http.NewResponseController(writer).SetWriteDeadline(time.Now().Add(runservice.ResumeExecutionTimeout + 15*time.Second))
	preparation, err := handler.service.Resume(request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, preparation)
}

func (handler *Handler) cancel(writer http.ResponseWriter, request *http.Request) {
	runID := request.PathValue("id")
	if err := handler.service.Cancel(runID); err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"id": runID, "status": "cancellation_requested"})
}

func (handler *Handler) writeServiceError(request *http.Request, writer http.ResponseWriter, err error) {
	handler.logger.Error("http request failed", "method", request.Method, "path", routeName(request), "error_type", fmt.Sprintf("%T", err))
	switch {
	case errors.Is(err, runservice.ErrRunNotFound):
		handler.writeError(request, writer, http.StatusNotFound, errorCodeRunNotFound, errors.New("run not found"))
	case errors.Is(err, runservice.ErrCapacity):
		handler.writeError(request, writer, http.StatusTooManyRequests, errorCodeCapacityExceeded, errors.New("service capacity exceeded"))
	case errors.Is(err, runservice.ErrIdempotencyConflict):
		handler.writeError(request, writer, http.StatusConflict, errorCodeIdempotencyConflict, errors.New("idempotency key conflicts with an existing request"))
	case errors.Is(err, runservice.ErrRunTerminal):
		handler.writeError(request, writer, http.StatusConflict, errorCodeRunTerminal, errors.New("run is already terminal"))
	case errors.Is(err, runservice.ErrResumeManualReview):
		handler.writeError(request, writer, http.StatusConflict, errorCodeResumeManualReview, errors.New("resume requires manual review"))
	case errors.Is(err, runservice.ErrResumeUnsafe):
		handler.writeError(request, writer, http.StatusUnprocessableEntity, errorCodeResumeUnsafe, errors.New("resume safety requirements are not satisfied"))
	case errors.Is(err, runservice.ErrResumeConflict):
		handler.writeError(request, writer, http.StatusConflict, errorCodeResumeConflict, errors.New("another resume operation owns this run"))
	case errors.Is(err, runservice.ErrServiceClosed):
		handler.writeError(request, writer, http.StatusServiceUnavailable, errorCodeServiceUnavailable, errors.New("run service closed"))
	case errors.Is(err, runservice.ErrPersistence):
		handler.writeDiagnosticError(request, writer, http.StatusServiceUnavailable, errorCodeServiceUnavailable, errors.New("persistence service unavailable"), err)
	case errors.Is(err, runservice.ErrReconstructionUnavailable):
		handler.writeError(request, writer, http.StatusServiceUnavailable, errorCodeServiceUnavailable, errors.New("resume service unavailable"))
	case errors.Is(err, runservice.ErrCorruptCheckpoint):
		handler.writeError(request, writer, http.StatusInternalServerError, errorCodeCorruptCheckpoint, errors.New("durable run state is invalid"))
	case errors.Is(err, runservice.ErrIdempotencyRequired):
		handler.writeError(request, writer, http.StatusBadRequest, errorCodeIdempotencyRequired, errors.New("Idempotency-Key header is required"))
	case errors.Is(err, workflow.ErrInvalidInput):
		handler.writeDiagnosticError(request, writer, http.StatusBadRequest, errorCodeInvalidInput, errors.New("workflow input is invalid"), err)
	default:
		handler.writeDiagnosticError(request, writer, http.StatusBadRequest, errorCodeInvalidWorkflow, errors.New("workflow request is invalid"), err)
	}
}

func (handler *Handler) writeError(request *http.Request, writer http.ResponseWriter, status int, code string, publicMessage error) {
	handler.writeDiagnosticError(request, writer, status, code, publicMessage, publicMessage)
}

func (handler *Handler) writeDiagnosticError(request *http.Request, writer http.ResponseWriter, status int, code string, publicMessage, diagnostic error) {
	handler.logger.Error("http request failed", "method", request.Method, "path", routeName(request), "status", status, "code", code, "error_type", fmt.Sprintf("%T", diagnostic))
	var detail *rt.Diagnostic
	switch code {
	case errorCodeInvalidInput, errorCodeInvalidWorkflow:
		detail = scheduler.Diagnose(diagnostic, workflow.Node{}, "")
		if detail.Code != "DEPENDENCY" && detail.Code != "INPUT_BINDING" {
			detail = scheduler.Diagnose(workflow.ErrInvalidDefinition, workflow.Node{}, "")
		}
	case errorCodeCapacityExceeded:
		detail = &rt.Diagnostic{Code: "RATE_LIMIT", Stage: "admission", Message: "服务容量已满", Hint: "请稍后使用同一幂等键重试", Retryable: true}
	case errorCodeServiceUnavailable:
		if errors.Is(diagnostic, runservice.ErrPersistence) {
			detail = scheduler.Diagnose(scheduler.ErrCheckpoint, workflow.Node{}, "")
		}
	}
	writeJSON(writer, status, diagnosticResponse{errorResponse: errorResponse{Code: code, Error: safelog.PublicMessage(publicMessage.Error())}, Diagnostic: detail})
}

func (handler *Handler) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		statusWriter := &responseWriter{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(statusWriter, request)
		handler.logger.Info("http request",
			"method", request.Method,
			"path", routeName(request),
			"status", statusWriter.status,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

type responseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (writer *responseWriter) WriteHeader(status int) {
	if writer.wroteHeader {
		return
	}
	writer.wroteHeader = true
	writer.status = status
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *responseWriter) Write(content []byte) (int, error) {
	if !writer.wroteHeader {
		writer.WriteHeader(http.StatusOK)
	}
	return writer.ResponseWriter.Write(content)
}

func decodeStrictJSON(writer http.ResponseWriter, request *http.Request, maximum int64, target any) error {
	request.Body = http.MaxBytesReader(writer, request.Body, maximum)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("decode request: multiple JSON values are not allowed")
		}
		return fmt.Errorf("decode request: %w", err)
	}
	return nil
}

func writeError(writer http.ResponseWriter, status int, code string, err error) {
	writeJSON(writer, status, errorResponse{Code: code, Error: safelog.PublicMessage(err.Error())})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func routeName(r *http.Request) string {
	if r.Pattern == "" {
		return "unmatched"
	}
	_, path, _ := strings.Cut(r.Pattern, " ")
	return path
}

func (handler *Handler) getRecord(r *http.Request) (runservice.Record, error) {
	id := r.PathValue("id")
	if reader, ok := handler.service.(interface {
		GetContext(context.Context, string) (runservice.Record, error)
	}); ok {
		return reader.GetContext(r.Context(), id)
	}
	return handler.service.Get(id)
}

func (handler *Handler) readPlan(r *http.Request) (runservice.ResumePlan, error) {
	id := r.PathValue("id")
	if reader, ok := handler.service.(interface {
		ResumePlanContext(context.Context, string) (runservice.ResumePlan, error)
	}); ok {
		return reader.ResumePlanContext(r.Context(), id)
	}
	return handler.service.ResumePlan(id)
}

func (handler *Handler) readCheckpoints(r *http.Request) ([]runservice.NodeCheckpoint, error) {
	id := r.PathValue("id")
	if reader, ok := handler.service.(interface {
		CheckpointsContext(context.Context, string) ([]runservice.NodeCheckpoint, error)
	}); ok {
		return reader.CheckpointsContext(r.Context(), id)
	}
	return handler.service.Checkpoints(id)
}
