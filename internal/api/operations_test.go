package api

import (
	"bytes"
	"context"
	"errors"
	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/runservice"
	"github.com/reuien/aetherflow/internal/scheduler"
	"net/http"
	"testing"
)

func TestOperationalReadinessAndStatus(t *testing.T) {
	service := newAPIService(t, runservice.RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{}).(*Handler)
	if response := performRequest(handler, http.MethodGet, "/readyz", "", ""); response.Code != 200 {
		t.Fatalf("ready=%d", response.Code)
	}
	stats := performRequest(handler, http.MethodGet, "/v1/status", "", "")
	if stats.Code != 200 {
		t.Fatalf("status=%d", stats.Code)
	}
	var decoded runservice.OperationalStats
	decodeResponse(t, stats, &decoded)
	if decoded.MaxConcurrent <= 0 || decoded.MaxSubscribers != 128 {
		t.Fatalf("stats=%+v", decoded)
	}
	handler.readiness = func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("probe lacks deadline")
		}
		return errors.New("sensitive database address")
	}
	unavailable := performRequest(handler, http.MethodGet, "/readyz", "", "")
	if unavailable.Code != 503 || bytes.Contains(unavailable.Body.Bytes(), []byte("sensitive")) {
		t.Fatalf("response=%d %s", unavailable.Code, unavailable.Body.String())
	}
	if response := performRequest(handler, http.MethodGet, "/healthz", "", ""); response.Code != 200 {
		t.Fatalf("liveness=%d", response.Code)
	}
	service.Close()
	handler.readiness = nil
	if response := performRequest(handler, http.MethodGet, "/readyz", "", ""); response.Code != 503 {
		t.Fatalf("closed ready=%d", response.Code)
	}
}
