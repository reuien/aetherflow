package api

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/runservice"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
)

func TestSSEHeartbeatSurvivesIdleWriteDeadlineOnRealConnection(t *testing.T) {
	service := newAPIService(t, runservice.RunnerFunc(func(ctx context.Context, _ *dag.Graph, _ map[string]any) (scheduler.RunResult, error) {
		<-ctx.Done()
		return scheduler.RunResult{State: runtime.Snapshot{Status: runtime.RunCancelled}}, ctx.Err()
	}))
	handler := newTestHandler(t, service, &bytes.Buffer{})
	submitted := performRequest(handler, http.MethodPost, "/v1/runs", `{"workflow":{"name":"network","nodes":[{"id":"a","type":"llm","prompt":"hi"}]}}`, "network")
	var response submitResponse
	decodeResponse(t, submitted, &response)
	server := httptest.NewUnstartedServer(handler)
	server.Config.WriteTimeout = 15 * time.Second
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/runs/"+response.Run.ID+"/events", nil)
	stream, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal("missing SSE content type")
	}
	reader := bufio.NewReader(stream.Body)
	seenSnapshot := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("heartbeat stream failed: %v", err)
		}
		if strings.HasPrefix(line, "event: snapshot") {
			seenSnapshot = true
		}
		if strings.HasPrefix(line, "event: heartbeat") {
			if !seenSnapshot {
				t.Fatal("missing initial snapshot")
			}
			break
		}
	}
	cancel()
	service.Close()
}
