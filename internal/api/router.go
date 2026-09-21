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
	Error string `json:"error"`
}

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
	mux.HandleFunc("GET /healthz", handler.health)
	mux.HandleFunc("POST /v1/runs", handler.submit)
	mux.HandleFunc("GET /v1/runs/{id}", handler.get)
	mux.HandleFunc("DELETE /v1/runs/{id}", handler.cancel)
	handler.handler = handler.accessLog(mux)
	return handler, nil
}

func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.handler.ServeHTTP(writer, request)
}

func (handler *Handler) health(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
}

func (handler *Handler) submit(writer http.ResponseWriter, request *http.Request) {
	idempotencyKey := request.Header.Get("Idempotency-Key")
	if idempotencyKey == "" {
		writeError(writer, http.StatusBadRequest, runservice.ErrIdempotencyRequired)
		return
	}
	var payload submitRequest
	if err := decodeStrictJSON(writer, request, handler.maxRequestBytes, &payload); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(writer, http.StatusRequestEntityTooLarge, err)
			return
		}
		writeError(writer, http.StatusBadRequest, err)
		return
	}
	definition, err := workflow.Parse(payload.Workflow, workflow.FormatJSON)
	if err != nil {
		writeError(writer, http.StatusBadRequest, err)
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
		writeError(writer, http.StatusNotFound, err)
	case errors.Is(err, runservice.ErrCapacity):
		writeError(writer, http.StatusTooManyRequests, err)
	case errors.Is(err, runservice.ErrIdempotencyConflict), errors.Is(err, runservice.ErrRunTerminal):
		writeError(writer, http.StatusConflict, err)
	case errors.Is(err, runservice.ErrIdempotencyRequired):
		writeError(writer, http.StatusBadRequest, err)
	default:
		writeError(writer, http.StatusBadRequest, err)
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

func writeError(writer http.ResponseWriter, status int, err error) {
	writeJSON(writer, status, errorResponse{Error: err.Error()})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}
