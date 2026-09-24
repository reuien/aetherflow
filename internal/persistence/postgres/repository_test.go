package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/runservice"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestRunRepositoryIdempotencyAndOptimisticTransitions(t *testing.T) {
	databaseURL := os.Getenv("AETHERFLOW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AETHERFLOW_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConnections: 2,
		AcquireTimeout: 5 * time.Second, QueryTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "drop table if exists workflow_run_nodes, workflow_runs, schema_migrations cascade"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	repository, err := NewRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	initial := runservice.PersistedRun{
		Record: runservice.Record{
			ID: "run-1", Workflow: "research", Status: workflowruntime.RunPending,
			State: workflowruntime.Snapshot{Status: workflowruntime.RunPending, Nodes: map[string]workflowruntime.NodeSnapshot{
				"search": {Status: workflowruntime.NodePending},
			}},
			Outputs: map[string]any{}, NodeUsage: map[string]executor.Usage{}, CreatedAt: createdAt,
		},
		Definition: workflow.Definition{Name: "research"}, Input: map[string]any{"query": "aetherflow"},
		IdempotencyKey: "request-1", RequestFingerprint: []byte("same-request"),
	}

	created, wasCreated, err := repository.Create(ctx, initial)
	if err != nil || !wasCreated {
		t.Fatalf("Create() created = %v, error = %v", wasCreated, err)
	}
	if created.Version != 0 || created.Record.ID != initial.Record.ID {
		t.Fatalf("Create() = %#v", created)
	}

	existing, wasCreated, err := repository.Create(ctx, initial)
	if err != nil || wasCreated || existing.Record.ID != initial.Record.ID {
		t.Fatalf("idempotent Create() = (%#v, %v, %v)", existing, wasCreated, err)
	}
	conflict := initial
	conflict.Record.ID = "run-2"
	conflict.RequestFingerprint = []byte("different-request")
	if _, _, err := repository.Create(ctx, conflict); !errors.Is(err, runservice.ErrIdempotencyConflict) {
		t.Fatalf("conflicting Create() error = %v", err)
	}

	startedAt := createdAt.Add(time.Second)
	running := created.Record
	running.Status = workflowruntime.RunRunning
	running.State.Status = workflowruntime.RunRunning
	running.State.Nodes["search"] = workflowruntime.NodeSnapshot{Status: workflowruntime.NodeReady}
	running.StartedAt = &startedAt
	updated, err := repository.Update(ctx, running, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 1 || updated.Record.Status != workflowruntime.RunRunning {
		t.Fatalf("Update() = %#v", updated)
	}
	recoverable, err := repository.ListRecoverable(ctx, 10)
	if err != nil || len(recoverable) != 1 || recoverable[0].Record.ID != initial.Record.ID {
		t.Fatalf("ListRecoverable() = (%+v, %v)", recoverable, err)
	}
	if _, err := repository.Update(ctx, running, created.Version); !errors.Is(err, runservice.ErrVersionConflict) {
		t.Fatalf("stale Update() error = %v", err)
	}

	illegal := updated.Record
	illegal.Status = workflowruntime.RunPending
	illegal.State.Status = workflowruntime.RunPending
	if _, err := repository.Update(ctx, illegal, updated.Version); !errors.Is(err, runservice.ErrTransitionRejected) {
		t.Fatalf("illegal Update() error = %v", err)
	}
}

func TestNodeCheckpointIsAtomicAndVersioned(t *testing.T) {
	databaseURL := os.Getenv("AETHERFLOW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AETHERFLOW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConnections: 2,
		AcquireTimeout: 5 * time.Second, QueryTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "drop table if exists workflow_run_nodes, workflow_runs, schema_migrations cascade"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	repository, err := NewRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	run := runservice.PersistedRun{
		Record: runservice.Record{
			ID: "checkpoint-run", Workflow: "checkpoint", Status: workflowruntime.RunPending,
			State: workflowruntime.Snapshot{Status: workflowruntime.RunPending}, CreatedAt: createdAt,
			Outputs: map[string]any{}, NodeUsage: map[string]executor.Usage{},
		},
		Definition:     workflow.Definition{Name: "checkpoint", Nodes: []workflow.Node{{ID: "answer", Type: workflow.NodeTypeLLM}}},
		IdempotencyKey: "checkpoint-request", RequestFingerprint: []byte("checkpoint-fingerprint"),
	}
	if _, _, err := repository.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	startedAt := createdAt.Add(time.Second)
	started, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: run.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRunning,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning}}, StartedAt: &startedAt,
	}, 0)
	if err != nil || started.Version != 1 {
		t.Fatalf("started checkpoint = (%+v, %v)", started, err)
	}
	completedAt := startedAt.Add(time.Second)
	succeeded, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: run.Record.ID, NodeID: "answer", Status: workflowruntime.NodeSuccess,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeSuccess}},
		Output:   map[string]any{"text": "durable"}, Usage: executor.Usage{InputTokens: 11, OutputTokens: 5},
		StartedAt: &startedAt, CompletedAt: &completedAt,
	}, 1)
	if err != nil || succeeded.Version != 2 {
		t.Fatalf("success checkpoint = (%+v, %v)", succeeded, err)
	}
	if succeeded.Status != workflowruntime.NodeSuccess || succeeded.Usage.OutputTokens != 5 || succeeded.Output.(map[string]any)["text"] != "durable" {
		t.Fatalf("success checkpoint = %+v", succeeded)
	}
	checkpoints, err := repository.ListNodeCheckpoints(ctx, run.Record.ID)
	if err != nil || len(checkpoints) != 1 {
		t.Fatalf("ListNodeCheckpoints() = (%+v, %v)", checkpoints, err)
	}
	if checkpoints[0].Status != workflowruntime.NodeSuccess || checkpoints[0].Version != 2 ||
		checkpoints[0].Usage.InputTokens != 11 || checkpoints[0].Output.(map[string]any)["text"] != "durable" {
		t.Fatalf("loaded checkpoint = %+v", checkpoints[0])
	}
	leaseUntil := time.Now().UTC().Add(time.Minute)
	claim, err := repository.ClaimRun(ctx, run.Record.ID, "resume-a", leaseUntil)
	if err != nil || claim.Owner != "resume-a" || claim.Generation != 1 {
		t.Fatalf("ClaimRun() = (%+v, %v)", claim, err)
	}
	if _, err := repository.ClaimRun(ctx, run.Record.ID, "resume-b", leaseUntil); !errors.Is(err, runservice.ErrVersionConflict) {
		t.Fatalf("concurrent ClaimRun() error = %v", err)
	}
	concurrentRun := run
	concurrentRun.Record.ID = "concurrent-claim-run"
	concurrentRun.IdempotencyKey = "concurrent-claim-request"
	concurrentRun.RequestFingerprint = []byte("concurrent-claim-fingerprint")
	if _, _, err := repository.Create(ctx, concurrentRun); err != nil {
		t.Fatal(err)
	}
	var claimMu sync.Mutex
	winners := 0
	var wait sync.WaitGroup
	for index := 0; index < 50; index++ {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := repository.ClaimRun(ctx, concurrentRun.Record.ID, fmt.Sprintf("owner-%d", index), leaseUntil); err == nil {
				claimMu.Lock()
				winners++
				claimMu.Unlock()
			}
		}()
	}
	wait.Wait()
	if winners != 1 {
		t.Fatalf("concurrent ClaimRun() winners = %d, want 1", winners)
	}
	if err := repository.ReleaseRun(ctx, run.Record.ID, "resume-a"); err != nil {
		t.Fatal(err)
	}
	claimRun := run
	claimRun.Record.ID = "claim-node-run"
	claimRun.IdempotencyKey = "claim-node-request"
	claimRun.RequestFingerprint = []byte("claim-node-fingerprint")
	if _, _, err := repository.Create(ctx, claimRun); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{RunID: claimRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRunning, Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning}}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ClaimRun(ctx, claimRun.Record.ID, "resume-a", leaseUntil); err != nil {
		t.Fatal(err)
	}
	claimKey := runservice.StableNodeExecutionKey(claimRun.Record.ID, "answer", 0)
	claimedNode, err := repository.ClaimNode(ctx, runservice.NodeClaim{RunID: claimRun.Record.ID, NodeID: "answer", Owner: "resume-a", LeaseUntil: leaseUntil, ExpectedVersion: 1, LogicalExecutionGeneration: 0, ExecutionKey: claimKey, ExpectedExecutionKey: claimKey})
	if err != nil || claimedNode.Status != workflowruntime.NodeRunning || claimedNode.Version != 2 || claimedNode.ExecutionKey == "" {
		t.Fatalf("ClaimNode() = (%+v, %v)", claimedNode, err)
	}
	if _, err := repository.ClaimNode(ctx, runservice.NodeClaim{RunID: claimRun.Record.ID, NodeID: "answer", Owner: "resume-b", LeaseUntil: leaseUntil, ExpectedVersion: 1, ExecutionKey: "other"}); !errors.Is(err, runservice.ErrVersionConflict) {
		t.Fatalf("stale ClaimNode() error = %v", err)
	}
	reconstructor, err := runservice.NewReconstructor(repository)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := reconstructor.Plan(ctx, run.Record.ID)
	if err != nil || len(plan.Nodes) != 1 || plan.Nodes[0].Decision != runservice.ResumePreserve || plan.ExecutionEnabled {
		t.Fatalf("Plan() = (%+v, %v)", plan, err)
	}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: run.Record.ID, NodeID: "answer", Status: workflowruntime.NodeFailed,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeFailed}}, Error: "stale overwrite",
	}, 1); !errors.Is(err, runservice.ErrVersionConflict) {
		t.Fatalf("stale checkpoint error = %v", err)
	}

	var status string
	var version int64
	var output, usage, attempts []byte
	var persistedCompletedAt *time.Time
	if err := pool.QueryRow(ctx, `select status, version, output, usage, attempts, completed_at from workflow_run_nodes where run_id = $1 and node_id = $2`, run.Record.ID, "answer").Scan(
		&status, &version, &output, &usage, &attempts, &persistedCompletedAt,
	); err != nil {
		t.Fatal(err)
	}
	if status != string(workflowruntime.NodeSuccess) || version != 2 || persistedCompletedAt == nil ||
		!bytes.Contains(output, []byte("durable")) || !bytes.Contains(usage, []byte(`"output_tokens": 5`)) || !bytes.Contains(attempts, []byte("SUCCESS")) {
		t.Fatalf("persisted checkpoint = status %s version %d output %s usage %s attempts %s completed %v", status, version, output, usage, attempts, persistedCompletedAt)
	}

	retryRun := run
	retryRun.Record.ID = "checkpoint-retry-run"
	retryRun.IdempotencyKey = "checkpoint-retry-request"
	retryRun.RequestFingerprint = []byte("checkpoint-retry-fingerprint")
	if _, _, err := repository.Create(ctx, retryRun); err != nil {
		t.Fatal(err)
	}
	firstStarted := startedAt
	firstCompleted := firstStarted.Add(time.Second)
	firstFailed := workflowruntime.Attempt{Number: 1, Status: workflowruntime.NodeFailed, Error: "temporary", StartedAt: &firstStarted, CompletedAt: &firstCompleted}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: retryRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRunning,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning, StartedAt: &firstStarted}}, StartedAt: &firstStarted,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: retryRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRetrying,
		Attempts: []workflowruntime.Attempt{firstFailed}, Error: "temporary", StartedAt: &firstStarted, CompletedAt: &firstCompleted,
	}, 1); err != nil {
		t.Fatal(err)
	}
	secondStarted := firstCompleted.Add(time.Second)
	secondRunning := workflowruntime.Attempt{Number: 2, Status: workflowruntime.NodeRunning, StartedAt: &secondStarted}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: retryRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRunning,
		Attempts: []workflowruntime.Attempt{firstFailed, secondRunning}, StartedAt: &secondStarted,
	}, 2); err != nil {
		t.Fatal(err)
	}
	secondCompleted := secondStarted.Add(time.Second)
	secondFailed := secondRunning
	secondFailed.Status = workflowruntime.NodeFailed
	secondFailed.Error = "permanent"
	secondFailed.CompletedAt = &secondCompleted
	failed, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: retryRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeFailed,
		Attempts: []workflowruntime.Attempt{firstFailed, secondFailed}, Error: "permanent",
		StartedAt: &secondStarted, CompletedAt: &secondCompleted,
	}, 3)
	if err != nil || failed.Version != 4 || len(failed.Attempts) != 2 || failed.Attempts[0].Error != "temporary" {
		t.Fatalf("retry failure checkpoint = (%+v, %v)", failed, err)
	}

	cancelRun := run
	cancelRun.Record.ID = "checkpoint-cancel-run"
	cancelRun.IdempotencyKey = "checkpoint-cancel-request"
	cancelRun.RequestFingerprint = []byte("checkpoint-cancel-fingerprint")
	if _, _, err := repository.Create(ctx, cancelRun); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: cancelRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeRunning,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning, StartedAt: &startedAt}}, StartedAt: &startedAt,
	}, 0); err != nil {
		t.Fatal(err)
	}
	cancelled, err := repository.SaveNodeCheckpoint(ctx, runservice.NodeCheckpoint{
		RunID: cancelRun.Record.ID, NodeID: "answer", Status: workflowruntime.NodeCancelled,
		Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeCancelled, Error: "cancelled", StartedAt: &startedAt, CompletedAt: &completedAt}},
		Error:    "cancelled", StartedAt: &startedAt, CompletedAt: &completedAt,
	}, 1)
	if err != nil || cancelled.Status != workflowruntime.NodeCancelled || cancelled.CompletedAt == nil {
		t.Fatalf("cancel checkpoint = (%+v, %v)", cancelled, err)
	}
}

func TestSchedulerCheckpointSurvivesDatabaseReconnect(t *testing.T) {
	databaseURL := os.Getenv("AETHERFLOW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AETHERFLOW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	config := PoolConfig{URL: databaseURL, MaxConnections: 2, AcquireTimeout: 5 * time.Second, QueryTimeout: 5 * time.Second}
	pool, err := Open(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "drop table if exists workflow_run_nodes, workflow_runs, schema_migrations cascade"); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	repository, err := NewRunRepository(pool)
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	definition := workflow.Definition{Name: "pipeline", Nodes: []workflow.Node{{ID: "answer", Type: workflow.NodeTypeLLM}}}
	run := runservice.PersistedRun{
		Record: runservice.Record{
			ID: "pipeline-run", Workflow: definition.Name, Status: workflowruntime.RunPending,
			State: workflowruntime.Snapshot{Status: workflowruntime.RunPending}, CreatedAt: time.Now().UTC(),
			Outputs: map[string]any{}, NodeUsage: map[string]executor.Usage{},
		},
		Definition: definition, IdempotencyKey: "pipeline-request", RequestFingerprint: []byte("pipeline-fingerprint"),
	}
	if _, _, err := repository.Create(ctx, run); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	runStartedAt := time.Now().UTC()
	runningRecord := run.Record
	runningRecord.Status = workflowruntime.RunRunning
	runningRecord.State.Status = workflowruntime.RunRunning
	runningRecord.StartedAt = &runStartedAt
	if _, err := repository.Update(ctx, runningRecord, 0); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	sink, err := runservice.NewCheckpointService(repository)
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	registry := executor.NewRegistry()
	if err := registry.Register(workflow.NodeTypeLLM, executor.ExecutorFunc(func(context.Context, executor.Request) (executor.Result, error) {
		return executor.Result{Output: "persisted answer", Usage: executor.Usage{InputTokens: 13, OutputTokens: 8}}, nil
	})); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	runScheduler, err := scheduler.New(registry, scheduler.Config{MaxParallelism: 1, QueueCapacity: 1})
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	graph, err := dag.Compile(definition)
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	result, err := runScheduler.RunWithEvents(ctx, run.Record.ID, graph, nil, sink)
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	runCompletedAt := time.Now().UTC()
	completedRecord := runningRecord
	completedRecord.Status = result.State.Status
	completedRecord.State = result.State
	completedRecord.Outputs = result.Outputs
	completedRecord.Usage = result.Usage
	completedRecord.NodeUsage = result.NodeUsage
	completedRecord.CompletedAt = &runCompletedAt
	if _, err := repository.Update(ctx, completedRecord, 1); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	pool.Close()

	reopened, err := Open(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var status string
	var output, usage, attempts []byte
	if err := reopened.QueryRow(ctx, `select status, output, usage, attempts from workflow_run_nodes where run_id = $1 and node_id = $2`, run.Record.ID, "answer").Scan(
		&status, &output, &usage, &attempts,
	); err != nil {
		t.Fatal(err)
	}
	if status != string(workflowruntime.NodeSuccess) || !bytes.Contains(output, []byte("persisted answer")) ||
		!bytes.Contains(usage, []byte(`"input_tokens": 13`)) || !bytes.Contains(attempts, []byte("SUCCESS")) {
		t.Fatalf("reconnected checkpoint = status %s output %s usage %s attempts %s", status, output, usage, attempts)
	}
}
