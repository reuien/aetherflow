package executor

import (
	"context"
	"errors"
	"testing"

	"github.com/reuien/aetherflow/internal/workflow"
)

func TestRegistryDispatchesByNodeType(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	want := Result{Output: "answer", Usage: Usage{InputTokens: 10, OutputTokens: 4}}
	if err := registry.Register(workflow.NodeTypeLLM, ExecutorFunc(func(context.Context, Request) (Result, error) {
		return want, nil
	})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	got, err := registry.Execute(context.Background(), Request{Node: workflow.Node{ID: "answer", Type: workflow.NodeTypeLLM}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got != want {
		t.Fatalf("Execute() = %+v, want %+v", got, want)
	}
}

func TestRegistryRejectsInvalidRegistrations(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	executor := ExecutorFunc(func(context.Context, Request) (Result, error) { return Result{}, nil })

	if err := registry.Register("", executor); err == nil {
		t.Fatal("Register() empty type error = nil")
	}
	if err := registry.Register(workflow.NodeTypeLLM, nil); err == nil {
		t.Fatal("Register() nil executor error = nil")
	}
	if err := registry.Register(workflow.NodeTypeLLM, executor); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := registry.Register(workflow.NodeTypeLLM, executor); !errors.Is(err, ErrExecutorRegistered) {
		t.Fatalf("duplicate Register() error = %v, want ErrExecutorRegistered", err)
	}
}

func TestRegistryReportsMissingExecutor(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry().Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeHTTP}})
	if !errors.Is(err, ErrExecutorNotFound) {
		t.Fatalf("Execute() error = %v, want ErrExecutorNotFound", err)
	}
}

func TestRetryableErrorsAreExplicit(t *testing.T) {
	t.Parallel()

	permanent := errors.New("permanent")
	if IsRetryable(permanent) {
		t.Fatal("plain error marked retryable")
	}
	retryable := Retryable(permanent)
	if !IsRetryable(retryable) {
		t.Fatal("Retryable() error not marked retryable")
	}
	if !errors.Is(retryable, permanent) {
		t.Fatal("Retryable() did not preserve wrapped error")
	}
}
