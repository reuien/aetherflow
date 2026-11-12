package scheduler

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestSchedulerEmitsAtomicSuccessCheckpoints(t *testing.T) {
	t.Parallel()
	sink := &recordingEventSink{}
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		return executor.Result{Output: "answer", Usage: executor.Usage{InputTokens: 7, OutputTokens: 3}}, nil
	})
	graph := mustCompile(t, workflow.Definition{Name: "checkpoint", Nodes: []workflow.Node{{ID: "answer", Type: workflow.NodeTypeLLM}}})

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).RunWithEvents(context.Background(), "run-1", graph, nil, sink)
	if err != nil || result.State.Status != workflowruntime.RunSuccess {
		t.Fatalf("RunWithEvents() = (%+v, %v)", result, err)
	}
	events := sink.Events()
	if len(events) != 2 || events[0].Type != workflowruntime.EventAttemptStarted || events[1].Type != workflowruntime.EventNodeSucceeded {
		t.Fatalf("events = %+v", events)
	}
	terminal := events[1]
	if terminal.ExpectedVersion != 1 || terminal.Status != workflowruntime.NodeSuccess || terminal.Output != "answer" || terminal.Usage.OutputTokens != 3 {
		t.Fatalf("success checkpoint = %+v", terminal)
	}
	if len(terminal.Attempts) != 1 || terminal.Attempts[0].Status != workflowruntime.NodeSuccess || terminal.StartedAt == nil || terminal.CompletedAt == nil {
		t.Fatalf("success attempt checkpoint = %+v", terminal)
	}
}

func TestSchedulerEmitsRetryHistory(t *testing.T) {
	t.Parallel()
	sink := &recordingEventSink{}
	registry := executor.NewRegistry()
	calls := 0
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		calls++
		if calls == 1 {
			return executor.Result{}, executor.Retryable(errors.New("temporary"))
		}
		return executor.Result{Output: "recovered"}, nil
	})
	graph := mustCompile(t, workflow.Definition{Name: "retry", Nodes: []workflow.Node{{
		ID: "node", Type: workflow.NodeTypeLLM, Retry: workflow.RetryPolicy{MaxAttempts: 2, Backoff: time.Millisecond},
	}}})
	_, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).RunWithEvents(context.Background(), "run-retry", graph, nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	events := sink.Events()
	want := []workflowruntime.EventType{workflowruntime.EventAttemptStarted, workflowruntime.EventAttemptFailed, workflowruntime.EventAttemptStarted, workflowruntime.EventNodeSucceeded}
	if len(events) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for index := range want {
		if events[index].Type != want[index] || events[index].ExpectedVersion != int64(index) {
			t.Fatalf("event %d = %+v", index, events[index])
		}
	}
	if len(events[3].Attempts) != 2 || events[3].Attempts[0].Status != workflowruntime.NodeFailed || events[3].Attempts[1].Status != workflowruntime.NodeSuccess {
		t.Fatalf("terminal attempts = %+v", events[3].Attempts)
	}
	if events[3].Attempts[0].Error != "temporary" || events[3].Attempts[0].StartedAt == nil || events[3].Attempts[0].CompletedAt == nil {
		t.Fatalf("failed attempt history = %+v", events[3].Attempts[0])
	}
}

func TestSchedulerStopsBeforeExecutionWhenStartCheckpointFails(t *testing.T) {
	t.Parallel()
	registry := executor.NewRegistry()
	executed := false
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		executed = true
		return executor.Result{}, nil
	})
	graph := mustCompile(t, workflow.Definition{Name: "failure", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM}}})
	sink := &recordingEventSink{err: errors.New("database unavailable")}
	_, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).RunWithEvents(context.Background(), "run-fail", graph, nil, sink)
	if !errors.Is(err, ErrCheckpoint) || executed {
		t.Fatalf("error = %v, executed = %v", err, executed)
	}
}

func TestSchedulerEmitsTerminalFailureCheckpoint(t *testing.T) {
	t.Parallel()
	registry := executor.NewRegistry()
	permanent := errors.New("permanent failure")
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		return executor.Result{Usage: executor.Usage{InputTokens: 4}}, permanent
	})
	graph := mustCompile(t, workflow.Definition{Name: "failure", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM}}})
	sink := &recordingEventSink{}
	_, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).RunWithEvents(context.Background(), "run-failure", graph, nil, sink)
	if !errors.Is(err, permanent) {
		t.Fatalf("error = %v", err)
	}
	events := sink.Events()
	if len(events) != 2 || events[1].Type != workflowruntime.EventNodeFailed || events[1].Error != permanent.Error() || events[1].Usage.InputTokens != 4 {
		t.Fatalf("events = %+v", events)
	}
}

func TestSchedulerEmitsCancellationCheckpoint(t *testing.T) {
	t.Parallel()
	registry := executor.NewRegistry()
	started := make(chan struct{})
	register(t, registry, workflow.NodeTypeLLM, func(ctx context.Context, _ executor.Request) (executor.Result, error) {
		close(started)
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	})
	graph := mustCompile(t, workflow.Definition{Name: "cancel", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM}}})
	sink := &recordingEventSink{}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).RunWithEvents(ctx, "run-cancel", graph, nil, sink)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	events := sink.Events()
	if len(events) != 2 || events[1].Type != workflowruntime.EventNodeCancelled || events[1].ExpectedVersion != 1 {
		t.Fatalf("events = %+v", events)
	}
}

type recordingEventSink struct {
	mu     sync.Mutex
	events []workflowruntime.RuntimeEvent
	err    error
}

func (sink *recordingEventSink) Handle(_ context.Context, event workflowruntime.RuntimeEvent) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.events = append(sink.events, event)
	return sink.err
}

func (sink *recordingEventSink) Events() []workflowruntime.RuntimeEvent {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]workflowruntime.RuntimeEvent(nil), sink.events...)
}
