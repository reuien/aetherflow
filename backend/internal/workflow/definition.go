package workflow

import "time"

// Definition is an immutable workflow description consumed by the DAG compiler.
type Definition struct {
	Name  string
	Input map[string]string
	Nodes []Node
}

// Node describes one unit of work and its direct dependencies.
type Node struct {
	CredentialID    string     `json:"credential_id,omitempty"`
	When            *Condition `json:"when,omitempty"`
	Join            string     `json:"join,omitempty"`
	ID              string
	Type            NodeType
	DependsOn       []string
	Inputs          map[string]InputBinding
	Tool            string
	Model           string
	Method          string
	URL             string
	Headers         map[string]string
	Body            map[string]any
	SystemPrompt    string
	Prompt          string
	Timeout         time.Duration
	Retry           RetryPolicy
	ExecutionPolicy ExecutionPolicy
	// IdempotencyHeader names the HTTP header that carries a stable execution key.
	// It is required before an HTTP node can be considered safely idempotent.
	IdempotencyHeader string
	OptionalSource    bool
}

// InputBinding maps one executor-local input name to a workflow or direct-dependency field.
type InputBinding struct {
	From string
	Type string
}

// ExecutionPolicy describes how a node may be considered during future recovery.
type ExecutionPolicy string

const (
	ExecutionPolicyUnknown    ExecutionPolicy = "unknown"
	ExecutionPolicyReplaySafe ExecutionPolicy = "replay_safe"
	ExecutionPolicyIdempotent ExecutionPolicy = "idempotent"
)

// NodeType identifies the executor family responsible for a node.
type NodeType string

const (
	NodeTypeLLM       NodeType = "llm"
	NodeTypeHTTP      NodeType = "http"
	NodeTypeTool      NodeType = "tool"
	NodeTypeMCP       NodeType = "mcp"
	NodeTypeCode      NodeType = "code"
	NodeTypeCondition NodeType = "condition"
	NodeTypeAggregate NodeType = "aggregation"
)

// RetryPolicy controls repeated execution after a retryable failure.
type RetryPolicy struct {
	MaxAttempts int
	Backoff     time.Duration
}
