package dag

import (
	"errors"
	"reflect"
	"testing"

	"github.com/reuien/aetherflow/internal/workflow"
)

func TestCompileBuildsDependenciesAndStableOrder(t *testing.T) {
	t.Parallel()

	graph, err := Compile(researchDefinition())
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	assertStrings(t, graph.Roots(), []string{"search"})
	assertStrings(t, graph.Dependencies("final"), []string{"summarize", "verify"})
	assertStrings(t, graph.Dependents("search"), []string{"summarize", "verify"})
	assertStrings(t, graph.TopologicalOrder(), []string{"search", "summarize", "verify", "final"})

	if graph.Len() != 4 {
		t.Fatalf("Len() = %d, want 4", graph.Len())
	}
	if node, ok := graph.Node("verify"); !ok || node.Type != workflow.NodeTypeLLM {
		t.Fatalf("Node(verify) = %+v, %v", node, ok)
	}
}

func TestCompileRejectsCycles(t *testing.T) {
	t.Parallel()

	definition := workflow.Definition{
		Name: "cycle",
		Nodes: []workflow.Node{
			{ID: "a", Type: workflow.NodeTypeLLM, DependsOn: []string{"c"}},
			{ID: "b", Type: workflow.NodeTypeLLM, DependsOn: []string{"a"}},
			{ID: "c", Type: workflow.NodeTypeLLM, DependsOn: []string{"b"}},
		},
	}

	_, err := Compile(definition)
	if !errors.Is(err, ErrCycleDetected) {
		t.Fatalf("Compile() error = %v, want ErrCycleDetected", err)
	}
	var cycleError CycleError
	if !errors.As(err, &cycleError) {
		t.Fatalf("Compile() error type = %T, want CycleError", err)
	}
	assertStrings(t, cycleError.NodeIDs, []string{"a", "b", "c"})
}

func TestCompileRejectsInvalidDefinition(t *testing.T) {
	t.Parallel()

	_, err := Compile(workflow.Definition{
		Name:  "invalid",
		Nodes: []workflow.Node{{ID: "a", Type: workflow.NodeTypeLLM, DependsOn: []string{"missing"}}},
	})
	if !errors.Is(err, workflow.ErrInvalidDefinition) {
		t.Fatalf("Compile() error = %v, want workflow.ErrInvalidDefinition", err)
	}
}

func TestGraphDoesNotExposeMutableSlices(t *testing.T) {
	t.Parallel()

	definition := researchDefinition()
	graph, err := Compile(definition)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	definition.Nodes[1].DependsOn[0] = "changed"
	dependencies := graph.Dependencies("summarize")
	dependencies[0] = "changed-again"
	order := graph.TopologicalOrder()
	order[0] = "changed-order"

	assertStrings(t, graph.Dependencies("summarize"), []string{"search"})
	assertStrings(t, graph.TopologicalOrder(), []string{"search", "summarize", "verify", "final"})
}

func researchDefinition() workflow.Definition {
	return workflow.Definition{
		Name: "research",
		Nodes: []workflow.Node{
			{ID: "search", Type: workflow.NodeTypeTool, Tool: "web_search"},
			{ID: "summarize", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}},
			{ID: "verify", Type: workflow.NodeTypeLLM, DependsOn: []string{"search"}},
			{ID: "final", Type: workflow.NodeTypeLLM, DependsOn: []string{"summarize", "verify"}},
		},
	}
}

func assertStrings(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
