package workflow

import (
	"errors"
	"testing"
)

func TestValidateInputAcceptsSupportedTypes(t *testing.T) {
	t.Parallel()
	definition := Definition{Input: map[string]string{
		"array": "array", "boolean": "boolean", "integer": "integer",
		"number": "number", "object": "object", "string": "string",
	}}
	input := map[string]any{
		"array": []any{"value"}, "boolean": true, "integer": float64(3),
		"number": 3.5, "object": map[string]any{"key": "value"}, "string": "value",
	}
	if err := ValidateInput(definition, input); err != nil {
		t.Fatalf("ValidateInput() error = %v", err)
	}
}

func TestValidateInputReportsDeterministicProblems(t *testing.T) {
	t.Parallel()
	definition := Definition{Input: map[string]string{"count": "integer", "query": "string"}}
	err := ValidateInput(definition, map[string]any{"count": "three", "extra": true})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ValidateInput() error = %v", err)
	}
	errorsList, ok := err.(InputValidationErrors)
	if !ok || len(errorsList) != 3 {
		t.Fatalf("ValidateInput() errors = %#v", err)
	}
	if errorsList[0].Field != "count" || errorsList[1].Field != "query" || errorsList[2].Field != "extra" {
		t.Fatalf("ValidateInput() order = %#v", errorsList)
	}
}
