package api

import (
	"bytes"
	"context"
	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/runservice"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEventsTerminalSnapshotThroughAccessLog(t *testing.T) {
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{State: runtime.Snapshot{Status: runtime.RunSuccess}}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	submitted := performRequest(handler, http.MethodPost, "/v1/runs", `{"workflow":{"name":"events","nodes":[{"id":"a","type":"llm","prompt":"hi"}]}}`, "events")
	var response submitResponse
	decodeResponse(t, submitted, &response)
	waitForAPIStatus(t, handler, response.Run.ID, runtime.RunSuccess)
	recorder := performRequest(handler, http.MethodGet, "/v1/runs/"+response.Run.ID+"/events", "", "")
	if recorder.Code != 200 || !recorder.Flushed || !strings.Contains(recorder.Body.String(), "event: snapshot") || !strings.Contains(recorder.Body.String(), "event: run_terminal") {
		t.Fatalf("response=%d %s flushed=%v", recorder.Code, recorder.Body.String(), recorder.Flushed)
	}
	missing := performRequest(handler, http.MethodGet, "/v1/runs/missing/events", "", "")
	if missing.Code != 404 {
		t.Fatalf("missing=%d", missing.Code)
	}
}

type cancelOnFlush struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w cancelOnFlush) Flush() { w.ResponseRecorder.Flush(); w.cancel() }
func TestEventsDisconnectDoesNotCancelRun(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	service := newAPIService(t, runservice.RunnerFunc(func(ctx context.Context, _ *dag.Graph, _ map[string]any) (scheduler.RunResult, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return scheduler.RunResult{State: runtime.Snapshot{Status: runtime.RunCancelled}}, ctx.Err()
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	submitted := performRequest(handler, http.MethodPost, "/v1/runs", `{"workflow":{"name":"disconnect","nodes":[{"id":"a","type":"llm","prompt":"hi"}]}}`, "disconnect")
	var response submitResponse
	decodeResponse(t, submitted, &response)
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/v1/runs/"+response.Run.ID+"/events", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(cancelOnFlush{recorder, cancel}, request)
	select {
	case <-cancelled:
		t.Fatal("subscriber disconnected cancelled run")
	default:
	}
	if err := service.Cancel(response.Run.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("explicit cancel failed")
	}
}
