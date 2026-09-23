package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/runservice"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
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
	var nodeStatus string
	if err := pool.QueryRow(ctx, "select status from workflow_run_nodes where run_id = $1 and node_id = $2", initial.Record.ID, "search").Scan(&nodeStatus); err != nil {
		t.Fatal(err)
	}
	if nodeStatus != string(workflowruntime.NodeReady) {
		t.Fatalf("node status = %q", nodeStatus)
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

	rollbackRun := initial
	rollbackRun.Record.ID = "run-rollback"
	rollbackRun.IdempotencyKey = "request-rollback"
	rollbackRun.RequestFingerprint = []byte("rollback-request")
	createdRollback, _, err := repository.Create(ctx, rollbackRun)
	if err != nil {
		t.Fatal(err)
	}
	broken := createdRollback.Record
	broken.Status = workflowruntime.RunRunning
	broken.State.Status = workflowruntime.RunRunning
	broken.State.Nodes["search"] = workflowruntime.NodeSnapshot{Status: workflowruntime.NodeStatus("BROKEN")}
	broken.StartedAt = &startedAt
	if _, err := repository.Update(ctx, broken, createdRollback.Version); err == nil {
		t.Fatal("Update() with invalid node status error = nil")
	}
	rolledBack, err := repository.Get(ctx, rollbackRun.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rolledBack.Version != 0 || rolledBack.Record.Status != workflowruntime.RunPending {
		t.Fatalf("transaction did not roll back: %+v", rolledBack)
	}
}
