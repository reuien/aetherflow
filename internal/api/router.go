package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/reuien/aetherflow/internal/runservice"
	"github.com/reuien/aetherflow/internal/workflow"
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
	MaxRequestBytes int64
	Logger          *slog.Logger
}

type Handler struct {
	service         RunService
	maxRequestBytes int64
	logger          *slog.Logger
	handler         http.Handler
}

type submitRequest struct {
	Workflow json.RawMessage `json:"workflow"`
	Input    map[string]any  `json:"input"`
}

type submitResponse struct {
	Run     runservice.Record `json:"run"`
	Created bool              `json:"created"`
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
        <li><span class="method">POST</span><code>/v1/runs</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}/checkpoints</code></li>
		<li><span class="method">GET</span><code>/v1/runs/{id}/resume-plan</code></li>
		<li><span class="method">POST</span><code>/v1/runs/{id}/resume</code> <small>dry-run</small></li>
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
	handler := &Handler{service: service, maxRequestBytes: config.MaxRequestBytes, logger: config.Logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", handler.overview)
	mux.HandleFunc("GET /healthz", handler.health)
	mux.HandleFunc("POST /v1/runs", handler.submit)
	mux.HandleFunc("GET /v1/runs/{id}/checkpoints", handler.checkpoints)
	mux.HandleFunc("GET /v1/runs/{id}/resume-plan", handler.resumePlan)
	mux.HandleFunc("POST /v1/runs/{id}/resume", handler.resume)
	mux.HandleFunc("GET /v1/runs/{id}", handler.get)
	mux.HandleFunc("DELETE /v1/runs/{id}", handler.cancel)
	handler.handler = handler.accessLog(mux)
	return handler, nil
}

func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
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
		writeError(writer, http.StatusBadRequest, errorCodeIdempotencyRequired, runservice.ErrIdempotencyRequired)
		return
	}
	var payload submitRequest
	if err := decodeStrictJSON(writer, request, handler.maxRequestBytes, &payload); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(writer, http.StatusRequestEntityTooLarge, errorCodeRequestTooLarge, err)
			return
		}
		writeError(writer, http.StatusBadRequest, errorCodeInvalidRequest, err)
		return
	}
	definition, err := workflow.Parse(payload.Workflow, workflow.FormatJSON)
	if err != nil {
		writeError(writer, http.StatusBadRequest, errorCodeInvalidWorkflow, err)
		return
	}
	record, created, err := handler.service.Submit(runservice.SubmitRequest{
		IdempotencyKey: idempotencyKey, Definition: definition, Input: payload.Input,
	})
	if err != nil {
		handler.writeServiceError(writer, err)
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
	record, err := handler.service.Get(request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, record)
}

func (handler *Handler) checkpoints(writer http.ResponseWriter, request *http.Request) {
	checkpoints, err := handler.service.Checkpoints(request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"run_id": request.PathValue("id"), "checkpoints": checkpoints})
}

func (handler *Handler) resumePlan(writer http.ResponseWriter, request *http.Request) {
	plan, err := handler.service.ResumePlan(request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, plan)
}

func (handler *Handler) resume(writer http.ResponseWriter, request *http.Request) {
	preparation, err := handler.service.Resume(request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, preparation)
}

func (handler *Handler) cancel(writer http.ResponseWriter, request *http.Request) {
	runID := request.PathValue("id")
	if err := handler.service.Cancel(runID); err != nil {
		handler.writeServiceError(writer, err)
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"id": runID, "status": "cancellation_requested"})
}

func (handler *Handler) writeServiceError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, runservice.ErrRunNotFound):
		writeError(writer, http.StatusNotFound, errorCodeRunNotFound, err)
	case errors.Is(err, runservice.ErrCapacity):
		writeError(writer, http.StatusTooManyRequests, errorCodeCapacityExceeded, err)
	case errors.Is(err, runservice.ErrIdempotencyConflict):
		writeError(writer, http.StatusConflict, errorCodeIdempotencyConflict, err)
	case errors.Is(err, runservice.ErrRunTerminal):
		writeError(writer, http.StatusConflict, errorCodeRunTerminal, err)
	case errors.Is(err, runservice.ErrResumeManualReview):
		writeError(writer, http.StatusConflict, "resume_manual_review", err)
	case errors.Is(err, runservice.ErrResumeUnsafe):
		writeError(writer, http.StatusUnprocessableEntity, "resume_unsafe", err)
	case errors.Is(err, runservice.ErrResumeConflict):
		writeError(writer, http.StatusConflict, "resume_conflict", err)
	case errors.Is(err, runservice.ErrPersistence):
		writeError(writer, http.StatusServiceUnavailable, errorCodeServiceUnavailable, runservice.ErrPersistence)
	case errors.Is(err, runservice.ErrReconstructionUnavailable):
		writeError(writer, http.StatusServiceUnavailable, errorCodeServiceUnavailable, err)
	case errors.Is(err, runservice.ErrCorruptCheckpoint):
		writeError(writer, http.StatusInternalServerError, errorCodeServiceUnavailable, runservice.ErrCorruptCheckpoint)
	case errors.Is(err, runservice.ErrIdempotencyRequired):
		writeError(writer, http.StatusBadRequest, errorCodeIdempotencyRequired, err)
	case errors.Is(err, workflow.ErrInvalidInput):
		writeError(writer, http.StatusBadRequest, errorCodeInvalidInput, err)
	default:
		writeError(writer, http.StatusBadRequest, errorCodeInvalidWorkflow, err)
	}
}

func (handler *Handler) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		statusWriter := &responseWriter{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(statusWriter, request)
		handler.logger.Info("http request",
			"method", request.Method,
			"path", request.URL.Path,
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
	writeJSON(writer, status, errorResponse{Code: code, Error: err.Error()})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}
