package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/runservice"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
)

func TestRunAPI_SubmitGetAndIdempotency(t *testing.T) {
	t.Parallel()

	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{State: workflowruntime.Snapshot{Status: workflowruntime.RunSuccess}, Outputs: map[string]any{"answer": "done"}}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	body := `{"workflow":{"name":"api-test","input":{"prompt":"string"},"nodes":[{"id":"answer","type":"llm"}]},"input":{"prompt":"hello"}}`

	first := performRequest(handler, http.MethodPost, "/v1/runs", body, "same-key")
	if first.Code != http.StatusAccepted {
		t.Fatalf("POST status = %d body=%s", first.Code, first.Body.String())
	}
	var submitted submitResponse
	decodeResponse(t, first, &submitted)

	second := performRequest(handler, http.MethodPost, "/v1/runs", body, "same-key")
	if second.Code != http.StatusOK {
		t.Fatalf("duplicate POST status = %d body=%s", second.Code, second.Body.String())
	}
	var duplicate submitResponse
	decodeResponse(t, second, &duplicate)
	if duplicate.Run.ID != submitted.Run.ID || duplicate.Created {
		t.Fatalf("duplicate response = %+v, first = %+v", duplicate, submitted)
	}

	waitForAPIStatus(t, handler, submitted.Run.ID, workflowruntime.RunSuccess)
}

func TestRunAPI_RequiresIdempotencyKey(t *testing.T) {
	t.Parallel()
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	response := performRequest(handler, http.MethodPost, "/v1/runs", `{"workflow":{}}`, "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	var responseError errorResponse
	decodeResponse(t, response, &responseError)
	if responseError.Code != errorCodeIdempotencyRequired {
		t.Fatalf("error code = %q", responseError.Code)
	}
}

func TestRunAPI_ReturnsServiceUnavailableForPersistenceFailure(t *testing.T) {
	t.Parallel()
	handler := newErrorTestHandler(t, runservice.ErrPersistence)
	response := performRequest(handler, http.MethodGet, "/v1/runs/unavailable", "", "")
	var responseError errorResponse
	decodeResponse(t, response, &responseError)
	if response.Code != http.StatusServiceUnavailable || responseError.Code != errorCodeServiceUnavailable {
		t.Fatalf("response = status %d, body %+v", response.Code, responseError)
	}
}

func TestRunAPI_HidesInternalServiceErrorAndLogsIt(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	handler, err := New(errorRunService{err: fmt.Errorf("%w: database password=secret: connection refused", runservice.ErrPersistence)}, Config{
		MaxRequestBytes: 1 << 20,
		Logger:          slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	response := performRequest(handler, http.MethodGet, "/v1/runs/secret-run", "", "")
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "password") {
		t.Fatalf("response leaked internal error: status=%d body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(logs.String(), "password=secret") || !strings.Contains(logs.String(), "error_type") {
		t.Fatalf("unsafe or missing diagnostic classification: %s", logs.String())
	}
}

func TestRunAPI_RejectsInvalidWorkflowInput(t *testing.T) {
	t.Parallel()
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	body := `{"workflow":{"name":"typed","input":{"query":"string"},"nodes":[{"id":"answer","type":"llm"}]},"input":{"query":42}}`
	response := performRequest(handler, http.MethodPost, "/v1/runs", body, "invalid-input")
	var responseError errorResponse
	decodeResponse(t, response, &responseError)
	if response.Code != http.StatusBadRequest || responseError.Code != errorCodeInvalidInput {
		t.Fatalf("response = status %d, body %+v", response.Code, responseError)
	}
}

func TestRunAPI_ReturnsStableErrorCodes(t *testing.T) {
	t.Parallel()
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})

	tests := []struct {
		name string
		path string
		body string
		code string
	}{
		{name: "malformed JSON", path: "/v1/runs", body: `{`, code: errorCodeInvalidRequest},
		{name: "invalid workflow", path: "/v1/runs", body: `{"workflow":{"name":"missing-nodes"}}`, code: errorCodeInvalidWorkflow},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := performRequest(handler, http.MethodPost, test.path, test.body, "error-code-key-"+test.name)
			var responseError errorResponse
			decodeResponse(t, response, &responseError)
			if response.Code != http.StatusBadRequest || responseError.Code != test.code || responseError.Error == "" {
				t.Fatalf("response = status %d, body %+v", response.Code, responseError)
			}
		})
	}
}

func TestRunAPI_CancelsRun(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	service := newAPIService(t, runservice.RunnerFunc(func(ctx context.Context, _ *dag.Graph, _ map[string]any) (scheduler.RunResult, error) {
		close(started)
		<-ctx.Done()
		return scheduler.RunResult{State: workflowruntime.Snapshot{Status: workflowruntime.RunCancelled}}, ctx.Err()
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	response := performRequest(handler, http.MethodPost, "/v1/runs", `{"workflow":{"name":"cancel","nodes":[{"id":"node","type":"llm"}]}}`, "cancel-key")
	var submitted submitResponse
	decodeResponse(t, response, &submitted)
	<-started

	cancelled := performRequest(handler, http.MethodDelete, "/v1/runs/"+submitted.Run.ID, "", "")
	if cancelled.Code != http.StatusAccepted {
		t.Fatalf("DELETE status = %d body=%s", cancelled.Code, cancelled.Body.String())
	}
	waitForAPIStatus(t, handler, submitted.Run.ID, workflowruntime.RunCancelled)
}

func TestRunAPI_EmitsJSONAccessLog(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &logs)
	response := performRequest(handler, http.MethodGet, "/healthz", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("health status = %d", response.Code)
	}
	line := strings.TrimSpace(logs.String())
	var entry map[string]any
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("access log is not JSON: %q: %v", line, err)
	}
	if entry["method"] != http.MethodGet || entry["path"] != "/healthz" {
		t.Fatalf("access log = %+v", entry)
	}
}

func TestRunAPI_ServesOverviewAtRoot(t *testing.T) {
	t.Parallel()
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})

	response := performRequest(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET / status = %d body=%s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", contentType)
	}
	for _, expected := range []string{"AetherFlow", "/healthz", "/v1/runs", "Idempotency-Key"} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("GET / body does not contain %q", expected)
		}
	}

	notFound := performRequest(handler, http.MethodGet, "/unknown", "", "")
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("GET /unknown status = %d, want 404", notFound.Code)
	}
}

func TestRuntimeReconstructionEndpoints(t *testing.T) {
	t.Parallel()
	service := reconstructionAPIService{
		checkpoints: []runservice.NodeCheckpoint{{RunID: "run-1", NodeID: "search", Status: workflowruntime.NodeSuccess, Version: 2}},
		plan: runservice.ResumePlan{
			RunID: "run-1", RunStatus: workflowruntime.RunFailed, ExecutionEnabled: false,
			Nodes: []runservice.ResumePlanNode{{NodeID: "search", Status: workflowruntime.NodeSuccess, Decision: runservice.ResumePreserve}},
		},
	}
	handler, err := New(service, Config{MaxRequestBytes: 1 << 20, Logger: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))})
	if err != nil {
		t.Fatal(err)
	}

	checkpoints := performRequest(handler, http.MethodGet, "/v1/runs/run-1/checkpoints", "", "")
	if checkpoints.Code != http.StatusOK || !strings.Contains(checkpoints.Body.String(), `"node_id":"search"`) {
		t.Fatalf("checkpoints response = %d %s", checkpoints.Code, checkpoints.Body.String())
	}
	plan := performRequest(handler, http.MethodGet, "/v1/runs/run-1/resume-plan", "", "")
	if plan.Code != http.StatusOK || !strings.Contains(plan.Body.String(), `"execution_enabled":false`) || !strings.Contains(plan.Body.String(), `"decision":"PRESERVE"`) {
		t.Fatalf("resume plan response = %d %s", plan.Code, plan.Body.String())
	}
	resume := performRequest(handler, http.MethodPost, "/v1/runs/run-1/resume", "", "")
	if resume.Code != http.StatusOK || !strings.Contains(resume.Body.String(), `"execution_enabled":false`) {
		t.Fatalf("resume response = %d %s", resume.Code, resume.Body.String())
	}
}

func newAPIService(t *testing.T, runner runservice.Runner) *runservice.Service {
	t.Helper()
	var sequence atomic.Int64
	service, err := runservice.New(context.Background(), runner, runservice.Config{
		MaxRecords: 10, MaxConcurrent: 2,
		IDGenerator: func() string { return "api-run-" + string(rune('0'+sequence.Add(1))) },
		Logger:      slog.New(slog.NewTextHandler(discardWriter{}, nil)),
	})
	if err != nil {
		t.Fatalf("runservice.New() error = %v", err)
	}
	t.Cleanup(service.Close)
	return service
}

func newTestHandler(t *testing.T, service *runservice.Service, logs *bytes.Buffer) http.Handler {
	t.Helper()
	handler, err := New(service, Config{MaxRequestBytes: 1 << 20, Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return handler
}

func newErrorTestHandler(t *testing.T, serviceError error) http.Handler {
	t.Helper()
	handler, err := New(errorRunService{err: serviceError}, Config{
		MaxRequestBytes: 1 << 20,
		Logger:          slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

type errorRunService struct{ err error }

func (service errorRunService) Submit(runservice.SubmitRequest) (runservice.Record, bool, error) {
	return runservice.Record{}, false, service.err
}

func (service errorRunService) Get(string) (runservice.Record, error) {
	return runservice.Record{}, service.err
}

func (service errorRunService) Checkpoints(string) ([]runservice.NodeCheckpoint, error) {
	return nil, service.err
}

func (service errorRunService) ResumePlan(string) (runservice.ResumePlan, error) {
	return runservice.ResumePlan{}, service.err
}
func (service errorRunService) PrepareResume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{}, service.err
}
func (service errorRunService) Resume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{}, service.err
}

func (service errorRunService) Cancel(string) error { return service.err }

type reconstructionAPIService struct {
	checkpoints []runservice.NodeCheckpoint
	plan        runservice.ResumePlan
}

func (reconstructionAPIService) Submit(runservice.SubmitRequest) (runservice.Record, bool, error) {
	return runservice.Record{}, false, nil
}
func (reconstructionAPIService) Get(string) (runservice.Record, error) {
	return runservice.Record{}, nil
}
func (service reconstructionAPIService) Checkpoints(string) ([]runservice.NodeCheckpoint, error) {
	return service.checkpoints, nil
}
func (service reconstructionAPIService) ResumePlan(string) (runservice.ResumePlan, error) {
	return service.plan, nil
}
func (service reconstructionAPIService) PrepareResume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{Plan: service.plan, ExecutionEnabled: false}, nil
}
func (service reconstructionAPIService) Resume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{Plan: service.plan, ExecutionEnabled: false}, nil
}
func (reconstructionAPIService) Cancel(string) error { return nil }

func performRequest(handler http.Handler, method, path, body, idempotencyKey string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response %q: %v", response.Body.String(), err)
	}
}

func waitForAPIStatus(t *testing.T, handler http.Handler, runID string, status workflowruntime.RunStatus) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		response := performRequest(handler, http.MethodGet, "/v1/runs/"+runID, "", "")
		var record runservice.Record
		decodeResponse(t, response, &record)
		if record.Status == status {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("run %s did not reach %s", runID, status)
}

type discardWriter struct{}

func (discardWriter) Write(content []byte) (int, error) { return len(content), nil }
