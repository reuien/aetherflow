package runservice

import (
	"context"
	"errors"
	"fmt"

	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
)

// CheckpointService persists complete, recovery-critical node snapshots.
type CheckpointService struct {
	repository Repository
}

var _ workflowruntime.RuntimeEventSink = (*CheckpointService)(nil)

func NewCheckpointService(repository Repository) (*CheckpointService, error) {
	if repository == nil {
		return nil, errors.New("runservice: checkpoint repository is required")
	}
	return &CheckpointService{repository: repository}, nil
}

func (service *CheckpointService) Handle(ctx context.Context, event workflowruntime.RuntimeEvent) error {
	if ctx == nil || event.RunID == "" || event.NodeID == "" {
		return errors.New("runservice: checkpoint context, run ID, and node ID are required")
	}
	if !validCheckpointEvent(event.Type, event.Status) {
		return fmt.Errorf("runservice: invalid checkpoint event %s with status %s", event.Type, event.Status)
	}
	checkpoint := NodeCheckpoint{
		RunID: event.RunID, NodeID: event.NodeID, Status: event.Status,
		Attempts: append([]workflowruntime.Attempt(nil), event.Attempts...),
		Output:   event.Output, Usage: event.Usage, Error: event.Error,
		Version: event.ExpectedVersion, StartedAt: event.StartedAt, CompletedAt: event.CompletedAt,
	}
	stored, err := service.repository.SaveNodeCheckpoint(ctx, checkpoint, event.ExpectedVersion)
	if err != nil {
		return fmt.Errorf("save node checkpoint: %w", err)
	}
	if stored.Version != event.ExpectedVersion+1 {
		return fmt.Errorf("save node checkpoint: version %d, want %d", stored.Version, event.ExpectedVersion+1)
	}
	return nil
}

func validCheckpointEvent(eventType workflowruntime.EventType, status workflowruntime.NodeStatus) bool {
	switch eventType {
	case workflowruntime.EventAttemptStarted:
		return status == workflowruntime.NodeRunning
	case workflowruntime.EventAttemptFailed:
		return status == workflowruntime.NodeRetrying
	case workflowruntime.EventNodeSucceeded:
		return status == workflowruntime.NodeSuccess
	case workflowruntime.EventNodeFailed:
		return status == workflowruntime.NodeFailed
	case workflowruntime.EventNodeCancelled:
		return status == workflowruntime.NodeCancelled
	default:
		return false
	}
}
