package runservice

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/reuien/aetherflow/internal/dag"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestReconstructorBuildsConservativeDeterministicPlan(t *testing.T) {
	t.Parallel()
	repository := reconstructionRepository(t)
	repository.checkpoints["reconstruction-run"] = map[string]NodeCheckpoint{
		"search": {
			RunID: "reconstruction-run", NodeID: "search", Status: workflowruntime.NodeSuccess,
			Output: map[string]any{"documents": []any{"one"}}, Version: 2,
		},
		"summarize": {
			RunID: "reconstruction-run", NodeID: "summarize", Status: workflowruntime.NodeRunning,
			Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning}}, Version: 1,
		},
	}
	reconstructor, err := NewReconstructor(repository)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := reconstructor.Plan(context.Background(), "reconstruction-run")
	if err != nil {
		t.Fatal(err)
	}
	if plan.ExecutionEnabled {
		t.Fatal("ExecutionEnabled = true, want read-only plan")
	}
	if plan.CompletedOutputs["search"].(map[string]any)["documents"].([]any)[0] != "one" {
		t.Fatalf("completed outputs = %#v", plan.CompletedOutputs)
	}
	wantIDs := []string{"search", "summarize", "final"}
	wantDecisions := []ResumeDecision{ResumePreserve, ResumeManualReview, ResumeBlocked}
	for index, node := range plan.Nodes {
		if node.NodeID != wantIDs[index] || node.Decision != wantDecisions[index] {
			t.Fatalf("Nodes[%d] = %+v", index, node)
		}
	}

	second, err := reconstructor.Plan(context.Background(), "reconstruction-run")
	if err != nil || !reflect.DeepEqual(plan, second) {
		t.Fatalf("second Plan() = (%+v, %v), want deterministic result", second, err)
	}
}

func TestResumeCrashMatrixNeverAutoRunsUnknownAndManualReview(t *testing.T) {
	t.Parallel()
	statuses := []workflowruntime.NodeStatus{workflowruntime.NodeRunning, workflowruntime.NodeRetrying, workflowruntime.NodeFailed, workflowruntime.NodeCancelled}
	for _, status := range statuses {
		for _, policy := range []workflow.ExecutionPolicy{workflow.ExecutionPolicyUnknown, workflow.ExecutionPolicyReplaySafe, workflow.ExecutionPolicyIdempotent} {
			decision, _ := decideResume(status, policy, true)
			if status == workflowruntime.NodeRunning || status == workflowruntime.NodeRetrying {
				if policy == workflow.ExecutionPolicyReplaySafe && decision != ResumeReady {
					t.Fatalf("status=%s policy=%s decision=%s", status, policy, decision)
				}
				if policy == workflow.ExecutionPolicyUnknown && decision != ResumeManualReview {
					t.Fatalf("status=%s policy=%s decision=%s", status, policy, decision)
				}
				if policy == workflow.ExecutionPolicyIdempotent && decision != ResumeRequiresIdempotency {
					t.Fatalf("status=%s policy=%s decision=%s", status, policy, decision)
				}
			} else if decision != ResumeManualReview {
				t.Fatalf("terminal status=%s policy=%s decision=%s", status, policy, decision)
			}
		}
	}
}

func TestReconstructorClassifiesInterruptedExecutionPolicies(t *testing.T) {
	t.Parallel()
	repository := newMemoryRepository(PersistedRun{
		Record: Record{ID: "policy-run", Status: workflowruntime.RunFailed},
		Definition: workflow.Definition{Name: "policies", Nodes: []workflow.Node{
			{ID: "safe", Type: workflow.NodeTypeLLM, ExecutionPolicy: workflow.ExecutionPolicyReplaySafe},
			{ID: "idempotent", Type: workflow.NodeTypeLLM, ExecutionPolicy: workflow.ExecutionPolicyIdempotent},
		}},
		Version: 3,
	})
	repository.checkpoints["policy-run"] = map[string]NodeCheckpoint{
		"safe":       {RunID: "policy-run", NodeID: "safe", Status: workflowruntime.NodeRunning, Version: 1},
		"idempotent": {RunID: "policy-run", NodeID: "idempotent", Status: workflowruntime.NodeRetrying, Version: 2},
	}
	reconstructor, _ := NewReconstructor(repository)

	plan, err := reconstructor.Plan(context.Background(), "policy-run")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Nodes[0].Decision != ResumeReady || plan.Nodes[1].Decision != ResumeRequiresIdempotency {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestReconstructorRejectsCheckpointForUnknownNode(t *testing.T) {
	t.Parallel()
	repository := reconstructionRepository(t)
	repository.checkpoints["reconstruction-run"] = map[string]NodeCheckpoint{
		"removed": {RunID: "reconstruction-run", NodeID: "removed", Status: workflowruntime.NodeSuccess, Version: 1},
	}
	reconstructor, _ := NewReconstructor(repository)

	_, err := reconstructor.Plan(context.Background(), "reconstruction-run")
	if !errors.Is(err, ErrCorruptCheckpoint) {
		t.Fatalf("Plan() error = %v, want ErrCorruptCheckpoint", err)
	}
}

func TestReconstructorCheckpointsReturnsIsolatedValues(t *testing.T) {
	t.Parallel()
	repository := reconstructionRepository(t)
	repository.checkpoints["reconstruction-run"] = map[string]NodeCheckpoint{
		"search": {RunID: "reconstruction-run", NodeID: "search", Status: workflowruntime.NodeSuccess, Output: map[string]any{"value": "original"}, Version: 1},
	}
	reconstructor, _ := NewReconstructor(repository)

	checkpoints, err := reconstructor.Checkpoints(context.Background(), "reconstruction-run")
	if err != nil {
		t.Fatal(err)
	}
	checkpoints[0].Output.(map[string]any)["value"] = "changed"
	stored := repository.checkpoints["reconstruction-run"]["search"].Output.(map[string]any)["value"]
	if stored != "original" {
		t.Fatalf("stored output = %v, want isolated clone", stored)
	}
}

func TestStableNodeExecutionKeyIsIndependentOfAttempt(t *testing.T) {
	t.Parallel()
	first := StableNodeExecutionKey("run-1", "node-a", 0)
	second := StableNodeExecutionKey("run-1", "node-a", 0)
	otherRun := StableNodeExecutionKey("run-2", "node-a", 0)
	otherGeneration := StableNodeExecutionKey("run-1", "node-a", 1)
	if first == "" || first != second || first == otherRun || first == otherGeneration {
		t.Fatalf("stable keys = %q, %q, %q, %q", first, second, otherRun, otherGeneration)
	}
}

func TestPrepareResumeRejectsUnknownInterruptedNode(t *testing.T) {
	t.Parallel()
	repository := reconstructionRepository(t)
	repository.runs["reconstruction-run"].Definition.Nodes[0].ExecutionPolicy = workflow.ExecutionPolicyUnknown
	repository.checkpoints["reconstruction-run"] = map[string]NodeCheckpoint{
		"search": {RunID: "reconstruction-run", NodeID: "search", Status: workflowruntime.NodeRunning, Version: 1},
	}
	service := newRepositoryTestService(t, repository, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return scheduler.RunResult{}, nil
	}))
	_, err := service.PrepareResume("reconstruction-run")
	if !errors.Is(err, ErrResumeManualReview) {
		t.Fatalf("PrepareResume() error = %v, want manual review", err)
	}
}

func TestResumeGatePersistsClaimAndAttemptBeforeExecutor(t *testing.T) {
	t.Parallel()
	repository := reconstructionRepository(t)
	repository.checkpoints["reconstruction-run"] = map[string]NodeCheckpoint{
		"search": {RunID: "reconstruction-run", NodeID: "search", Status: workflowruntime.NodeRunning, Version: 1, Attempts: []workflowruntime.Attempt{{Number: 1, Status: workflowruntime.NodeRunning}}},
	}
	service := newRepositoryTestService(t, repository, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		t.Fatal("executor runner called while execution gate is disabled")
		return scheduler.RunResult{}, nil
	}))
	preparation, err := service.Resume("reconstruction-run")
	if err != nil {
		t.Fatal(err)
	}
	if preparation.ExecutionEnabled || preparation.OwnerID == "" {
		t.Fatalf("preparation = %+v", preparation)
	}
	checkpoint := repository.checkpoints["reconstruction-run"]["search"]
	if len(checkpoint.Attempts) != 2 || checkpoint.Attempts[1].Trigger != workflowruntime.AttemptResume {
		t.Fatalf("checkpoint attempts = %+v", checkpoint.Attempts)
	}
}

func reconstructionRepository(t *testing.T) *memoryRepository {
	t.Helper()
	return newMemoryRepository(PersistedRun{
		Record: Record{ID: "reconstruction-run", Workflow: "reconstruction", Status: workflowruntime.RunFailed},
		Definition: workflow.Definition{Name: "reconstruction", Nodes: []workflow.Node{
			{ID: "search", Type: workflow.NodeTypeLLM, ExecutionPolicy: workflow.ExecutionPolicyReplaySafe},
			{ID: "summarize", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}},
			{ID: "final", Type: workflow.NodeTypeLLM, DependsOn: []string{"summarize"}},
		}},
		Version: 4,
	})
}
