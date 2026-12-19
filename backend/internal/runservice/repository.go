package runservice

import (
	"context"
	"errors"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrVersionConflict    = errors.New("run version conflict")
	ErrTransitionRejected = errors.New("run state transition rejected")
)

// PersistedRun contains the durable execution record and the inputs required for recovery.
type PersistedRun struct {
	SourceVersion      int64 // Only used during atomic creation of a retry child.
	Record             Record
	Definition         workflow.Definition
	Input              map[string]any
	IdempotencyKey     string
	RequestFingerprint []byte
	Version            int64
}

// NodeCheckpoint is the complete durable recovery state for one node.
type NodeCheckpoint struct {
	RunID                      string                      `json:"run_id"`
	NodeID                     string                      `json:"node_id"`
	Status                     workflowruntime.NodeStatus  `json:"status"`
	Attempts                   []workflowruntime.Attempt   `json:"attempts"`
	Output                     any                         `json:"output,omitempty"`
	Usage                      executor.Usage              `json:"usage"`
	Error                      string                      `json:"error,omitempty"`
	Version                    int64                       `json:"version"`
	StartedAt                  *time.Time                  `json:"started_at,omitempty"`
	CompletedAt                *time.Time                  `json:"completed_at,omitempty"`
	LogicalExecutionGeneration int64                       `json:"logical_execution_generation"`
	QuotaDelay                 *workflowruntime.QuotaDelay `json:"quota_delay,omitempty"`
	ResumeOwner                string                      `json:"-"`
	ExecutionKey               string                      `json:"execution_key,omitempty"`
}

type RunClaim struct {
	RunID      string    `json:"run_id"`
	Owner      string    `json:"owner"`
	LeaseUntil time.Time `json:"lease_until"`
	Generation int64     `json:"generation"`
}

type NodeClaim struct {
	RunID                      string
	NodeID                     string
	Owner                      string
	LeaseUntil                 time.Time
	ExpectedVersion            int64
	LogicalExecutionGeneration int64
	ExecutionKey               string
	ExpectedExecutionKey       string
}

// Repository is the persistence boundary owned by the run service domain.
type Repository interface {
	Create(context.Context, PersistedRun) (PersistedRun, bool, error)
	Get(context.Context, string) (PersistedRun, error)
	GetByIdempotencyKey(context.Context, string) (PersistedRun, error)
	Update(context.Context, Record, int64) (PersistedRun, error)
	SaveNodeCheckpoint(context.Context, NodeCheckpoint, int64) (NodeCheckpoint, error)
	ListNodeCheckpoints(context.Context, string) ([]NodeCheckpoint, error)
	ListRecoverable(context.Context, int) ([]PersistedRun, error)
	ClaimRun(context.Context, string, string, time.Time) (RunClaim, error)
	ReleaseRun(context.Context, string, string) error
	ClaimNode(context.Context, NodeClaim) (NodeCheckpoint, error)
	SaveResumeAttempt(context.Context, NodeCheckpoint, int64, string) (NodeCheckpoint, error)
}
