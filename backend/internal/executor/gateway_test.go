package executor

import (
	"testing"

	"github.com/reuien/aetherflow/internal/workflow"
)

func TestBuildPromptUsesOnlyExplicitInputs(t *testing.T) {
	t.Parallel()
	request := Request{
		Node: workflow.Node{Prompt: "Review.", Inputs: map[string]workflow.InputBinding{
			"summary": {From: "dependencies.summarize.text"},
		}},
		Inputs:            map[string]any{"summary": "bound"},
		DependencyOutputs: map[string]any{"summarize": map[string]any{"text": "bound", "secret": "hidden"}},
	}
	got, err := buildPrompt(request)
	if err != nil {
		t.Fatal(err)
	}
	want := "Review.\n\nInputs:\n{\"summary\":\"bound\"}"
	if got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
}

func TestBuildPromptUsesBoundPrompt(t *testing.T) {
	t.Parallel()
	request := Request{
		Node:   workflow.Node{Inputs: map[string]workflow.InputBinding{"prompt": {From: "workflow.topic"}}},
		Inputs: map[string]any{"prompt": "bound prompt"},
	}
	got, err := buildPrompt(request)
	if err != nil || got != "bound prompt" {
		t.Fatalf("buildPrompt() = %q, %v", got, err)
	}
}
