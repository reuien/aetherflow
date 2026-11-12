package scheduler

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestWorkflowExecutionClosedLoop(t *testing.T) {
	t.Parallel()

	definition, err := workflow.Parse([]byte(`
name: closed-loop
input:
  query: string
nodes:
  - id: search
    type: tool
    tool: web_search
  - id: summarize
    type: llm
    depends_on: [search]
  - id: verify
    type: llm
    depends_on: [search]
  - id: final
    type: llm
    depends_on: [summarize, verify]
`), workflow.FormatYAML)
	if err != nil {
		t.Fatalf("workflow.Parse() error = %v", err)
	}
	graph, err := dag.Compile(definition)
	if err != nil {
		t.Fatalf("dag.Compile() error = %v", err)
	}

	var mutex sync.Mutex
	executed := make([]string, 0, graph.Len())
	fake := executor.ExecutorFunc(func(_ context.Context, request executor.Request) (executor.Result, error) {
		if request.Node.ID == "final" {
			if request.DependencyOutputs["summarize"] != "summarize-output" || request.DependencyOutputs["verify"] != "verify-output" {
				return executor.Result{}, errors.New("final node did not receive dependency outputs")
			}
		}
		mutex.Lock()
		executed = append(executed, request.Node.ID)
		mutex.Unlock()
		return executor.Result{Output: request.Node.ID + "-output", Usage: executor.Usage{InputTokens: 10, OutputTokens: 2}}, nil
	})
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeTool, fake)
	register(t, registry, workflow.NodeTypeLLM, fake)

	result, err := mustScheduler(t, registry, Config{MaxParallelism: 2, QueueCapacity: 2}).Run(
		context.Background(), graph, map[string]any{"query": "AetherFlow"},
	)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.State.Status != workflowruntime.RunSuccess {
		t.Fatalf("run status = %s, want success", result.State.Status)
	}
	for nodeID, node := range result.State.Nodes {
		if node.Status != workflowruntime.NodeSuccess {
			t.Fatalf("node %s status = %s, want success", nodeID, node.Status)
		}
	}
	positions := positionsOf(executed)
	if positions["search"] >= positions["summarize"] || positions["search"] >= positions["verify"] || positions["final"] <= positions["summarize"] || positions["final"] <= positions["verify"] {
		t.Fatalf("closed-loop execution order violates DAG: %v", executed)
	}
	if result.Outputs["final"] != "final-output" {
		t.Fatalf("final output = %#v, want final-output", result.Outputs["final"])
	}
	if result.Usage.InputTokens != 40 || result.Usage.OutputTokens != 8 || result.NodeUsage["final"].InputTokens != 10 {
		t.Fatalf("usage = %+v, node usage = %+v", result.Usage, result.NodeUsage)
	}
}

func TestExplicitBindingsComposeHTTPToSummaryToReview(t *testing.T) {
	t.Parallel()
	definition := workflow.Definition{Name: "bound-chain", Input: map[string]string{"topic": "string"}, Nodes: []workflow.Node{
		{ID: "fetch", Type: workflow.NodeTypeHTTP, URL: "https://example.com"},
		{ID: "summary", Type: workflow.NodeTypeLLM, DependsOn: []string{"fetch"}, Inputs: map[string]workflow.InputBinding{
			"prompt": {From: "dependencies.fetch.body", Type: "string"},
			"topic":  {From: "workflow.topic", Type: "string"},
		}},
		{ID: "review", Type: workflow.NodeTypeLLM, DependsOn: []string{"summary"}, Inputs: map[string]workflow.InputBinding{
			"prompt": {From: "dependencies.summary.text", Type: "string"},
		}},
	}}
	graph, err := dag.Compile(definition)
	if err != nil {
		t.Fatal(err)
	}
	registry := executor.NewRegistry()
	register(t, registry, workflow.NodeTypeHTTP, func(context.Context, executor.Request) (executor.Result, error) {
		return executor.Result{Output: executor.HTTPResponse{StatusCode: 200, Body: "source text"}}, nil
	})
	register(t, registry, workflow.NodeTypeLLM, func(_ context.Context, request executor.Request) (executor.Result, error) {
		switch request.Node.ID {
		case "summary":
			if request.Inputs["prompt"] != "source text" || request.Inputs["topic"] != "AetherFlow" {
				t.Fatalf("summary inputs = %#v", request.Inputs)
			}
			return executor.Result{Output: map[string]any{"text": "summary text"}}, nil
		case "review":
			if request.Inputs["prompt"] != "summary text" {
				t.Fatalf("review inputs = %#v", request.Inputs)
			}
			return executor.Result{Output: "approved"}, nil
		default:
			return executor.Result{}, errors.New("unexpected LLM node")
		}
	})
	result, err := mustScheduler(t, registry, Config{MaxParallelism: 1, QueueCapacity: 1}).Run(
		context.Background(), graph, map[string]any{"topic": "AetherFlow"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outputs["review"] != "approved" || result.State.Status != workflowruntime.RunSuccess {
		t.Fatalf("result = %+v", result)
	}
}
