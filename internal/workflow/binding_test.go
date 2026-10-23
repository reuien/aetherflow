package workflow

import (
	"errors"
	"reflect"
	"testing"
)

func TestResolveNodeInputsResolvesWorkflowAndDirectDependencyFields(t *testing.T) {
	t.Parallel()
	node := Node{ID: "review", DependsOn: []string{"summary"}, Inputs: map[string]InputBinding{
		"prompt": {From: "dependencies.summary.text", Type: "string"},
		"topic":  {From: "workflow.request.topic", Type: "string"},
	}}
	got, err := ResolveNodeInputs(node,
		map[string]any{"request": map[string]any{"topic": "runtime"}},
		map[string]any{"summary": map[string]any{"text": "concise"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"prompt": "concise", "topic": "runtime"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved inputs = %#v, want %#v", got, want)
	}
}

func TestResolveNodeInputsReportsMissingFieldWithoutValue(t *testing.T) {
	t.Parallel()
	node := Node{ID: "review", Inputs: map[string]InputBinding{"prompt": {From: "workflow.secret.value"}}}
	_, err := ResolveNodeInputs(node, map[string]any{"secret": map[string]any{}}, nil)
	var bindingError BindingError
	if !errors.As(err, &bindingError) {
		t.Fatalf("error = %T %v, want BindingError", err, err)
	}
	if bindingError.NodeID != "review" || bindingError.Input != "prompt" || bindingError.Source != "workflow.secret.value" {
		t.Fatalf("binding error = %#v", bindingError)
	}
	if got := err.Error(); got != `node "review" input "prompt": source "workflow.secret.value" not found` {
		t.Fatalf("error = %q", got)
	}
}

func TestResolveNodeInputsReportsTypeMismatch(t *testing.T) {
	t.Parallel()
	node := Node{ID: "review", Inputs: map[string]InputBinding{"count": {From: "workflow.count", Type: "integer"}}}
	_, err := ResolveNodeInputs(node, map[string]any{"count": "private-value"}, nil)
	var bindingError BindingError
	if !errors.As(err, &bindingError) || bindingError.Expected != "integer" {
		t.Fatalf("error = %#v", err)
	}
	if got := err.Error(); got != `node "review" input "count": source "workflow.count" type mismatch (expected integer)` {
		t.Fatalf("error = %q", got)
	}
}
