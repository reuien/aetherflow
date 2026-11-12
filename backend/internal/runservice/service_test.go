package runservice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestServiceExecutesAndReturnsRun(t *testing.T) {
	t.Parallel()

	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return successfulResult("node"), nil
	}), 10, 2)
	record, created, err := service.Submit(SubmitRequest{IdempotencyKey: "request-1", Definition: oneNodeDefinition()})
	if err != nil || !created {
		t.Fatalf("Submit() = %+v, %v, %v", record, created, err)
	}

	completed := waitForStatus(t, service, record.ID, workflowruntime.RunSuccess)
	if completed.Outputs["node"] != "done" || completed.Error != "" {
		t.Fatalf("completed record = %+v", completed)
	}
	if completed.Usage.InputTokens != 5 || completed.NodeUsage["node"].OutputTokens != 2 {
		t.Fatalf("completed usage = %+v, node usage = %+v", completed.Usage, completed.NodeUsage)
	}
}

func TestServiceDeduplicatesIdempotencyKey(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		close(started)
		<-release
		return successfulResult("node"), nil
	}), 10, 1)
	request := SubmitRequest{IdempotencyKey: "same", Definition: oneNodeDefinition()}
	first, created, err := service.Submit(request)
	if err != nil || !created {
		t.Fatalf("first Submit() error = %v, created = %v", err, created)
	}
	<-started
	second, created, err := service.Submit(request)
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("second Submit() = %+v, %v, %v", second, created, err)
	}
	close(release)
}

func TestServiceCancelsRun(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	service := newTestService(t, RunnerFunc(func(ctx context.Context, _ *dag.Graph, _ map[string]any) (scheduler.RunResult, error) {
		close(started)
		<-ctx.Done()
		return scheduler.RunResult{State: workflowruntime.Snapshot{Status: workflowruntime.RunCancelled}}, ctx.Err()
	}), 10, 1)
	record, _, err := service.Submit(SubmitRequest{IdempotencyKey: "cancel", Definition: oneNodeDefinition()})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	<-started
	if err := service.Cancel(record.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	waitForStatus(t, service, record.ID, workflowruntime.RunCancelled)
}

func TestServiceRejectsCapacityWhenAllRunsAreActive(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		<-release
		return successfulResult("node"), nil
	}), 1, 1)
	defer close(release)
	if _, _, err := service.Submit(SubmitRequest{IdempotencyKey: "first", Definition: oneNodeDefinition()}); err != nil {
		t.Fatalf("first Submit() error = %v", err)
	}
	if _, _, err := service.Submit(SubmitRequest{IdempotencyKey: "second", Definition: oneNodeDefinition()}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("second Submit() error = %v, want ErrCapacity", err)
	}
}

func newTestService(t *testing.T, runner Runner, maxRecords, maxConcurrent int) *Service {
	t.Helper()
	var nextID atomic.Int64
	service, err := New(context.Background(), runner, Config{
		MaxRecords: maxRecords, MaxConcurrent: maxConcurrent,
		IDGenerator: func() string { return fmt.Sprintf("run-%d", nextID.Add(1)) },
		Logger:      slog.New(slog.NewTextHandler(discardWriter{}, nil)),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(service.Close)
	return service
}

func oneNodeDefinition() workflow.Definition {
	return workflow.Definition{Name: "test", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM}}}
}

func successfulResult(nodeID string) scheduler.RunResult {
	return scheduler.RunResult{
		State: workflowruntime.Snapshot{Status: workflowruntime.RunSuccess, Nodes: map[string]workflowruntime.NodeSnapshot{
			nodeID: {Status: workflowruntime.NodeSuccess},
		}},
		Outputs:   map[string]any{nodeID: "done"},
		Usage:     executor.Usage{InputTokens: 5, OutputTokens: 2},
		NodeUsage: map[string]executor.Usage{nodeID: {InputTokens: 5, OutputTokens: 2}},
	}
}

func waitForStatus(t *testing.T, service *Service, runID string, status workflowruntime.RunStatus) Record {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		record, err := service.Get(runID)
		if err == nil && record.Status == status {
			return record
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("run %s did not reach %s", runID, status)
	return Record{}
}

type discardWriter struct{}

func (discardWriter) Write(content []byte) (int, error) { return len(content), nil }
