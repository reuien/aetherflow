// Package scheduler 根据节点依赖安排执行，并控制并发、重试和取消。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrSchedulerStalled = errors.New("scheduler stalled")
	ErrCheckpoint       = errors.New("runtime checkpoint failed")
)

// Config contains the resource bounds for one Scheduler.
type Config struct {
	MaxParallelism int
	QueueCapacity  int
	QuotaWait      time.Duration
}

// Scheduler coordinates DAG state and delegates side effects to registered executors.
type Scheduler struct {
	shared   *fairPool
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

// ResumeState is the durable runtime view used to start the existing scheduler
// after reconstruction. Completed nodes are never dispatched again.
type ResumeState struct {
	Snapshot          workflowruntime.Snapshot
	Outputs           map[string]any
	Usage             executor.Usage
	NodeUsage         map[string]executor.Usage
	CheckpointVersion map[string]int64
	Attempts          map[string][]workflowruntime.Attempt
	QuotaDelays       map[string]workflowruntime.QuotaDelay
	LateStarts        map[string]ResumeAttemptStarter
}

// ResumeAttemptStarter durably authorizes an interrupted node after admission.
type ResumeAttemptStarter func(context.Context, int64) ([]workflowruntime.Attempt, int64, error)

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

type quotaDelay struct {
	nodeID string
	wake   time.Time
}

type schedulerEvent struct {
	nodeID     string
	completion Completion
	retryReady bool
}

// Run executes a compiled graph to a terminal runtime snapshot.
func (scheduler *Scheduler) Run(ctx context.Context, graph *dag.Graph, inputs map[string]any) (RunResult, error) {
	return scheduler.RunWithEvents(ctx, "", graph, inputs, nil)
}

// RunWithEvents executes a graph and synchronously emits recovery-critical node events.
func (scheduler *Scheduler) RunWithEvents(ctx context.Context, runID string, graph *dag.Graph, inputs map[string]any, sink workflowruntime.RuntimeEventSink) (RunResult, error) {
	return scheduler.runWithEvents(ctx, runID, graph, inputs, sink, nil)
}

// RunWithResume reuses the normal scheduler with reconstructed durable state.
func (scheduler *Scheduler) RunWithResume(ctx context.Context, runID string, graph *dag.Graph, inputs map[string]any, resume ResumeState, sink workflowruntime.RuntimeEventSink) (RunResult, error) {
	return scheduler.runWithEvents(ctx, runID, graph, inputs, sink, &resume)
}

func (scheduler *Scheduler) runWithEvents(ctx context.Context, runID string, graph *dag.Graph, inputs map[string]any, sink workflowruntime.RuntimeEventSink, resume *ResumeState) (out RunResult, failure error) {
	if ctx == nil {
		return RunResult{}, errors.New("scheduler: context is required")
	}
	if graph == nil {
		return RunResult{}, errors.New("scheduler: graph is required")
	}

	for _, id := range graph.Roots() {
		n, _ := graph.Node(id)
		if n.Type == workflow.NodeTypeStart {
			var err error
			inputs, err = workflow.ApplyDefaults(n, inputs)
			if err != nil {
				return RunResult{}, err
			}
			break
		}
	}
	if resume != nil && resume.Snapshot.Status != workflowruntime.RunRunning {
		resume.Snapshot.Status = workflowruntime.RunRunning
	}
	var state *workflowruntime.State
	var err error
	if resume == nil {
		state, err = workflowruntime.NewState(graph.TopologicalOrder())
	} else {
		state, err = workflowruntime.NewStateFromSnapshot(resume.Snapshot, graph.TopologicalOrder())
	}
	if err != nil {
		return RunResult{}, err
	}
	results := executionResults{outputs: make(map[string]any, graph.Len()), nodeUsage: make(map[string]executor.Usage, graph.Len())}
	if resume != nil {
		for nodeID, output := range resume.Outputs {
			results.outputs[nodeID] = output
		}
		results.usage = resume.Usage
		for nodeID, usage := range resume.NodeUsage {
			results.nodeUsage[nodeID] = usage
		}
	} else if err := state.TransitionRun(workflowruntime.RunRunning); err != nil {
		return resultSnapshot(state, results), err
	}

	runCtx, cancel := context.WithCancel(ctx)
	if scheduler.shared != nil {
		// Pool shutdown must interrupt the event loop as well as task execution.
		ctx = runCtx
	}
	pool, err := scheduler.openPool(runCtx, cancel)
	if err != nil {
		cancel()
		return resultSnapshot(state, results), err
	}
	var quotaTimer *time.Timer
	defer func() {
		cancel()
		if quotaTimer != nil {
			quotaTimer.Stop()
		}
		pool.Close()
	}()

	remainingDependencies := make(map[string]int, graph.Len())
	for _, nodeID := range graph.TopologicalOrder() {
		remainingDependencies[nodeID] = len(graph.Dependencies(nodeID))
	}

	// Fresh shared runs have only pending nodes. Avoid materializing an
	// entire snapshot and scanning all nodes twice just to find roots.
	var initialNodes map[string]workflowruntime.NodeSnapshot
	var settledOrder, readyOrder []string
	if scheduler.shared != nil && resume == nil {
		readyOrder = graph.Roots()
	} else {
		initialNodes = state.Snapshot().Nodes
		settledOrder = graph.TopologicalOrder()
		readyOrder = settledOrder
	}
	skipped := make(map[string]bool)
	ready := make([]string, 0, graph.Len())
	completed := 0
	var delayed []quotaDelay
	var quotaDeadlines map[string]time.Time
	if scheduler.config.QuotaWait > 0 || (resume != nil && len(resume.QuotaDelays) > 0) {
		quotaDeadlines = make(map[string]time.Time)
	}
	for _, nodeID := range settledOrder {
		status := initialNodes[nodeID].Status
		if status == workflowruntime.NodeSkipped {
			skipped[nodeID] = true
			delete(results.outputs, nodeID)
		}
		if status == workflowruntime.NodeSuccess || status == workflowruntime.NodeSkipped {
			completed++
			for _, dependentID := range graph.Dependents(nodeID) {
				remainingDependencies[dependentID]--
			}
		}
	}
	for _, nodeID := range readyOrder {
		status := workflowruntime.NodePending
		if initialNodes != nil {
			status = initialNodes[nodeID].Status
		}
		if (status == workflowruntime.NodePending || status == workflowruntime.NodeReady) && remainingDependencies[nodeID] == 0 {
			if status == workflowruntime.NodePending {
				if err := state.TransitionNode(nodeID, workflowruntime.NodeReady); err != nil {
					return failRun(state, results, err)
				}
			}
			if resume != nil {
				if delay, ok := resume.QuotaDelays[nodeID]; ok {
					quotaDeadlines[nodeID] = delay.Deadline
					if delay.NotBefore.After(time.Now()) {
						delayed = append(delayed, quotaDelay{nodeID: nodeID, wake: delay.NotBefore})
						continue
					}
				}
			}
			ready = append(ready, nodeID)
		}
	}

	events := make(chan schedulerEvent, scheduler.config.MaxParallelism*2+1)
	var checkpointVersions map[string]int64
	var startedAt map[string]time.Time
	var checkpointAttempts map[string][]workflowruntime.Attempt
	defer func() {
		for id, attempts := range checkpointAttempts {
			v, ok := out.State.Nodes[id]
			if !ok || len(attempts) == 0 {
				continue
			}
			if attempts[len(attempts)-1].Status == workflowruntime.NodeRunning && v.Status != workflowruntime.NodeRunning {
				continue
			}
			v.Attempts = cloneAttempts(attempts)
			out.State.Nodes[id] = v
		}
		if failure != nil {
			var ne NodeExecutionError
			var n workflow.Node
			if errors.As(failure, &ne) {
				n, _ = graph.Node(ne.NodeID)
			}
			if out.State.Diagnostic == nil || errors.Is(failure, ErrCheckpoint) {
				out.State.Diagnostic = Diagnose(failure, n, runID)
			}
			if v := out.State.Nodes[n.ID]; len(v.Attempts) > 0 && !errors.Is(failure, ErrCheckpoint) {
				if d := v.Attempts[len(v.Attempts)-1].Diagnostic; d != nil && out.State.Diagnostic.Stage != "admission" && !errors.Is(failure, errBinding) {
					out.State.Diagnostic = d
				}
			}
		}
	}()
	if sink != nil {
		checkpointVersions = make(map[string]int64, graph.Len())
		startedAt = make(map[string]time.Time, graph.Len())
		checkpointAttempts = make(map[string][]workflowruntime.Attempt, graph.Len())
		if resume != nil {
			for nodeID, version := range resume.CheckpointVersion {
				checkpointVersions[nodeID] = version
			}
			for nodeID, attempts := range resume.Attempts {
				checkpointAttempts[nodeID] = append([]workflowruntime.Attempt(nil), attempts...)
			}
		}
	}
	// Both successful and skipped nodes settle one dependency exactly once.
	complete := func(nodeID string) error {
		completed++
		for _, dependentID := range graph.Dependents(nodeID) {
			remainingDependencies[dependentID]--
			if remainingDependencies[dependentID] == 0 {
				if err := state.TransitionNode(dependentID, workflowruntime.NodeReady); err != nil {
					return err
				}
				ready = append(ready, dependentID)
			}
		}
		return nil
	}
	retryDeadlines := map[string]time.Time{}
	httpDeadlines := map[string]time.Time{}
	inFlight := 0
	waitingRetries := 0

	for {
		if ctx.Err() != nil {
			return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
		}

		for len(ready) > 0 && inFlight < scheduler.config.MaxParallelism {
			nodeID := ready[0]
			ready = ready[1:]
			node, _ := graph.Node(nodeID)
			active, selected, err := workflow.SelectedDependencies(node, results.outputs, skipped)
			if err != nil {
				return failRun(state, results, err)
			}
			if !selected {
				if ctx.Err() != nil {
					return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
				}
				now := time.Now().UTC()
				if err := emitNodeEvent(ctx, sink, checkpointVersions, workflowruntime.RuntimeEvent{
					Type: workflowruntime.EventNodeSkipped, Status: workflowruntime.NodeSkipped, RunID: runID, NodeID: nodeID, CompletedAt: &now,
				}); err != nil {
					return failRun(state, results, err)
				}
				if err := state.TransitionNode(nodeID, workflowruntime.NodeSkipped); err != nil {
					return failRun(state, results, err)
				}
				skipped[nodeID] = true
				if err := complete(nodeID); err != nil {
					return failRun(state, results, err)
				}
				continue
			}
			resolvedInput := resolveInput(inputs, active, results.outputs)
			deadline := quotaDeadlines[nodeID]
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				return expireQuota(ctx, runID, nodeID, state, results, sink, checkpointVersions, checkpointAttempts)
			}
			var prepared *executor.PreparedAttempt
			if scheduler.config.QuotaWait > 0 {
				if prepare := scheduler.registry.Admission(node.Type); prepare != nil {
					resolvedInput.Node = node
					if err := bindNodeRequest(runID, &resolvedInput); err != nil {
						return failRun(state, results, NodeExecutionError{NodeID: nodeID, Err: errors.Join(errBinding, err)})
					}
					var next time.Time
					prepared, next, err = prepare(resolvedInput)
					if err != nil {
						return failRun(state, results, NodeExecutionError{NodeID: nodeID, Err: err})
					}
					if prepared == nil {
						if deadline.IsZero() {
							deadline = time.Now().Add(scheduler.config.QuotaWait)
							quotaDeadlines[nodeID] = deadline
						}
						if deadline.Before(next) {
							next = deadline
						}
						if sink != nil {
							status := workflowruntime.NodeReady
							if attempts := checkpointAttempts[nodeID]; len(attempts) > 0 && attempts[len(attempts)-1].Status == workflowruntime.NodeFailed {
								status = workflowruntime.NodeRetrying
							}
							if err := emitNodeEvent(runCtx, sink, checkpointVersions, workflowruntime.RuntimeEvent{
								Type: workflowruntime.EventQuotaDeferred, RunID: runID, NodeID: nodeID, Status: status,
								Attempts: checkpointAttempts[nodeID], QuotaDelay: &workflowruntime.QuotaDelay{NotBefore: next.UTC(), Deadline: deadline.UTC()},
							}); err != nil {
								if ctx.Err() != nil {
									return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
								}
								return failRun(state, results, err)
							}
						}
						delayed = append(delayed, quotaDelay{nodeID: nodeID, wake: next})
						continue
					}
					if !deadline.IsZero() && !time.Now().Before(deadline) {
						prepared.Release()
						return expireQuota(ctx, runID, nodeID, state, results, sink, checkpointVersions, checkpointAttempts)
					}
				}
			}
			delete(quotaDeadlines, nodeID)
			var lateStart ResumeAttemptStarter
			if resume != nil {
				lateStart = resume.LateStarts[nodeID]
			}
			if node.Type == workflow.NodeTypeHTTP && node.Timeout > 0 && httpDeadlines[nodeID].IsZero() {
				httpDeadlines[nodeID] = time.Now().Add(node.Timeout)
			}
			if err := scheduler.dispatch(runCtx, runID, pool, state, graph, nodeID, resolvedInput, prepared, events, sink, checkpointVersions, startedAt, checkpointAttempts, resume != nil, lateStart, retryDeadlines[nodeID]); err != nil {
				if prepared != nil {
					prepared.Release()
				}
				if ctx.Err() != nil {
					return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
				}
				if errors.Is(err, ErrCheckpoint) {
					return failRun(state, results, err)
				}
				return failNode(ctx, runID, state, results, nodeID, err, &workflowruntime.Diagnostic{Code: "INPUT_BINDING", Stage: "bind", Message: "输入绑定失败", Hint: "检查输入变量与直接上游字段"}, executor.Result{}, sink, checkpointVersions, checkpointAttempts, startedAt[nodeID])
			}
			if lateStart != nil {
				delete(resume.LateStarts, nodeID)
			}
			inFlight++
		}

		if completed == graph.Len() {
			if ctx.Err() != nil {
				return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
			}
			if err := state.TransitionRun(workflowruntime.RunSuccess); err != nil {
				return resultSnapshot(state, results), err
			}
			if scheduler.shared != nil {
				// The event loop exclusively owns these maps. Once all nodes
				// have settled, transfer them without a second full-size copy.
				return RunResult{State: state.Snapshot(), Outputs: results.outputs, Usage: results.usage, NodeUsage: results.nodeUsage}, nil
			}
			return resultSnapshot(state, results), nil
		}
		if inFlight == 0 && waitingRetries == 0 && len(ready) == 0 && len(delayed) == 0 {
			return failRun(state, results, ErrSchedulerStalled)
		}

		var quotaWake <-chan time.Time
		if len(delayed) > 0 {
			next := delayed[0].wake
			for _, entry := range delayed[1:] {
				if entry.wake.Before(next) {
					next = entry.wake
				}
			}
			if quotaTimer == nil {
				quotaTimer = time.NewTimer(time.Until(next))
			} else {
				quotaTimer.Reset(time.Until(next))
			}
			quotaWake = quotaTimer.C
		}
		select {
		case <-ctx.Done():
			return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
		case <-quotaWake:
			now := time.Now()
			remaining := delayed[:0]
			for _, entry := range delayed {
				if entry.wake.After(now) {
					remaining = append(remaining, entry)
				} else {
					ready = append(ready, entry.nodeID)
				}
			}
			delayed = remaining
		case event := <-events:
			if event.retryReady {
				waitingRetries--
				ready = append(ready, event.nodeID)
				continue
			}

			inFlight--
			if event.completion.Err != nil {
				if ctx.Err() != nil {
					return cancelRun(context.WithoutCancel(ctx), runID, state, results, ctx.Err(), sink, checkpointVersions, checkpointAttempts)
				}
				node, _ := graph.Node(event.nodeID)
				attemptCount := state.AttemptCount(event.nodeID)
				diagnosis := Diagnose(event.completion.Err, node, runID)
				deadline := httpDeadlines[event.nodeID]
				if end, ok := runCtx.Deadline(); ok && (deadline.IsZero() || end.Before(deadline)) {
					deadline = end
				}
				if delay, retry := retryPlan(node, event.completion.Err, diagnosis, attemptCount, deadline); retry {
					if node.Type == workflow.NodeTypeHTTP && diagnosis.HTTPStatus == 503 {
						retryDeadlines[event.nodeID] = deadline
					}
					if err := state.TransitionNode(event.nodeID, workflowruntime.NodeRetrying); err != nil {
						return failRun(state, results, err)
					}
					if sink != nil {
						completedAt := time.Now().UTC()
						attempts := completeCheckpointAttempt(checkpointAttempts[event.nodeID], workflowruntime.NodeFailed, event.completion.Err.Error(), completedAt)
						attempts[len(attempts)-1].Diagnostic = diagnosis
						checkpointAttempts[event.nodeID] = attempts
						if err := emitNodeEvent(ctx, sink, checkpointVersions, workflowruntime.RuntimeEvent{
							Type: workflowruntime.EventAttemptFailed, RunID: runID, NodeID: event.nodeID,
							Status: workflowruntime.NodeRetrying, Attempts: attempts,
							Output: event.completion.Result.Output, Usage: event.completion.Result.Usage,
							Error: event.completion.Err.Error(), StartedAt: timePointer(startedAt[event.nodeID]), CompletedAt: &completedAt,
						}); err != nil {
							return failRun(state, results, err)
						}
					}
					waitingRetries++
					scheduleRetry(runCtx, event.nodeID, delay, events)
					continue
				}
				fallback, ok := executor.SourceFallback(node, event.completion.Err)
				if !ok {
					return failNode(ctx, runID, state, results, event.nodeID, event.completion.Err, diagnosis, event.completion.Result, sink, checkpointVersions, checkpointAttempts, startedAt[event.nodeID])
				}
				event.completion.Result = fallback
			}

			if sink != nil {
				completedAt := time.Now().UTC()
				attempts := completeCheckpointAttempt(checkpointAttempts[event.nodeID], workflowruntime.NodeSuccess, "", completedAt)
				if err := emitNodeEvent(ctx, sink, checkpointVersions, workflowruntime.RuntimeEvent{
					Type: workflowruntime.EventNodeSucceeded, RunID: runID, NodeID: event.nodeID,
					Status: workflowruntime.NodeSuccess, Attempts: attempts,
					Output: event.completion.Result.Output, Usage: event.completion.Result.Usage,
					StartedAt: timePointer(startedAt[event.nodeID]), CompletedAt: &completedAt,
				}); err != nil {
					return failRun(state, results, err)
				}
				checkpointAttempts[event.nodeID] = attempts
			}
			if err := state.TransitionNode(event.nodeID, workflowruntime.NodeSuccess); err != nil {
				return failRun(state, results, err)
			}
			results.outputs[event.nodeID] = event.completion.Result.Output
			results.nodeUsage[event.nodeID] = event.completion.Result.Usage
			addUsage(&results.usage, event.completion.Result.Usage)
			if err := complete(event.nodeID); err != nil {
				return failRun(state, results, err)
			}
		}
	}
}

func (scheduler *Scheduler) dispatch(
	ctx context.Context,
	runID string,
	pool runPool,
	state *workflowruntime.State,
	graph *dag.Graph,
	nodeID string,
	resolvedInput executor.Request,
	prepared *executor.PreparedAttempt,
	events chan<- schedulerEvent,
	sink workflowruntime.RuntimeEventSink,
	checkpointVersions map[string]int64,
	startedAt map[string]time.Time,
	checkpointAttempts map[string][]workflowruntime.Attempt,
	resuming bool,
	lateStart ResumeAttemptStarter,
	retryDeadline time.Time,
) error {
	node, exists := graph.Node(nodeID)
	if !exists {
		return fmt.Errorf("scheduler: graph node %q not found", nodeID)
	}
	if lateStart != nil {
		if sink == nil {
			return fmt.Errorf("%w: resumed node %s requires a checkpoint sink", ErrCheckpoint, nodeID)
		}
		authorized, version, err := lateStart(ctx, checkpointVersions[nodeID])
		if err != nil {
			return fmt.Errorf("%w: authorize resumed node %s: %v", ErrCheckpoint, nodeID, err)
		}
		checkpointAttempts[nodeID] = authorized
		checkpointVersions[nodeID] = version
	}
	if err := state.TransitionNode(nodeID, workflowruntime.NodeRunning); err != nil {
		return err
	}
	if sink != nil {
		started := time.Now().UTC()
		startedAt[nodeID] = started
		attempts := cloneAttempts(checkpointAttempts[nodeID])
		if !resuming || len(attempts) == 0 || (attempts[len(attempts)-1].Trigger != workflowruntime.AttemptResume || attempts[len(attempts)-1].Status != workflowruntime.NodeRunning) {
			attempts = append(attempts, workflowruntime.Attempt{
				Trigger: triggerFor(len(attempts)), Number: len(attempts) + 1, Status: workflowruntime.NodeRunning, StartedAt: &started,
			})
		}
		checkpointAttempts[nodeID] = attempts
		// SaveResumeAttempt already durably records the resumed RUNNING attempt.
		// Re-emitting AttemptStarted would be a duplicate state transition and
		// would violate the checkpoint state machine.
		if resuming && len(attempts) > 0 && attempts[len(attempts)-1].Trigger == workflowruntime.AttemptResume && attempts[len(attempts)-1].Status == workflowruntime.NodeRunning {
			startedAt[nodeID] = started
		} else if err := emitNodeEvent(ctx, sink, checkpointVersions, workflowruntime.RuntimeEvent{
			Type: workflowruntime.EventAttemptStarted, RunID: runID, NodeID: nodeID,
			Status: workflowruntime.NodeRunning, Attempts: attempts,
			StartedAt: &started,
		}); err != nil {
			return err
		}
	}
	resolvedInput.Node = node
	if prepared == nil {
		if err := bindNodeRequest(runID, &resolvedInput); err != nil {
			return err
		}
	}
	if executor.HasDeltaObserver(ctx) {
		attempt := 0
		if attempts := checkpointAttempts[nodeID]; len(attempts) > 0 {
			attempt = attempts[len(attempts)-1].Number
		} else {
			attempt = state.AttemptCount(nodeID)
		}
		resolvedInput.OnDelta = func(delta string) { executor.ObserveDelta(ctx, nodeID, attempt, delta) }
	}
	task := Task{ID: nodeID, Timeout: node.Timeout}
	var stopRelease func() bool
	if prepared == nil {
		task.Execute = func(taskContext context.Context) (executor.Result, error) {
			if !retryDeadline.IsZero() {
				bounded, cancel := context.WithDeadline(taskContext, retryDeadline)
				defer cancel()
				if err := bounded.Err(); err != nil {
					return executor.Result{}, err
				}
				taskContext = bounded
			}
			return scheduler.registry.Execute(taskContext, resolvedInput)
		}
	} else {
		stopRelease = context.AfterFunc(ctx, prepared.Release)
		onDelta := resolvedInput.OnDelta
		task.Execute = func(taskContext context.Context) (executor.Result, error) {
			defer stopRelease()
			defer prepared.Release()
			return prepared.Execute(taskContext, onDelta)
		}
	}
	if lane, ok := pool.(*runLane); ok {
		err := lane.forNode(node.Type).submit(sharedTask{queuedTask: queuedTask{ctx: ctx, task: task}, events: events})
		if err != nil && stopRelease != nil {
			stopRelease()
		}
		return err
	}
	future, err := pool.Submit(ctx, task)
	if err != nil {
		if stopRelease != nil {
			stopRelease()
		}
		return err
	}
	go func() {
		select {
		case completion := <-future:
			sendSchedulerEvent(ctx, events, schedulerEvent{nodeID: nodeID, completion: completion})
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
			sendSchedulerEvent(ctx, events, schedulerEvent{nodeID: nodeID, retryReady: true})
		case <-ctx.Done():
		}
	}()
}

func maxAttempts(configured int) int {
	if configured <= 0 {
		return 1
	}
	return min(configured, 100)
}

func cancelRun(ctx context.Context, runID string, state *workflowruntime.State, results executionResults, cause error, sink workflowruntime.RuntimeEventSink, versions map[string]int64, durableAttempts map[string][]workflowruntime.Attempt) (RunResult, error) {
	before := state.Snapshot()
	if err := state.TransitionRun(workflowruntime.RunCancelled); err != nil {
		return resultSnapshot(state, results), errors.Join(cause, err)
	}
	if sink == nil {
		return resultSnapshot(state, results), cause
	}
	after := state.Snapshot()
	completedAt := time.Now().UTC()
	for nodeID, node := range after.Nodes {
		if node.Status != workflowruntime.NodeCancelled || before.Nodes[nodeID].Status == workflowruntime.NodeCancelled {
			continue
		}
		attempts := durableAttempts[nodeID]
		if before.Nodes[nodeID].Status == workflowruntime.NodeRunning {
			attempts = completeCheckpointAttempt(attempts, workflowruntime.NodeCancelled, cause.Error(), completedAt)
			if len(attempts) > 0 {
				attempts[len(attempts)-1].Diagnostic = Diagnose(cause, workflow.Node{}, runID)
			}
			durableAttempts[nodeID] = attempts
		}
		if err := emitNodeEvent(ctx, sink, versions, workflowruntime.RuntimeEvent{
			Type: workflowruntime.EventNodeCancelled, RunID: runID, NodeID: nodeID,
			Status: node.Status, Attempts: attempts, Error: cause.Error(), CompletedAt: &completedAt,
		}); err != nil {
			return resultSnapshot(state, results), errors.Join(cause, err)
		}
	}
	return resultSnapshot(state, results), cause
}

func expireQuota(ctx context.Context, runID, nodeID string, state *workflowruntime.State, results executionResults, sink workflowruntime.RuntimeEventSink, versions map[string]int64, attempts map[string][]workflowruntime.Attempt) (RunResult, error) {
	cause := NodeExecutionError{NodeID: nodeID, Err: errors.New("model quota wait expired")}
	if err := state.TransitionNode(nodeID, workflowruntime.NodeFailed); err != nil {
		return failRun(state, results, errors.Join(cause, err))
	}
	if sink != nil {
		completed := time.Now().UTC()
		if err := emitNodeEvent(ctx, sink, versions, workflowruntime.RuntimeEvent{
			Type: workflowruntime.EventQuotaExpired, RunID: runID, NodeID: nodeID,
			Status: workflowruntime.NodeFailed, Attempts: attempts[nodeID], Error: cause.Err.Error(), CompletedAt: &completed,
		}); err != nil {
			return failRun(state, results, err)
		}
	}
	return failRun(state, results, cause)
}

func failNode(ctx context.Context, runID string, state *workflowruntime.State, results executionResults, nodeID string, cause error, diagnosis *workflowruntime.Diagnostic, result executor.Result, sink workflowruntime.RuntimeEventSink, versions map[string]int64, durableAttempts map[string][]workflowruntime.Attempt, startedAt time.Time) (RunResult, error) {
	if err := state.TransitionNode(nodeID, workflowruntime.NodeFailed); err != nil {
		return failRun(state, results, errors.Join(cause, err))
	}
	if sink != nil {
		completedAt := time.Now().UTC()
		attempts := completeCheckpointAttempt(durableAttempts[nodeID], workflowruntime.NodeFailed, cause.Error(), completedAt)
		if len(attempts) > 0 {
			attempts[len(attempts)-1].Diagnostic = diagnosis
		}
		durableAttempts[nodeID] = attempts
		if err := emitNodeEvent(ctx, sink, versions, workflowruntime.RuntimeEvent{
			Type: workflowruntime.EventNodeFailed, RunID: runID, NodeID: nodeID,
			Status: workflowruntime.NodeFailed, Attempts: attempts,
			Output: result.Output, Usage: result.Usage, Error: cause.Error(),
			StartedAt: timePointer(startedAt), CompletedAt: &completedAt,
		}); err != nil {
			cause = errors.Join(cause, err)
		}
	}
	snapshot, err := failRun(state, results, NodeExecutionError{NodeID: nodeID, Err: cause})
	snapshot.State.Diagnostic = diagnosis
	return snapshot, err
}

func emitNodeEvent(ctx context.Context, sink workflowruntime.RuntimeEventSink, versions map[string]int64, event workflowruntime.RuntimeEvent) error {
	if sink == nil {
		return nil
	}
	event.ExpectedVersion = versions[event.NodeID]
	if err := sink.Handle(ctx, event); err != nil {
		return fmt.Errorf("%w: %s %s: %v", ErrCheckpoint, event.NodeID, event.Type, err)
	}
	versions[event.NodeID]++
	return nil
}

func timePointer(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func completeCheckpointAttempt(attempts []workflowruntime.Attempt, status workflowruntime.NodeStatus, message string, completedAt time.Time) []workflowruntime.Attempt {
	completed := cloneAttempts(attempts)
	if len(completed) == 0 {
		return completed
	}
	completed[len(completed)-1].Status = status
	completed[len(completed)-1].Error = message
	last := &completed[len(completed)-1]
	last.CompletedAt = &completedAt
	if last.StartedAt != nil {
		last.DurationMS = max(0, completedAt.Sub(*last.StartedAt).Milliseconds())
	}
	return completed
}

func cloneAttempts(attempts []workflowruntime.Attempt) []workflowruntime.Attempt {
	return append([]workflowruntime.Attempt(nil), attempts...)
}

func failRun(state *workflowruntime.State, results executionResults, cause error) (RunResult, error) {
	if err := state.TransitionRun(workflowruntime.RunFailed); err != nil {
		return resultSnapshot(state, results), errors.Join(cause, err)
	}
	return resultSnapshot(state, results), cause
}

func bindNodeRequest(runID string, request *executor.Request) error {
	inputs, err := workflow.ResolveNodeInputs(request.Node, request.WorkflowInput, request.DependencyOutputs)
	if err != nil {
		return err
	}
	node, err := workflow.ResolveVariables(request.Node, request.WorkflowInput, request.DependencyOutputs)
	if err != nil {
		return err
	}
	request.Node = node
	request.Inputs = inputs
	if runID != "" {
		request.IdempotencyKey = workflow.StableNodeExecutionKey(runID, request.Node.ID, 0)
	}
	return nil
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

// sendSchedulerEvent must remain cancellable even after a timer or completion
// becomes ready: a run may already have returned and stopped draining events.
func sendSchedulerEvent(ctx context.Context, events chan<- schedulerEvent, event schedulerEvent) {
	select {
	case events <- event:
	case <-ctx.Done():
	}
}
