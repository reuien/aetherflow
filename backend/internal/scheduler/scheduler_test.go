package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestSchedulerExecutesDependenciesBeforeDependants(t *testing.T) {
	t.Parallel()

	graph := mustCompile(t, researchWorkflow())
	var mutex sync.Mutex
	order := make([]string, 0, graph.Len())
	registry := registryFor(t, workflow.NodeTypeTool, workflow.NodeTypeLLM)
	registry = registryWithExecutor(t, registry, workflow.NodeTypeTool, func(_ context.Context, request executor.Request) (executor.Result, error) {
		mutex.Lock()
		order = append(order, request.Node.ID)
		mutex.Unlock()
		return executor.Result{}, nil
	})
	registry = registryWithExecutor(t, registry, workflow.NodeTypeLLM, func(_ context.Context, request executor.Request) (executor.Result, error) {
		mutex.Lock()
		order = append(order, request.Node.ID)
		mutex.Unlock()
		return executor.Result{}, nil
	})

	scheduler := mustScheduler(t, registry, Config{MaxParallelism: 2, QueueCapacity: 2})
	result, err := scheduler.Run(context.Background(), graph, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.State.Status != workflowruntime.RunSuccess {
		t.Fatalf("run status = %s, want success", result.State.Status)
	}

	positions := positionsOf(order)
	if !(positions["search"] < positions["summarize"] && positions["search"] < positions["verify"] && positions["summarize"] < positions["final"] && positions["verify"] < positions["final"]) {
		t.Fatalf("execution order violates dependencies: %v", order)
	}
}

func TestSchedulerRunsIndependentNodesInParallel(t *testing.T) {
	t.Parallel()

	definition := workflow.Definition{Name: "parallel", Nodes: []workflow.Node{
		{ID: "a", Type: workflow.NodeTypeLLM},
		{ID: "b", Type: workflow.NodeTypeLLM},
		{ID: "c", Type: workflow.NodeTypeLLM},
	}}
	graph := mustCompile(t, definition)
	var running atomic.Int32
	var maximum atomic.Int32
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		current := running.Add(1)
		updateMaximum(&maximum, current)
		time.Sleep(10 * time.Millisecond)
		running.Add(-1)
		return executor.Result{}, nil
	})

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 3, QueueCapacity: 3}).Run(context.Background(), graph, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.State.Status != workflowruntime.RunSuccess || maximum.Load() < 2 {
		t.Fatalf("status = %s, maximum concurrency = %d", result.State.Status, maximum.Load())
	}
}

func TestSchedulerRetriesOnlyExplicitRetryableErrors(t *testing.T) {
	t.Parallel()

	definition := workflow.Definition{Name: "retry", Nodes: []workflow.Node{{
		ID: "node", Type: workflow.NodeTypeLLM,
		Retry: workflow.RetryPolicy{MaxAttempts: 3, Backoff: time.Millisecond},
	}}}
	graph := mustCompile(t, definition)
	registry := executor.NewRegistry()
	var calls atomic.Int32
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		if calls.Add(1) == 1 {
			return executor.Result{}, executor.Retryable(errors.New("temporary"))
		}
		return executor.Result{}, nil
	})

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).Run(context.Background(), graph, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	attempts := result.State.Nodes["node"].Attempts
	if len(attempts) != 2 || attempts[0].Status != workflowruntime.NodeFailed || attempts[1].Status != workflowruntime.NodeSuccess {
		t.Fatalf("attempts = %#v, want failed then success", attempts)
	}
}

func TestSchedulerFailsWithoutRetryingPermanentError(t *testing.T) {
	t.Parallel()

	definition := workflow.Definition{Name: "failure", Nodes: []workflow.Node{{
		ID: "node", Type: workflow.NodeTypeLLM,
		Retry: workflow.RetryPolicy{MaxAttempts: 3},
	}}}
	graph := mustCompile(t, definition)
	registry := executor.NewRegistry()
	var calls atomic.Int32
	permanent := errors.New("permanent")
	register(t, registry, workflow.NodeTypeLLM, func(context.Context, executor.Request) (executor.Result, error) {
		calls.Add(1)
		return executor.Result{}, permanent
	})

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).Run(context.Background(), graph, nil)
	if !errors.Is(err, permanent) {
		t.Fatalf("Run() error = %v, want permanent error", err)
	}
	if result.State.Status != workflowruntime.RunFailed || calls.Load() != 1 {
		t.Fatalf("status = %s, calls = %d", result.State.Status, calls.Load())
	}
}

func TestSchedulerCancellationConvergesRun(t *testing.T) {
	t.Parallel()

	graph := mustCompile(t, workflow.Definition{Name: "cancel", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM}}})
	registry := executor.NewRegistry()
	started := make(chan struct{})
	register(t, registry, workflow.NodeTypeLLM, func(ctx context.Context, _ executor.Request) (executor.Result, error) {
		close(started)
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).Run(ctx, graph, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context canceled", err)
	}
	if result.State.Status != workflowruntime.RunCancelled || result.State.Nodes["node"].Status != workflowruntime.NodeCancelled {
		t.Fatalf("cancelled snapshot = %+v", result.State)
	}
}

func TestSchedulerEnforcesNodeTimeout(t *testing.T) {
	t.Parallel()

	graph := mustCompile(t, workflow.Definition{Name: "timeout", Nodes: []workflow.Node{{
		ID: "node", Type: workflow.NodeTypeLLM, Timeout: 10 * time.Millisecond,
	}}})
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeLLM, func(ctx context.Context, _ executor.Request) (executor.Result, error) {
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	})

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).Run(context.Background(), graph, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want deadline exceeded", err)
	}
	if result.State.Status != workflowruntime.RunFailed || result.State.Nodes["node"].Status != workflowruntime.NodeFailed {
		t.Fatalf("timeout result = %+v", result.State)
	}
}

func mustCompile(t *testing.T, definition workflow.Definition) *dag.Graph {
	t.Helper()
	graph, err := dag.Compile(definition)
	if err != nil {
		t.Fatalf("dag.Compile() error = %v", err)
	}
	return graph
}

func researchWorkflow() workflow.Definition {
	return workflow.Definition{Name: "research", Nodes: []workflow.Node{
		{ID: "search", Type: workflow.NodeTypeTool, Tool: "web_search"},
		{ID: "summarize", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}},
		{ID: "verify", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}},
		{ID: "final", Type: workflow.NodeTypeLLM, DependsOn: []string{"summarize", "verify"}},
	}}
}

func mustScheduler(t *testing.T, registry *executor.Registry, config Config) *Scheduler {
	t.Helper()
	scheduler, err := New(registry, config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return scheduler
}

func register(t *testing.T, registry *executor.Registry, nodeType workflow.NodeType, function executor.ExecutorFunc) {
	t.Helper()
	if err := registry.Register(nodeType, function); err != nil {
		t.Fatalf("Register(%s) error = %v", nodeType, err)
	}
}

func registryFor(t *testing.T, nodeTypes ...workflow.NodeType) *executor.Registry {
	t.Helper()
	return executor.NewRegistry()
}

func registryWithExecutor(t *testing.T, registry *executor.Registry, nodeType workflow.NodeType, function executor.ExecutorFunc) *executor.Registry {
	t.Helper()
	register(t, registry, nodeType, function)
	return registry
}

func positionsOf(values []string) map[string]int {
	positions := make(map[string]int, len(values))
	for index, value := range values {
		positions[value] = index
	}
	return positions
}

func updateMaximum(maximum *atomic.Int32, current int32) {
	for {
		previous := maximum.Load()
		if current <= previous || maximum.CompareAndSwap(previous, current) {
			return
		}
	}
}
