// Package runtime 保存 Workflow 和节点在执行过程中的状态模型。
package runtime

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	// ErrInvalidTransition identifies a state transition forbidden by the state machine.
	ErrInvalidTransition = errors.New("invalid state transition")
	// ErrNodeNotFound identifies a transition targeting an unknown node.
	ErrNodeNotFound = errors.New("node not found")
)

// RunStatus is the lifecycle state of one workflow execution.
type RunStatus string

const (
	RunPending   RunStatus = "PENDING"
	RunRunning   RunStatus = "RUNNING"
	RunWaiting   RunStatus = "WAITING"
	RunSuccess   RunStatus = "SUCCESS"
	RunFailed    RunStatus = "FAILED"
	RunCancelled RunStatus = "CANCELLED"
)

// NodeStatus is the lifecycle state of one node execution.
type NodeStatus string

const (
	NodePending   NodeStatus = "PENDING"
	NodeReady     NodeStatus = "READY"
	NodeRunning   NodeStatus = "RUNNING"
	NodeSuccess   NodeStatus = "SUCCESS"
	NodeFailed    NodeStatus = "FAILED"
	NodeSkipped   NodeStatus = "SKIPPED"
	NodeRetrying  NodeStatus = "RETRYING"
	NodeCancelled NodeStatus = "CANCELLED"
)

type AttemptTrigger string

const (
	AttemptInitial AttemptTrigger = "initial"
	AttemptRetry   AttemptTrigger = "retry"
	AttemptResume  AttemptTrigger = "resume"
)

// Attempt is the immutable outcome view of one node execution attempt.
type Attempt struct {
	Diagnostic       *Diagnostic    `json:"diagnostic,omitempty"`
	DurationMS       int64          `json:"duration_ms,omitempty"`
	Number           int            `json:"number"`
	Status           NodeStatus     `json:"status"`
	Error            string         `json:"error,omitempty"`
	StartedAt        *time.Time     `json:"started_at,omitempty"`
	CompletedAt      *time.Time     `json:"completed_at,omitempty"`
	Trigger          AttemptTrigger `json:"trigger,omitempty"`
	ResumeGeneration int64          `json:"resume_generation,omitempty"`
}

// NewResumeAttempt preserves the uncertain crashed attempt and appends a new
// attempt. It never rewrites the previous attempt as FAILED.
func NewResumeAttempt(attempts []Attempt, generation int64, startedAt time.Time) []Attempt {
	cloned := append([]Attempt(nil), attempts...)
	cloned = append(cloned, Attempt{Number: len(cloned) + 1, Status: NodeRunning, Trigger: AttemptResume, ResumeGeneration: generation, StartedAt: &startedAt})
	return cloned
}

// NodeSnapshot is an isolated view of a node's current runtime state.
type NodeSnapshot struct {
	Status   NodeStatus `json:"status"`
	Attempts []Attempt  `json:"attempts"`
}

// Snapshot is an isolated, versioned view of a workflow run.
type Snapshot struct {
	Diagnostic  *Diagnostic             `json:"diagnostic,omitempty"`
	ParentRunID string                  `json:"parent_run_id,omitempty"`
	Status      RunStatus               `json:"status"`
	Version     uint64                  `json:"version"`
	Nodes       map[string]NodeSnapshot `json:"nodes"`
}

// State owns mutable runtime state. Mutations are serialized and readers receive snapshots.
type State struct {
	mu      sync.RWMutex
	status  RunStatus
	version uint64
	nodes   map[string]nodeState
}

type nodeState struct {
	status   NodeStatus
	attempts []Attempt
}

// TransitionError describes a rejected run or node transition.
type TransitionError struct {
	Scope  string
	NodeID string
	From   string
	To     string
}

func (transitionError TransitionError) Error() string {
	target := transitionError.Scope
	if transitionError.NodeID != "" {
		target += " " + transitionError.NodeID
	}
	return fmt.Sprintf("%s: %s %s -> %s", ErrInvalidTransition, target, transitionError.From, transitionError.To)
}

func (transitionError TransitionError) Is(target error) bool {
	return target == ErrInvalidTransition
}

// NewState creates a pending run containing pending nodes.
func NewState(nodeIDs []string) (*State, error) {
	nodes := make(map[string]nodeState, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		if nodeID == "" {
			return nil, errors.New("runtime: node ID is required")
		}
		if _, exists := nodes[nodeID]; exists {
			return nil, fmt.Errorf("runtime: duplicate node ID %q", nodeID)
		}
		nodes[nodeID] = nodeState{status: NodePending}
	}
	return &State{status: RunPending, nodes: nodes}, nil
}

// NewStateFromSnapshot rehydrates runtime state without replaying transitions.
// The snapshot must already have been validated by the persistence layer.
func NewStateFromSnapshot(snapshot Snapshot, nodeIDs []string) (*State, error) {
	state, err := NewState(nodeIDs)
	if err != nil {
		return nil, err
	}
	state.status = snapshot.Status
	state.version = snapshot.Version
	for _, nodeID := range nodeIDs {
		if node, exists := snapshot.Nodes[nodeID]; exists {
			state.nodes[nodeID] = nodeState{status: node.Status, attempts: cloneStateAttempts(node.Attempts)}
		}
	}
	return state, nil
}

// Snapshot returns a deep copy suitable for concurrent readers.
func (state *State) Snapshot() Snapshot {
	state.mu.RLock()
	defer state.mu.RUnlock()

	nodes := make(map[string]NodeSnapshot, len(state.nodes))
	for nodeID, node := range state.nodes {
		nodes[nodeID] = NodeSnapshot{Status: node.status, Attempts: cloneStateAttempts(node.attempts)}
	}
	return Snapshot{Status: state.status, Version: state.version, Nodes: nodes}
}

// AttemptCount reads one node's attempt count without copying the run.
func (state *State) AttemptCount(nodeID string) int {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return len(state.nodes[nodeID].attempts)
}

func cloneStateAttempts(attempts []Attempt) []Attempt {
	cloned := make([]Attempt, len(attempts))
	copy(cloned, attempts)
	for index := range cloned {
		if d := cloned[index].Diagnostic; d != nil {
			v := *d
			cloned[index].Diagnostic = &v
		}
		if started := cloned[index].StartedAt; started != nil {
			value := *started
			cloned[index].StartedAt = &value
		}
		if completed := cloned[index].CompletedAt; completed != nil {
			value := *completed
			cloned[index].CompletedAt = &value
		}
	}
	return cloned
}

// TransitionRun advances the workflow run if the transition is allowed.
func (state *State) TransitionRun(next RunStatus) error {
	state.mu.Lock()
	defer state.mu.Unlock()

	if !canTransitionRun(state.status, next) || next == RunSuccess && !allNodesSuccessful(state.nodes) {
		return TransitionError{Scope: "run", From: string(state.status), To: string(next)}
	}
	state.status = next
	if next == RunCancelled || next == RunFailed {
		cancelNonterminalNodes(state.nodes)
	}
	state.version++
	return nil
}

// TransitionNode advances a node and records attempt outcomes.
func (state *State) TransitionNode(nodeID string, next NodeStatus) error {
	state.mu.Lock()
	defer state.mu.Unlock()

	node, exists := state.nodes[nodeID]
	if !exists {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, nodeID)
	}
	if state.status != RunRunning || !canTransitionNode(node.status, next) {
		return TransitionError{Scope: "node", NodeID: nodeID, From: string(node.status), To: string(next)}
	}
	applyNodeTransition(&node, next)
	state.nodes[nodeID] = node
	state.version++
	return nil
}

func canTransitionRun(current, next RunStatus) bool {
	switch current {
	case RunPending:
		return next == RunRunning || next == RunCancelled
	case RunRunning:
		return next == RunWaiting || next == RunSuccess || next == RunFailed || next == RunCancelled
	case RunWaiting:
		return next == RunRunning || next == RunFailed || next == RunCancelled
	default:
		return false
	}
}

func canTransitionNode(current, next NodeStatus) bool {
	switch current {
	case NodePending:
		return next == NodeReady || next == NodeSkipped || next == NodeCancelled
	case NodeReady:
		return next == NodeRunning || next == NodeSkipped || next == NodeCancelled || next == NodeFailed
	case NodeRunning:
		return next == NodeSuccess || next == NodeFailed || next == NodeRetrying || next == NodeCancelled
	case NodeRetrying:
		return next == NodeRunning || next == NodeFailed || next == NodeCancelled
	default:
		return false
	}
}

func applyNodeTransition(node *nodeState, next NodeStatus) {
	if next == NodeRunning {
		node.attempts = append(node.attempts, Attempt{Number: len(node.attempts) + 1, Status: NodeRunning})
	}
	if node.status == NodeRunning && len(node.attempts) > 0 {
		outcome := next
		if next == NodeRetrying {
			outcome = NodeFailed
		}
		node.attempts[len(node.attempts)-1].Status = outcome
	}
	node.status = next
}

func cancelNonterminalNodes(nodes map[string]nodeState) {
	for nodeID, node := range nodes {
		if isTerminalNode(node.status) {
			continue
		}
		applyNodeTransition(&node, NodeCancelled)
		nodes[nodeID] = node
	}
}

func isTerminalNode(status NodeStatus) bool {
	return status == NodeSuccess || status == NodeFailed || status == NodeSkipped || status == NodeCancelled
}

func allNodesSuccessful(nodes map[string]nodeState) bool {
	for _, node := range nodes {
		if node.status != NodeSuccess && node.status != NodeSkipped {
			return false
		}
	}
	return true
}
