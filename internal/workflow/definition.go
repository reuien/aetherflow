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
	ID        string
	Type      NodeType
	DependsOn []string
	Tool      string
	Model     string
	Timeout   time.Duration
	Retry     RetryPolicy
}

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
