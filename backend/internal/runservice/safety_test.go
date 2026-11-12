package runservice

import (
	"errors"
	"testing"

	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestValidateExecutionAuthorizationRechecksClaimState(t *testing.T) {
	t.Parallel()
	node := ResumePlanNode{NodeID: "answer", Decision: ResumeReady, ExecutionPolicy: workflow.ExecutionPolicyReplaySafe, ExecutionKey: "stable"}
	checkpoint := NodeCheckpoint{NodeID: "answer", Status: workflowruntime.NodeRunning, ExecutionKey: "stable", Version: 3}
	if err := ValidateExecutionAuthorization(node, checkpoint, "owner-a"); err != nil {
		t.Fatal(err)
	}
	checkpoint.ExecutionKey = "changed"
	if !errors.Is(ValidateExecutionAuthorization(node, checkpoint, "owner-a"), ErrClaimStateChanged) {
		t.Fatal("changed execution key was accepted")
	}
	node.Decision = ResumeManualReview
	if !errors.Is(ValidateExecutionAuthorization(node, checkpoint, "owner-a"), ErrExecutionNotAuthorized) {
		t.Fatal("manual review was accepted")
	}
}

func TestValidateExecutionAuthorizationRequiresIdempotencyCapability(t *testing.T) {
	t.Parallel()
	node := ResumePlanNode{NodeID: "request", Decision: ResumeReady, ExecutionPolicy: workflow.ExecutionPolicyIdempotent, ExecutionKey: "stable"}
	checkpoint := NodeCheckpoint{NodeID: "request", Status: workflowruntime.NodeRunning, ExecutionKey: "stable"}
	if !errors.Is(ValidateExecutionAuthorization(node, checkpoint, "owner-a"), ErrExecutionNotAuthorized) {
		t.Fatal("idempotent node without capability was accepted")
	}
	node.IdempotencyCapable = true
	if err := ValidateExecutionAuthorization(node, checkpoint, "owner-a"); err != nil {
		t.Fatal(err)
	}
}
