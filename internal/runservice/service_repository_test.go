package runservice

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
)

func TestServicePersistsRunLifecycle(t *testing.T) {
	t.Parallel()
	repository := newMemoryRepository()
	service := newRepositoryTestService(t, repository, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return successfulResult("node"), nil
	}))

	request := SubmitRequest{IdempotencyKey: "durable-request", Definition: oneNodeDefinition()}
	first, created, err := service.Submit(request)
	if err != nil || !created {
		t.Fatalf("Submit() = (%+v, %v, %v)", first, created, err)
	}
	completed := waitForStatus(t, service, first.ID, workflowruntime.RunSuccess)
	if completed.Outputs["node"] != "done" {
		t.Fatalf("completed run = %+v", completed)
	}
	persisted, err := repository.Get(context.Background(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Version != 2 || persisted.Record.State.Nodes["node"].Status != workflowruntime.NodeSuccess {
		t.Fatalf("persisted run = %+v", persisted)
	}

	duplicate, created, err := service.Submit(request)
	if err != nil || created || duplicate.ID != first.ID {
		t.Fatalf("duplicate Submit() = (%+v, %v, %v)", duplicate, created, err)
	}
}

func TestServiceRecoversPendingRun(t *testing.T) {
	t.Parallel()
	repository := newMemoryRepository(PersistedRun{
		Record: Record{
			ID: "pending-run", Workflow: "test", Status: workflowruntime.RunPending,
			State: workflowruntime.Snapshot{Status: workflowruntime.RunPending},
		},
		Definition: oneNodeDefinition(), Input: map[string]any{"query": "persisted"},
		IdempotencyKey: "pending-request", RequestFingerprint: make([]byte, 32),
	})
	inputSeen := make(chan map[string]any, 1)
	service := newRepositoryTestService(t, repository, RunnerFunc(func(_ context.Context, _ *dag.Graph, input map[string]any) (scheduler.RunResult, error) {
		inputSeen <- input
		return successfulResult("node"), nil
	}))

	waitForStatus(t, service, "pending-run", workflowruntime.RunSuccess)
	if input := <-inputSeen; input["query"] != "persisted" {
		t.Fatalf("recovered input = %#v", input)
	}
}

func TestServiceFailsInterruptedRunningRunWithoutReplay(t *testing.T) {
	t.Parallel()
	repository := newMemoryRepository(PersistedRun{
		Record: Record{
			ID: "interrupted-run", Workflow: "test", Status: workflowruntime.RunRunning,
			State: workflowruntime.Snapshot{Status: workflowruntime.RunRunning},
		},
		Definition: oneNodeDefinition(), IdempotencyKey: "interrupted-request",
		RequestFingerprint: make([]byte, 32), Version: 4,
	})
	var calls atomic.Int64
	service := newRepositoryTestService(t, repository, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		calls.Add(1)
		return successfulResult("node"), nil
	}))

	record, err := service.Get("interrupted-run")
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != workflowruntime.RunFailed || record.Error == "" || calls.Load() != 0 {
		t.Fatalf("recovered record = %+v, runner calls = %d", record, calls.Load())
	}
}

func newRepositoryTestService(t *testing.T, repository Repository, runner Runner) *Service {
	t.Helper()
	service, err := New(context.Background(), runner, Config{
		MaxRecords: 10, MaxConcurrent: 2, Repository: repository,
		IDGenerator: func() string { return "durable-run" },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(service.Close)
	return service
}

type memoryRepository struct {
	mu          sync.Mutex
	runs        map[string]PersistedRun
	byKey       map[string]string
	checkpoints map[string]map[string]NodeCheckpoint
}

func newMemoryRepository(runs ...PersistedRun) *memoryRepository {
	repository := &memoryRepository{runs: make(map[string]PersistedRun), byKey: make(map[string]string), checkpoints: make(map[string]map[string]NodeCheckpoint)}
	for _, run := range runs {
		repository.runs[run.Record.ID] = run
		repository.byKey[run.IdempotencyKey] = run.Record.ID
	}
	return repository
}

func (repository *memoryRepository) Create(_ context.Context, run PersistedRun) (PersistedRun, bool, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if runID, exists := repository.byKey[run.IdempotencyKey]; exists {
		existing := repository.runs[runID]
		if !bytes.Equal(existing.RequestFingerprint, run.RequestFingerprint) {
			return PersistedRun{}, false, ErrIdempotencyConflict
		}
		return existing, false, nil
	}
	repository.runs[run.Record.ID] = run
	repository.byKey[run.IdempotencyKey] = run.Record.ID
	return run, true, nil
}

func (repository *memoryRepository) Get(_ context.Context, runID string) (PersistedRun, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	run, exists := repository.runs[runID]
	if !exists {
		return PersistedRun{}, ErrRunNotFound
	}
	return run, nil
}

func (repository *memoryRepository) GetByIdempotencyKey(_ context.Context, key string) (PersistedRun, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	runID, exists := repository.byKey[key]
	if !exists {
		return PersistedRun{}, ErrRunNotFound
	}
	return repository.runs[runID], nil
}

func (repository *memoryRepository) Update(_ context.Context, record Record, expectedVersion int64) (PersistedRun, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	run, exists := repository.runs[record.ID]
	if !exists {
		return PersistedRun{}, ErrRunNotFound
	}
	if run.Version != expectedVersion {
		return PersistedRun{}, ErrVersionConflict
	}
	if !validRunTransition(run.Record.Status, record.Status) {
		return PersistedRun{}, ErrTransitionRejected
	}
	run.Record = cloneRecord(record)
	run.Version++
	repository.runs[record.ID] = run
	return run, nil
}

func (repository *memoryRepository) SaveNodeCheckpoint(_ context.Context, checkpoint NodeCheckpoint, expectedVersion int64) (NodeCheckpoint, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if checkpoint.Version != expectedVersion {
		return NodeCheckpoint{}, ErrVersionConflict
	}
	checkpoint.Version = expectedVersion + 1
	if repository.checkpoints[checkpoint.RunID] == nil {
		repository.checkpoints[checkpoint.RunID] = make(map[string]NodeCheckpoint)
	}
	repository.checkpoints[checkpoint.RunID][checkpoint.NodeID] = checkpoint
	return checkpoint, nil
}

func (repository *memoryRepository) ListNodeCheckpoints(_ context.Context, runID string) ([]NodeCheckpoint, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	nodes := repository.checkpoints[runID]
	checkpoints := make([]NodeCheckpoint, 0, len(nodes))
	for _, checkpoint := range nodes {
		checkpoints = append(checkpoints, checkpoint)
	}
	return checkpoints, nil
}

func (repository *memoryRepository) ListRecoverable(_ context.Context, limit int) ([]PersistedRun, error) {
	if limit <= 0 {
		return nil, errors.New("invalid limit")
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	runs := make([]PersistedRun, 0, len(repository.runs))
	for _, run := range repository.runs {
		if !isTerminal(run.Record.Status) && len(runs) < limit {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

func (repository *memoryRepository) ClaimRun(_ context.Context, runID, owner string, leaseUntil time.Time) (RunClaim, error) {
	return RunClaim{RunID: runID, Owner: owner, LeaseUntil: leaseUntil, Generation: 1}, nil
}

func (repository *memoryRepository) ReleaseRun(_ context.Context, _, _ string) error { return nil }

func (repository *memoryRepository) ClaimNode(_ context.Context, claim NodeClaim) (NodeCheckpoint, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	current := repository.checkpoints[claim.RunID][claim.NodeID]
	if current.Version != claim.ExpectedVersion || (current.ExecutionKey != "" && current.ExecutionKey != claim.ExpectedExecutionKey) {
		return NodeCheckpoint{}, ErrVersionConflict
	}
	current.Status = workflowruntime.NodeRunning
	current.Version++
	current.ExecutionKey = claim.ExecutionKey
	current.LogicalExecutionGeneration = claim.LogicalExecutionGeneration
	repository.checkpoints[claim.RunID][claim.NodeID] = current
	return current, nil
}

func (repository *memoryRepository) SaveResumeAttempt(_ context.Context, checkpoint NodeCheckpoint, expectedVersion int64, _ string) (NodeCheckpoint, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	current := repository.checkpoints[checkpoint.RunID][checkpoint.NodeID]
	if current.Version != expectedVersion {
		return NodeCheckpoint{}, ErrVersionConflict
	}
	checkpoint.Version = expectedVersion + 1
	repository.checkpoints[checkpoint.RunID][checkpoint.NodeID] = checkpoint
	return checkpoint, nil
}

func validRunTransition(current, next workflowruntime.RunStatus) bool {
	switch current {
	case workflowruntime.RunPending:
		return next == workflowruntime.RunRunning || next == workflowruntime.RunCancelled
	case workflowruntime.RunRunning:
		return next == workflowruntime.RunWaiting || next == workflowruntime.RunSuccess || next == workflowruntime.RunFailed || next == workflowruntime.RunCancelled
	case workflowruntime.RunWaiting:
		return next == workflowruntime.RunRunning || next == workflowruntime.RunFailed || next == workflowruntime.RunCancelled
	default:
		return false
	}
}
