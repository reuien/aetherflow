package workflow

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestValidateAcceptsValidDefinition(t *testing.T) {
	t.Parallel()

	definition := validDefinition()
	if err := Validate(definition); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

func TestValidateReturnsDeterministicErrors(t *testing.T) {
	t.Parallel()

	definition := Definition{
		Nodes: []Node{
			{
				ID:        "duplicate",
				Type:      NodeType("unknown"),
				DependsOn: []string{"missing", "missing"},
				Timeout:   -time.Second,
				Retry: RetryPolicy{
					MaxAttempts: -1,
					Backoff:     -time.Millisecond,
				},
			},
			{ID: "duplicate", Type: NodeTypeLLM},
			{Type: NodeTypeTool},
		},
	}

	err := Validate(definition)
	var validationErrors ValidationErrors
	if !errors.As(err, &validationErrors) {
		t.Fatalf("Validate() error type = %T, want ValidationErrors", err)
	}

	want := []ValidationError{
		{Code: CodeRequired, Field: "name"},
		{Code: CodeUnsupported, NodeID: "duplicate", Field: "type", Value: "unknown"},
		{Code: CodeUnknownDependency, NodeID: "duplicate", Field: "depends_on", Value: "missing"},
		{Code: CodeDuplicateDependency, NodeID: "duplicate", Field: "depends_on", Value: "missing"},
		{Code: CodeInvalid, NodeID: "duplicate", Field: "timeout"},
		{Code: CodeInvalid, NodeID: "duplicate", Field: "retry.max_attempts"},
		{Code: CodeInvalid, NodeID: "duplicate", Field: "retry.backoff"},
		{Code: CodeDuplicate, NodeID: "duplicate", Field: "id", Value: "duplicate"},
		{Code: CodeRequired, Field: "nodes[2].id"},
		{Code: CodeRequired, Field: "nodes[2].tool"},
	}

	if !reflect.DeepEqual([]ValidationError(validationErrors), want) {
		t.Fatalf("Validate() errors:\n got: %#v\nwant: %#v", validationErrors, want)
	}
}

func TestValidateRejectsEmptyNodeList(t *testing.T) {
	t.Parallel()

	err := Validate(Definition{Name: "empty"})
	var validationErrors ValidationErrors
	if !errors.As(err, &validationErrors) {
		t.Fatalf("Validate() error type = %T, want ValidationErrors", err)
	}
	if len(validationErrors) != 1 || validationErrors[0].Field != "nodes" || validationErrors[0].Code != CodeRequired {
		t.Fatalf("Validate() errors = %#v, want required nodes error", validationErrors)
	}
}

func TestValidationErrorsSupportErrorsIs(t *testing.T) {
	t.Parallel()

	err := Validate(Definition{Name: "invalid", Nodes: []Node{{ID: "node", Type: NodeType("bad")}}})
	if !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("errors.Is(%v, ErrInvalidDefinition) = false, want true", err)
	}
}

func TestValidateRequiresHTTPURL(t *testing.T) {
	t.Parallel()

	err := Validate(Definition{Name: "http", Nodes: []Node{{ID: "request", Type: NodeTypeHTTP}}})
	var validationErrors ValidationErrors
	if !errors.As(err, &validationErrors) {
		t.Fatalf("Validate() error type = %T, want ValidationErrors", err)
	}
	if len(validationErrors) != 1 || validationErrors[0].NodeID != "request" || validationErrors[0].Field != "url" {
		t.Fatalf("Validate() errors = %#v, want required HTTP URL", validationErrors)
	}
}

func TestValidateRejectsUnsupportedExecutionPolicy(t *testing.T) {
	t.Parallel()
	err := Validate(Definition{Name: "invalid-policy", Nodes: []Node{{
		ID: "answer", Type: NodeTypeLLM, ExecutionPolicy: ExecutionPolicy("exactly_once"),
	}}})
	var validationErrors ValidationErrors
	if !errors.As(err, &validationErrors) || len(validationErrors) != 1 {
		t.Fatalf("Validate() error = %#v", err)
	}
	if validationErrors[0].Code != CodeUnsupported || validationErrors[0].Field != "execution_policy" {
		t.Fatalf("validation error = %#v", validationErrors[0])
	}
}

func TestValidateRejectsInvalidInputBindings(t *testing.T) {
	t.Parallel()
	definition := Definition{Name: "bindings", Input: map[string]string{"topic": "string"}, Nodes: []Node{
		{ID: "source", Type: NodeTypeLLM},
		{ID: "target", Type: NodeTypeLLM, Inputs: map[string]InputBinding{
			"":           {From: "workflow.topic"},
			"empty":      {},
			"indirect":   {From: "dependencies.source.value"},
			"root":       {From: "other.value"},
			"undeclared": {From: "workflow.missing"},
			"bad_type":   {From: "workflow.topic", Type: "text"},
			"short_path": {From: "workflow"},
		}},
	}}
	err := Validate(definition)
	var validationErrors ValidationErrors
	if !errors.As(err, &validationErrors) {
		t.Fatalf("Validate() error type = %T, want ValidationErrors", err)
	}
	fields := make([]string, 0, len(validationErrors))
	for _, validationError := range validationErrors {
		fields = append(fields, validationError.Field)
	}
	want := []string{"inputs.", "inputs.bad_type.type", "inputs.empty.from", "inputs.indirect.from", "inputs.root.from", "inputs.short_path.from", "inputs.undeclared.from"}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("binding error fields = %#v, want %#v", fields, want)
	}
}

func validDefinition() Definition {
	return Definition{
		Name: "research-workflow",
		Nodes: []Node{
			{ID: "search", Type: NodeTypeTool, Tool: "web_search"},
			{
				ID:        "summarize",
				Type:      NodeTypeLLM,
				DependsOn: []string{"search"},
				Timeout:   30 * time.Second,
				Retry: RetryPolicy{
					MaxAttempts: 3,
					Backoff:     500 * time.Millisecond,
				},
			},
		},
	}
}
