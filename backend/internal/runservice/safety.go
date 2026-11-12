package runservice

import (
	"errors"
	"fmt"

	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
)

var (
	ErrExecutionNotAuthorized = errors.New("resume execution is not authorized")
	ErrClaimStateChanged      = errors.New("resume claim state changed")
)

// ValidateExecutionAuthorization is the final in-process guard before an
// Executor call. Callers must have freshly reloaded the checkpoint and must
// pass the version returned by the atomic database ClaimNode operation.
func ValidateExecutionAuthorization(node ResumePlanNode, checkpoint NodeCheckpoint, owner string) error {
	if owner == "" || node.Decision != ResumeReady {
		return fmt.Errorf("%w: node %s decision=%s", ErrExecutionNotAuthorized, node.NodeID, node.Decision)
	}
	if checkpoint.NodeID != node.NodeID || checkpoint.Status != workflowruntime.NodeRunning {
		return fmt.Errorf("%w: node %s checkpoint status=%s", ErrClaimStateChanged, node.NodeID, checkpoint.Status)
	}
	if checkpoint.ExecutionKey != node.ExecutionKey {
		return fmt.Errorf("%w: node %s execution key changed", ErrClaimStateChanged, node.NodeID)
	}
	if node.ExecutionPolicy == "idempotent" && !node.IdempotencyCapable {
		return fmt.Errorf("%w: node %s lacks idempotency capability", ErrExecutionNotAuthorized, node.NodeID)
	}
	return nil
}
