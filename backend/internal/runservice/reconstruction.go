package runservice

import (
	"context"
	"errors"
	"fmt"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrReconstructionUnavailable = errors.New("runtime reconstruction unavailable")
	ErrCorruptCheckpoint         = errors.New("corrupt runtime checkpoint")
)

type ResumeDecision string

const (
	ResumePreserve            ResumeDecision = "PRESERVE"
	ResumeReady               ResumeDecision = "READY"
	ResumeBlocked             ResumeDecision = "BLOCKED"
	ResumeRequiresIdempotency ResumeDecision = "REQUIRES_IDEMPOTENCY"
	ResumeManualReview        ResumeDecision = "MANUAL_REVIEW"
)

// ResumePlan is a read-only reconstruction result. ExecutionEnabled remains false
// until a later phase introduces explicit safe-resume orchestration.
type ResumePlan struct {
	RunID            string                    `json:"run_id"`
	RunStatus        workflowruntime.RunStatus `json:"run_status"`
	ExecutionEnabled bool                      `json:"execution_enabled"`
	Nodes            []ResumePlanNode          `json:"nodes"`
	CompletedOutputs map[string]any            `json:"completed_outputs,omitempty"`
}

// Runtime reconstructs the initial state consumed by the existing Scheduler.
// It preserves successful nodes and rehydrates their outputs and checkpoint
// versions; it does not execute anything.
func (reconstructor *Reconstructor) Runtime(ctx context.Context, runID string) (workflow.Definition, scheduler.ResumeState, ResumePlan, error) {
	persisted, err := reconstructor.repository.Get(ctx, runID)
	if err != nil {
		return workflow.Definition{}, scheduler.ResumeState{}, ResumePlan{}, err
	}
	plan, err := reconstructor.Plan(ctx, runID)
	if err != nil {
		return workflow.Definition{}, scheduler.ResumeState{}, ResumePlan{}, err
	}
	checkpoints, err := reconstructor.Checkpoints(ctx, runID)
	if err != nil {
		return workflow.Definition{}, scheduler.ResumeState{}, ResumePlan{}, err
	}
	byNode := make(map[string]NodeCheckpoint, len(checkpoints))
	for _, checkpoint := range checkpoints {
		byNode[checkpoint.NodeID] = checkpoint
	}
	snapshot := workflowruntime.Snapshot{Status: workflowruntime.RunRunning, Version: persisted.Record.State.Version, Nodes: make(map[string]workflowruntime.NodeSnapshot, len(plan.Nodes))}
	state := scheduler.ResumeState{Snapshot: snapshot, Outputs: cloneValueMap(plan.CompletedOutputs), Usage: persisted.Record.Usage, NodeUsage: cloneUsageMap(persisted.Record.NodeUsage), CheckpointVersion: make(map[string]int64), Attempts: make(map[string][]workflowruntime.Attempt), QuotaDelays: make(map[string]workflowruntime.QuotaDelay)}
	for _, node := range plan.Nodes {
		status := workflowruntime.NodePending
		if checkpoint, exists := byNode[node.NodeID]; exists {
			status = checkpoint.Status
			state.CheckpointVersion[node.NodeID] = checkpoint.Version
			if checkpoint.QuotaDelay != nil {
				state.QuotaDelays[node.NodeID] = *checkpoint.QuotaDelay
			}
			state.Attempts[node.NodeID] = append([]workflowruntime.Attempt(nil), checkpoint.Attempts...)
		}
		if node.Decision == ResumeReady || node.Decision == ResumeRequiresIdempotency {
			status = workflowruntime.NodeReady
			// The resume attempt was persisted before reconstruction. The
			// scheduler must start from the historical attempts and create the
			// in-memory running attempt exactly once; the durable checkpoint
			// already contains that attempt for the completion event.
		}
		snapshotAttempts := state.Attempts[node.NodeID]
		if (node.Decision == ResumeReady || node.Decision == ResumeRequiresIdempotency) && len(snapshotAttempts) > 0 && snapshotAttempts[len(snapshotAttempts)-1].Trigger == workflowruntime.AttemptResume {
			snapshotAttempts = snapshotAttempts[:len(snapshotAttempts)-1]
		}
		snapshot.Nodes[node.NodeID] = workflowruntime.NodeSnapshot{Status: status, Attempts: snapshotAttempts}
	}
	state.Usage = executor.Usage{}
	state.NodeUsage = make(map[string]executor.Usage)
	for nodeID, checkpoint := range byNode {
		if checkpoint.Status == workflowruntime.NodeSuccess {
			state.NodeUsage[nodeID] = checkpoint.Usage
			state.Usage.InputTokens += checkpoint.Usage.InputTokens
			state.Usage.OutputTokens += checkpoint.Usage.OutputTokens
			state.Usage.CachedInputTokens += checkpoint.Usage.CachedInputTokens
			state.Usage.ReasoningTokens += checkpoint.Usage.ReasoningTokens
		}
	}
	state.Snapshot = snapshot
	return persisted.Definition, state, plan, nil
}

type ResumePlanNode struct {
	QuotaDelay                 *workflowruntime.QuotaDelay `json:"quota_delay,omitempty"`
	Type                       workflow.NodeType           `json:"type"`
	NodeID                     string                      `json:"node_id"`
	Status                     workflowruntime.NodeStatus  `json:"status"`
	ExecutionPolicy            workflow.ExecutionPolicy    `json:"execution_policy"`
	Decision                   ResumeDecision              `json:"decision"`
	Reason                     string                      `json:"reason"`
	Dependencies               []string                    `json:"dependencies,omitempty"`
	LogicalExecutionGeneration int64                       `json:"logical_execution_generation"`
	ExecutionKey               string                      `json:"execution_key"`
	IdempotencyCapable         bool                        `json:"idempotency_capable"`
	IdempotencyHeader          string                      `json:"idempotency_header,omitempty"`
}

type Reconstructor struct {
	repository Repository
}

func NewReconstructor(repository Repository) (*Reconstructor, error) {
	if repository == nil {
		return nil, ErrReconstructionUnavailable
	}
	return &Reconstructor{repository: repository}, nil
}

func (reconstructor *Reconstructor) Checkpoints(ctx context.Context, runID string) ([]NodeCheckpoint, error) {
	if reconstructor == nil || reconstructor.repository == nil {
		return nil, ErrReconstructionUnavailable
	}
	persisted, err := reconstructor.repository.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	graph, err := dag.Compile(persisted.Definition)
	if err != nil {
		return nil, fmt.Errorf("%w: compile persisted workflow: %v", ErrCorruptCheckpoint, err)
	}
	checkpoints, err := reconstructor.repository.ListNodeCheckpoints(ctx, runID)
	if err != nil {
		return nil, err
	}
	byNode, err := validateCheckpoints(runID, graph, checkpoints)
	if err != nil {
		return nil, err
	}
	ordered := make([]NodeCheckpoint, 0, len(checkpoints))
	for _, nodeID := range graph.TopologicalOrder() {
		if checkpoint, exists := byNode[nodeID]; exists {
			ordered = append(ordered, checkpoint)
		}
	}
	return cloneCheckpoints(ordered), nil
}

func (reconstructor *Reconstructor) Plan(ctx context.Context, runID string) (ResumePlan, error) {
	if reconstructor == nil || reconstructor.repository == nil {
		return ResumePlan{}, ErrReconstructionUnavailable
	}
	persisted, err := reconstructor.repository.Get(ctx, runID)
	if err != nil {
		return ResumePlan{}, err
	}
	graph, err := dag.Compile(persisted.Definition)
	if err != nil {
		return ResumePlan{}, fmt.Errorf("%w: compile persisted workflow: %v", ErrCorruptCheckpoint, err)
	}
	checkpoints, err := reconstructor.repository.ListNodeCheckpoints(ctx, runID)
	if err != nil {
		return ResumePlan{}, err
	}
	byNode, err := validateCheckpoints(runID, graph, checkpoints)
	if err != nil {
		return ResumePlan{}, err
	}

	plan := ResumePlan{RunID: runID, RunStatus: persisted.Record.Status, ExecutionEnabled: false, Nodes: make([]ResumePlanNode, 0, graph.Len()), CompletedOutputs: make(map[string]any)}
	decisions := make(map[string]ResumeDecision, graph.Len())
	for _, nodeID := range graph.TopologicalOrder() {
		node, _ := graph.Node(nodeID)
		checkpoint, exists := byNode[nodeID]
		status := workflowruntime.NodePending
		if exists {
			status = checkpoint.Status
			if status == workflowruntime.NodeSuccess {
				plan.CompletedOutputs[nodeID] = cloneValue(checkpoint.Output)
			}
		}
		dependencies := graph.Dependencies(nodeID)
		dependenciesPreserved := true
		for _, dependency := range dependencies {
			if decisions[dependency] != ResumePreserve {
				dependenciesPreserved = false
				break
			}
		}
		decision, reason := decideResume(status, normalizedPolicy(node.ExecutionPolicy), dependenciesPreserved)
		decisions[nodeID] = decision
		plan.Nodes = append(plan.Nodes, ResumePlanNode{
			Type: node.Type, NodeID: nodeID, Status: status, ExecutionPolicy: normalizedPolicy(node.ExecutionPolicy),
			Decision: decision, Reason: reason, Dependencies: dependencies,
			LogicalExecutionGeneration: 0,
			ExecutionKey:               StableNodeExecutionKey(runID, nodeID, 0),
			IdempotencyHeader:          node.IdempotencyHeader, QuotaDelay: checkpoint.QuotaDelay,
		})
	}
	return plan, nil
}

func validateCheckpoints(runID string, graph *dag.Graph, checkpoints []NodeCheckpoint) (map[string]NodeCheckpoint, error) {
	byNode := make(map[string]NodeCheckpoint, len(checkpoints))
	for _, checkpoint := range checkpoints {
		if checkpoint.RunID != runID {
			return nil, fmt.Errorf("%w: checkpoint run %q does not match %q", ErrCorruptCheckpoint, checkpoint.RunID, runID)
		}
		if _, exists := graph.Node(checkpoint.NodeID); !exists {
			return nil, fmt.Errorf("%w: unknown node %q", ErrCorruptCheckpoint, checkpoint.NodeID)
		}
		if _, duplicate := byNode[checkpoint.NodeID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate node %q", ErrCorruptCheckpoint, checkpoint.NodeID)
		}
		if checkpoint.Version <= 0 || !knownNodeStatus(checkpoint.Status) {
			return nil, fmt.Errorf("%w: invalid node %q snapshot", ErrCorruptCheckpoint, checkpoint.NodeID)
		}
		byNode[checkpoint.NodeID] = checkpoint
	}
	return byNode, nil
}

func decideResume(status workflowruntime.NodeStatus, policy workflow.ExecutionPolicy, dependenciesPreserved bool) (ResumeDecision, string) {
	switch status {
	case workflowruntime.NodeSkipped:
		return ResumePreserve, "branch skipped without execution"
	case workflowruntime.NodeSuccess:
		return ResumePreserve, "terminal successful result is durable"
	case workflowruntime.NodePending, workflowruntime.NodeReady:
		if dependenciesPreserved {
			return ResumeReady, "node has not started and all dependencies are preserved"
		}
		return ResumeBlocked, "one or more dependencies require recovery first"
	case workflowruntime.NodeRunning, workflowruntime.NodeRetrying:
		if !dependenciesPreserved {
			return ResumeBlocked, "one or more dependencies require recovery first"
		}
		switch policy {
		case workflow.ExecutionPolicyReplaySafe:
			return ResumeReady, "interrupted attempt is declared replay-safe"
		case workflow.ExecutionPolicyIdempotent:
			return ResumeRequiresIdempotency, "interrupted attempt requires a stable idempotency key"
		default:
			return ResumeManualReview, "external side effects may have completed before checkpointing"
		}
	case workflowruntime.NodeFailed, workflowruntime.NodeCancelled:
		return ResumeManualReview, "terminal failure requires an explicit resume decision"
	default:
		return ResumeManualReview, "checkpoint status is not recoverable automatically"
	}
}

func normalizedPolicy(policy workflow.ExecutionPolicy) workflow.ExecutionPolicy {
	if policy == "" {
		return workflow.ExecutionPolicyUnknown
	}
	return policy
}

func knownNodeStatus(status workflowruntime.NodeStatus) bool {
	switch status {
	case workflowruntime.NodePending, workflowruntime.NodeReady, workflowruntime.NodeRunning,
		workflowruntime.NodeSuccess, workflowruntime.NodeFailed, workflowruntime.NodeSkipped,
		workflowruntime.NodeRetrying, workflowruntime.NodeCancelled:
		return true
	default:
		return false
	}
}

func cloneCheckpoints(checkpoints []NodeCheckpoint) []NodeCheckpoint {
	cloned := make([]NodeCheckpoint, len(checkpoints))
	for index, checkpoint := range checkpoints {
		cloned[index] = checkpoint
		cloned[index].Attempts = append([]workflowruntime.Attempt(nil), checkpoint.Attempts...)
		cloned[index].Output = cloneValue(checkpoint.Output)
		if checkpoint.QuotaDelay != nil {
			delay := *checkpoint.QuotaDelay
			cloned[index].QuotaDelay = &delay
		}
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[key] = cloneValue(item)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = cloneValue(item)
		}
		return result
	default:
		return value
	}
}

func cloneValueMap(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = cloneValue(value)
	}
	return cloned
}

func cloneUsageMap(values map[string]executor.Usage) map[string]executor.Usage {
	cloned := make(map[string]executor.Usage, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
