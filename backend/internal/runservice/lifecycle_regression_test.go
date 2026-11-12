package runservice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestClosedServiceRejectsSubmission(t *testing.T) {
	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return successfulResult("node"), nil
	}), 10, 1)
	service.Close()
	if _, _, err := service.Submit(SubmitRequest{IdempotencyKey: "closed", Definition: oneNodeDefinition()}); !errors.Is(err, ErrServiceClosed) {
		t.Fatalf("submit after close=%v", err)
	}
}
func TestResumeUsesExecutionBudgetAndRejectsConcurrentOwner(t *testing.T) {
	definition := workflow.Definition{Name: "resume", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM, ExecutionPolicy: workflow.ExecutionPolicyReplaySafe}}}
	repo := newMemoryRepository(PersistedRun{Record: Record{ID: "run", Workflow: "resume", Status: runtime.RunFailed, State: runtime.Snapshot{Status: runtime.RunFailed}}, Definition: definition, IdempotencyKey: "resume", RequestFingerprint: make([]byte, 32)})
	repo.checkpoints["run"] = map[string]NodeCheckpoint{"node": {RunID: "run", NodeID: "node", Status: runtime.NodeRunning, Version: 1, Attempts: []runtime.Attempt{{Number: 1, Status: runtime.NodeRunning}}}}
	started := make(chan struct{})
	registry := executor.NewRegistry()
	_ = registry.Register(workflow.NodeTypeLLM, executor.ExecutorFunc(func(ctx context.Context, _ executor.Request) (executor.Result, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < time.Minute {
			t.Error("execution inherited short persistence timeout")
		}
		close(started)
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	}))
	runner, _ := scheduler.New(registry, scheduler.Config{MaxParallelism: 1, QueueCapacity: 1})
	service := newRepositoryTestService(t, repo, runner)
	service.config.ResumeExecutionEnabled = true
	finished := make(chan error, 1)
	go func() { _, err := service.Resume("run"); finished <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("resume did not start")
	}
	if _, err := service.Resume("run"); !errors.Is(err, ErrResumeConflict) {
		t.Fatalf("concurrent resume=%v", err)
	}
	if err := service.Cancel("run"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("resume cancellation hung")
	}
	record, err := service.Get("run")
	if err != nil || record.Status != runtime.RunCancelled {
		t.Fatalf("record=%+v err=%v", record, err)
	}
}
