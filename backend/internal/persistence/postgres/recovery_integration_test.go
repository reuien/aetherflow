package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/runservice"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func recoveryRepository(t *testing.T) (context.Context, *RunRepository, func()) {
	t.Helper()
	url := os.Getenv("AETHERFLOW_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("AETHERFLOW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	pool, err := Open(ctx, PoolConfig{URL: url, MaxConnections: 4, AcquireTimeout: time.Second, QueryTimeout: time.Second})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "drop table if exists workflow_run_nodes, workflow_runs, schema_migrations cascade"); err != nil {
		pool.Close()
		cancel()
		t.Fatal(err)
	}
	if err = Migrate(ctx, pool); err != nil {
		pool.Close()
		cancel()
		t.Fatal(err)
	}
	repo, _ := NewRunRepository(pool)
	return ctx, repo, func() { pool.Close(); cancel() }
}
func TestDurableResumePreservesBindingsUsageAndStableKey(t *testing.T) {
	ctx, repo, cleanup := recoveryRepository(t)
	defer cleanup()
	definition := workflow.Definition{Name: "recover", Input: map[string]string{"topic": "string"}, Nodes: []workflow.Node{
		{ID: "source", Type: workflow.NodeTypeHTTP, URL: "https://example.invalid"},
		{ID: "sink", Type: workflow.NodeTypeHTTP, URL: "https://example.invalid", DependsOn: []string{"source"}, ExecutionPolicy: workflow.ExecutionPolicyIdempotent, IdempotencyHeader: "Idempotency-Key", Inputs: map[string]workflow.InputBinding{"topic": {From: "workflow.topic", Type: "string"}, "text": {From: "dependencies.source.text", Type: "string"}}},
	}}
	initial := runservice.PersistedRun{Record: runservice.Record{ID: "recovery-e2e", Workflow: definition.Name, Status: runtime.RunPending, State: runtime.Snapshot{Status: runtime.RunPending}, CreatedAt: time.Now().UTC()}, Definition: definition, Input: map[string]any{"topic": "topic"}, IdempotencyKey: "recover-e2e", RequestFingerprint: []byte("recovery")}
	created, _, err := repo.Create(ctx, initial)
	if err != nil {
		t.Fatal(err)
	}
	running := created.Record
	startTime := time.Now().UTC()
	running.StartedAt = &startTime
	running.Status = runtime.RunRunning
	running.State.Status = runtime.RunRunning
	if _, err = repo.Update(ctx, running, created.Version); err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC()
	for _, id := range []string{"source", "sink"} {
		if _, err = repo.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{RunID: initial.Record.ID, NodeID: id, Status: runtime.NodeRunning, StartedAt: &started, Attempts: []runtime.Attempt{{Number: 1, Status: runtime.NodeRunning, StartedAt: &started}}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	completed := time.Now().UTC()
	if _, err = repo.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{RunID: initial.Record.ID, NodeID: "source", Status: runtime.NodeSuccess, Output: map[string]any{"text": "durable"}, Usage: executor.Usage{InputTokens: 7, OutputTokens: 3}, StartedAt: &started, CompletedAt: &completed, Attempts: []runtime.Attempt{{Number: 1, Status: runtime.NodeSuccess, StartedAt: &started, CompletedAt: &completed}}}, 1); err != nil {
		t.Fatal(err)
	}
	registry := executor.NewRegistry()
	calls := 0
	_ = registry.Register(workflow.NodeTypeHTTP, executor.ExecutorFunc(func(_ context.Context, r executor.Request) (executor.Result, error) {
		calls++
		if r.Node.ID != "sink" || r.Inputs["topic"] != "topic" || r.Inputs["text"] != "durable" {
			t.Errorf("request=%+v", r)
		}
		if r.IdempotencyKey != runservice.StableNodeExecutionKey(initial.Record.ID, "sink", 0) {
			t.Errorf("key=%q", r.IdempotencyKey)
		}
		return executor.Result{Output: "resumed", Usage: executor.Usage{InputTokens: 11, OutputTokens: 5}}, nil
	}))
	runner, _ := scheduler.New(registry, scheduler.Config{MaxParallelism: 1, QueueCapacity: 1})
	service, err := runservice.New(context.Background(), runner, runservice.Config{MaxRecords: 10, MaxConcurrent: 1, PersistenceTimeout: time.Second, Repository: repo, CapabilityResolver: registry, ResumeExecutionEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if _, err = service.Resume(initial.Record.ID); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(initial.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || result.Status != runtime.RunSuccess || result.Outputs["sink"] != "resumed" || result.Usage.InputTokens != 18 || result.Usage.OutputTokens != 8 {
		t.Fatalf("calls=%d result=%+v", calls, result)
	}
	nodes, err := repo.ListNodeCheckpoints(ctx, initial.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		if node.NodeID == "sink" && (len(node.Attempts) != 2 || node.Attempts[1].Trigger != runtime.AttemptResume) {
			t.Fatalf("attempts=%+v", node.Attempts)
		}
	}
}
func TestExpiredRunLeaseCannotClaimNode(t *testing.T) {
	ctx, repo, cleanup := recoveryRepository(t)
	defer cleanup()
	run := runservice.PersistedRun{Record: runservice.Record{ID: "expired", Workflow: "expired", Status: runtime.RunPending, State: runtime.Snapshot{Status: runtime.RunPending}, CreatedAt: time.Now()}, Definition: workflow.Definition{Name: "expired", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeHTTP, URL: "https://example.invalid"}}}, IdempotencyKey: "expired", RequestFingerprint: []byte("expired")}
	if _, _, err := repo.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{RunID: "expired", NodeID: "node", Status: runtime.NodeRunning, Attempts: []runtime.Attempt{{Number: 1, Status: runtime.NodeRunning}}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ClaimRun(ctx, "expired", "old", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ClaimNode(ctx, runservice.NodeClaim{RunID: "expired", NodeID: "node", Owner: "old", LeaseUntil: time.Now().Add(time.Minute), ExpectedVersion: 1, ExecutionKey: "key"}); !errors.Is(err, runservice.ErrVersionConflict) {
		t.Fatalf("expired owner claim err=%v", err)
	}
}

func TestQueuedCancellationPersistsValidTimestamps(t *testing.T) {
	ctx, repo, cleanup := recoveryRepository(t)
	defer cleanup()
	started := make(chan struct{})
	release := make(chan struct{})
	runner := runservice.RunnerFunc(func(ctx context.Context, _ *dag.Graph, _ map[string]any) (scheduler.RunResult, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
			return scheduler.RunResult{State: runtime.Snapshot{Status: runtime.RunSuccess}}, nil
		case <-ctx.Done():
			return scheduler.RunResult{State: runtime.Snapshot{Status: runtime.RunCancelled}}, ctx.Err()
		}
	})
	service, err := runservice.New(context.Background(), runner, runservice.Config{MaxRecords: 10, MaxConcurrent: 1, Repository: repo, PersistenceTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	definition := workflow.Definition{Name: "queue", Nodes: []workflow.Node{{ID: "node", Type: workflow.NodeTypeLLM, Prompt: "hi"}}}
	if _, _, err = service.Submit(runservice.SubmitRequest{IdempotencyKey: "first", Definition: definition}); err != nil {
		t.Fatal(err)
	}
	<-started
	queued, _, err := service.Submit(runservice.SubmitRequest{IdempotencyKey: "second", Definition: definition})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		record, err := repo.Get(ctx, queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		if record.Record.Status == runtime.RunCancelled {
			if record.Record.StartedAt == nil || record.Record.CompletedAt == nil {
				t.Fatal("missing terminal timestamps")
			}
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("queued cancellation not durable")
		case <-time.After(time.Millisecond):
		}
	}
	close(release)
}
