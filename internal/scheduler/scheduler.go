package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
)

var ErrSchedulerStalled = errors.New("scheduler stalled")

// Config contains the resource bounds for one Scheduler.
type Config struct {
	MaxParallelism int
	QueueCapacity  int
}

// Scheduler coordinates DAG state and delegates side effects to registered executors.
type Scheduler struct {
	registry *executor.Registry
	config   Config
}

// RunResult contains the terminal state and successful node outputs produced so far.
type RunResult struct {
	State     workflowruntime.Snapshot
	Outputs   map[string]any
	Usage     executor.Usage
	NodeUsage map[string]executor.Usage
}

type executionResults struct {
	outputs   map[string]any
	usage     executor.Usage
	nodeUsage map[string]executor.Usage
}

// NodeExecutionError identifies the node that caused a run to fail.
type NodeExecutionError struct {
	NodeID string
	Err    error
}

func (executionError NodeExecutionError) Error() string {
	return fmt.Sprintf("execute node %q: %v", executionError.NodeID, executionError.Err)
}

func (executionError NodeExecutionError) Unwrap() error {
	return executionError.Err
}

// New creates a scheduler with explicit concurrency and queue bounds.
func New(registry *executor.Registry, config Config) (*Scheduler, error) {
	if registry == nil {
		return nil, errors.New("scheduler: executor registry is required")
	}
	if config.MaxParallelism <= 0 {
		return nil, errors.New("scheduler: max parallelism must be positive")
	}
	if config.QueueCapacity < 0 {
		return nil, errors.New("scheduler: queue capacity cannot be negative")
	}
	return &Scheduler{registry: registry, config: config}, nil
}

type schedulerEvent struct {
	nodeID     string
	completion Completion
	retryReady bool
}

// Run executes a compiled graph to a terminal runtime snapshot.
func (scheduler *Scheduler) Run(ctx context.Context, graph *dag.Graph, inputs map[string]any) (RunResult, error) {
	if ctx == nil {
		return RunResult{}, errors.New("scheduler: context is required")
	}
	if graph == nil {
		return RunResult{}, errors.New("scheduler: graph is required")
	}

	state, err := workflowruntime.NewState(graph.TopologicalOrder())
	if err != nil {
		return RunResult{}, err
	}
	results := executionResults{outputs: make(map[string]any, graph.Len()), nodeUsage: make(map[string]executor.Usage, graph.Len())}
	if err := state.TransitionRun(workflowruntime.RunRunning); err != nil {
		return resultSnapshot(state, results), err
	}

	runCtx, cancel := context.WithCancel(ctx)
	pool, err := NewPool(runCtx, scheduler.config.MaxParallelism, scheduler.config.QueueCapacity)
	if err != nil {
		cancel()
		return resultSnapshot(state, results), err
	}
	defer func() {
		cancel()
		pool.Close()
	}()

	remainingDependencies := make(map[string]int, graph.Len())
	for _, nodeID := range graph.TopologicalOrder() {
		remainingDependencies[nodeID] = len(graph.Dependencies(nodeID))
	}

	ready := graph.Roots()
	for _, nodeID := range ready {
		if err := state.TransitionNode(nodeID, workflowruntime.NodeReady); err != nil {
			return failRun(state, results, err)
		}
	}

	events := make(chan schedulerEvent, scheduler.config.MaxParallelism*2+1)
	inFlight := 0
	waitingRetries := 0
	completed := 0

	for {
		if ctx.Err() != nil {
			return cancelRun(state, results, ctx.Err())
		}

		for len(ready) > 0 && inFlight < scheduler.config.MaxParallelism {
			nodeID := ready[0]
			ready = ready[1:]
			resolvedInput := resolveInput(inputs, graph.Dependencies(nodeID), results.outputs)
			if err := scheduler.dispatch(runCtx, pool, state, graph, nodeID, resolvedInput, events); err != nil {
				if ctx.Err() != nil {
					return cancelRun(state, results, ctx.Err())
				}
				return failNode(state, results, nodeID, err)
			}
			inFlight++
		}

		if completed == graph.Len() {
			if ctx.Err() != nil {
				return cancelRun(state, results, ctx.Err())
			}
			if err := state.TransitionRun(workflowruntime.RunSuccess); err != nil {
				return resultSnapshot(state, results), err
			}
			return resultSnapshot(state, results), nil
		}
		if inFlight == 0 && waitingRetries == 0 && len(ready) == 0 {
			return failRun(state, results, ErrSchedulerStalled)
		}

		select {
		case <-ctx.Done():
			return cancelRun(state, results, ctx.Err())
		case event := <-events:
			if event.retryReady {
				waitingRetries--
				ready = append(ready, event.nodeID)
				continue
			}

			inFlight--
			if event.completion.Err != nil {
				if ctx.Err() != nil {
					return cancelRun(state, results, ctx.Err())
				}
				node, _ := graph.Node(event.nodeID)
				attemptCount := len(state.Snapshot().Nodes[event.nodeID].Attempts)
				if executor.IsRetryable(event.completion.Err) && attemptCount < maxAttempts(node.Retry.MaxAttempts) {
					if err := state.TransitionNode(event.nodeID, workflowruntime.NodeRetrying); err != nil {
						return failRun(state, results, err)
					}
					waitingRetries++
					scheduleRetry(runCtx, event.nodeID, node.Retry.Backoff, events)
					continue
				}
				return failNode(state, results, event.nodeID, event.completion.Err)
			}

			if err := state.TransitionNode(event.nodeID, workflowruntime.NodeSuccess); err != nil {
				return failRun(state, results, err)
			}
			results.outputs[event.nodeID] = event.completion.Result.Output
			results.nodeUsage[event.nodeID] = event.completion.Result.Usage
			addUsage(&results.usage, event.completion.Result.Usage)
			completed++
			for _, dependentID := range graph.Dependents(event.nodeID) {
				remainingDependencies[dependentID]--
				if remainingDependencies[dependentID] == 0 {
					if err := state.TransitionNode(dependentID, workflowruntime.NodeReady); err != nil {
						return failRun(state, results, err)
					}
					ready = append(ready, dependentID)
				}
			}
		}
	}
}

func (scheduler *Scheduler) dispatch(
	ctx context.Context,
	pool *Pool,
	state *workflowruntime.State,
	graph *dag.Graph,
	nodeID string,
	resolvedInput executor.Request,
	events chan<- schedulerEvent,
) error {
	node, exists := graph.Node(nodeID)
	if !exists {
		return fmt.Errorf("scheduler: graph node %q not found", nodeID)
	}
	if err := state.TransitionNode(nodeID, workflowruntime.NodeRunning); err != nil {
		return err
	}
	future, err := pool.Submit(ctx, Task{
		ID: nodeID,
		Execute: func(taskContext context.Context) (executor.Result, error) {
			if node.Timeout > 0 {
				var cancel context.CancelFunc
				taskContext, cancel = context.WithTimeout(taskContext, node.Timeout)
				defer cancel()
			}
			resolvedInput.Node = node
			return scheduler.registry.Execute(taskContext, resolvedInput)
		},
	})
	if err != nil {
		return err
	}
	go func() {
		select {
		case completion := <-future:
			events <- schedulerEvent{nodeID: nodeID, completion: completion}
		case <-ctx.Done():
		}
	}()
	return nil
}

func scheduleRetry(ctx context.Context, nodeID string, backoff time.Duration, events chan<- schedulerEvent) {
	go func() {
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-timer.C:
			events <- schedulerEvent{nodeID: nodeID, retryReady: true}
		case <-ctx.Done():
		}
	}()
}

func maxAttempts(configured int) int {
	if configured <= 0 {
		return 1
	}
	return configured
}

func cancelRun(state *workflowruntime.State, results executionResults, cause error) (RunResult, error) {
	if err := state.TransitionRun(workflowruntime.RunCancelled); err != nil {
		return resultSnapshot(state, results), errors.Join(cause, err)
	}
	return resultSnapshot(state, results), cause
}

func failNode(state *workflowruntime.State, results executionResults, nodeID string, cause error) (RunResult, error) {
	if err := state.TransitionNode(nodeID, workflowruntime.NodeFailed); err != nil {
		return failRun(state, results, errors.Join(cause, err))
	}
	snapshot, err := failRun(state, results, NodeExecutionError{NodeID: nodeID, Err: cause})
	return snapshot, err
}

func failRun(state *workflowruntime.State, results executionResults, cause error) (RunResult, error) {
	if err := state.TransitionRun(workflowruntime.RunFailed); err != nil {
		return resultSnapshot(state, results), errors.Join(cause, err)
	}
	return resultSnapshot(state, results), cause
}

func resolveInput(workflowInput map[string]any, dependencies []string, outputs map[string]any) executor.Request {
	inputCopy := make(map[string]any, len(workflowInput))
	for key, value := range workflowInput {
		inputCopy[key] = value
	}
	dependencyOutputs := make(map[string]any, len(dependencies))
	for _, dependency := range dependencies {
		dependencyOutputs[dependency] = outputs[dependency]
	}
	return executor.Request{WorkflowInput: inputCopy, DependencyOutputs: dependencyOutputs}
}

func resultSnapshot(state *workflowruntime.State, results executionResults) RunResult {
	outputCopy := make(map[string]any, len(results.outputs))
	for nodeID, output := range results.outputs {
		outputCopy[nodeID] = output
	}
	usageCopy := make(map[string]executor.Usage, len(results.nodeUsage))
	for nodeID, usage := range results.nodeUsage {
		usageCopy[nodeID] = usage
	}
	return RunResult{State: state.Snapshot(), Outputs: outputCopy, Usage: results.usage, NodeUsage: usageCopy}
}

func addUsage(total *executor.Usage, usage executor.Usage) {
	total.InputTokens += usage.InputTokens
	total.OutputTokens += usage.OutputTokens
	total.CachedInputTokens += usage.CachedInputTokens
	total.ReasoningTokens += usage.ReasoningTokens
}
