package executor

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrExecutorNotFound   = errors.New("executor not found")
	ErrExecutorRegistered = errors.New("executor already registered")
)

type retryableError struct {
	err error
}

func (retryable retryableError) Error() string {
	return retryable.err.Error()
}

func (retryable retryableError) Unwrap() error {
	return retryable.err
}

func (retryable retryableError) Retryable() bool {
	return true
}

// Retryable marks an error as safe for policy-controlled retry.
func Retryable(err error) error {
	if err == nil {
		return nil
	}
	return retryableError{err: err}
}

// IsRetryable reports whether an error explicitly permits retry.
func IsRetryable(err error) bool {
	var retryable interface{ Retryable() bool }
	return errors.As(err, &retryable) && retryable.Retryable()
}

// Request contains the immutable node definition and resolved inputs for one attempt.
type Request struct {
	Node              workflow.Node
	WorkflowInput     map[string]any
	DependencyOutputs map[string]any
}

// Usage records provider-neutral resource consumption.
type Usage struct {
	InputTokens       int64 `json:"input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	CachedInputTokens int64 `json:"cached_input_tokens"`
	ReasoningTokens   int64 `json:"reasoning_tokens"`
}

// Result is the provider-neutral outcome of a successful node attempt.
type Result struct {
	Output any
	Usage  Usage
}

// Executor performs one node attempt and must honor context cancellation.
type Executor interface {
	Execute(context.Context, Request) (Result, error)
}

// ExecutorFunc adapts a function to Executor.
type ExecutorFunc func(context.Context, Request) (Result, error)

func (executor ExecutorFunc) Execute(ctx context.Context, request Request) (Result, error) {
	return executor(ctx, request)
}

// Registry maps node types to their execution adapters.
type Registry struct {
	mu        sync.RWMutex
	executors map[workflow.NodeType]Executor
}

func NewRegistry() *Registry {
	return &Registry{executors: make(map[workflow.NodeType]Executor)}
}

// Register installs exactly one executor for a node type.
func (registry *Registry) Register(nodeType workflow.NodeType, executor Executor) error {
	if nodeType == "" {
		return errors.New("executor: node type is required")
	}
	if executor == nil {
		return errors.New("executor: executor is required")
	}

	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.executors[nodeType]; exists {
		return fmt.Errorf("%w: %s", ErrExecutorRegistered, nodeType)
	}
	registry.executors[nodeType] = executor
	return nil
}

// Execute dispatches a request to the executor registered for its node type.
func (registry *Registry) Execute(ctx context.Context, request Request) (Result, error) {
	registry.mu.RLock()
	executor, exists := registry.executors[request.Node.Type]
	registry.mu.RUnlock()
	if !exists {
		return Result{}, fmt.Errorf("%w: %s", ErrExecutorNotFound, request.Node.Type)
	}
	return executor.Execute(ctx, request)
}
