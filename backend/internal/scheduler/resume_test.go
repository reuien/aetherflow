package scheduler

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestRunWithResumePreservesCompletedOutputAndExecutesRemainingNode(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeLLM, func(_ context.Context, request executor.Request) (executor.Result, error) {
		calls.Add(1)
		if request.Node.ID != "final" || request.DependencyOutputs["search"] == nil || request.Inputs["evidence"] != "persisted" || request.Inputs["topic"] != "runtime" {
			t.Fatalf("resume request = %+v", request)
		}
		return executor.Result{Output: "answer"}, nil
	})
	definition := workflow.Definition{Name: "resume", Input: map[string]string{"topic": "string"}, Nodes: []workflow.Node{
		{ID: "search", Type: workflow.NodeTypeLLM},
		{ID: "final", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}, Inputs: map[string]workflow.InputBinding{
			"evidence": {From: "dependencies.search.text", Type: "string"},
			"topic":    {From: "workflow.topic", Type: "string"},
		}},
	}}
	graph, err := dag.Compile(definition)
	if err != nil {
		t.Fatal(err)
	}
	scheduler := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1})
	result, err := scheduler.RunWithResume(context.Background(), "run-resume", graph, map[string]any{"topic": "runtime"}, ResumeState{
		Snapshot: runtime.Snapshot{Status: runtime.RunFailed, Nodes: map[string]runtime.NodeSnapshot{
			"search": {Status: runtime.NodeSuccess}, "final": {Status: runtime.NodeReady},
		}},
		Outputs: map[string]any{"search": map[string]any{"text": "persisted", "ignored": "secret"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || result.Outputs["final"] != "answer" || result.State.Status != runtime.RunSuccess {
		t.Fatalf("resume result = %+v calls=%d", result, calls.Load())
	}
}
