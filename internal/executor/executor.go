// Package executor 提供节点执行器及其注册表，封装外部调用细节。
package executor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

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
	OnDelta           func(string)
	Node              workflow.Node
	Inputs            map[string]any
	WorkflowInput     map[string]any
	DependencyOutputs map[string]any
	// IdempotencyKey is stable for a logical node execution and must not change per attempt.
	IdempotencyKey string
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

// SupportsIdempotency reports whether the registered adapter can propagate a
// stable key for this node's external side effect.
func (registry *Registry) SupportsIdempotency(node workflow.Node) bool {
	if node.ExecutionPolicy != workflow.ExecutionPolicyIdempotent {
		return false
	}
	return node.Type == workflow.NodeTypeHTTP && node.IdempotencyHeader != ""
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

// PreparedAttempt carries an admitted operation and its cleanup.
type PreparedAttempt struct {
	Execute func(context.Context, func(string)) (Result, error)
	Release func()
}

type admissionExecutor interface {
	requiresAdmission() bool
	prepare(Request) (*PreparedAttempt, time.Time, error)
}

// Admission exposes preflight preparation only for adapters with quotas enabled.
func (registry *Registry) Admission(nodeType workflow.NodeType) func(Request) (*PreparedAttempt, time.Time, error) {
	registry.mu.RLock()
	adapter, ok := registry.executors[nodeType].(admissionExecutor)
	registry.mu.RUnlock()
	if !ok || !adapter.requiresAdmission() {
		return nil
	}
	return adapter.prepare
}
