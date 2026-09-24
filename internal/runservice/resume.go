package runservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/reuien/aetherflow/internal/workflow"
)

// StableNodeExecutionKey identifies a logical node execution, not an attempt.
// A crash and a later resume therefore produce the same key.
func StableNodeExecutionKey(runID, nodeID string, generation int64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("aetherflow/node/%s/%s/%d", runID, nodeID, generation)))
	return "af_" + hex.EncodeToString(digest[:])
}

// ResumePreparation is a validated, read-only command result. It never claims
// a run and never calls an Executor.
type ResumePreparation struct {
	Plan             ResumePlan `json:"plan"`
	ExecutionEnabled bool       `json:"execution_enabled"`
}

func (service *Service) PrepareResume(runID string) (ResumePreparation, error) {
	if service.reconstructor == nil {
		return ResumePreparation{}, ErrReconstructionUnavailable
	}
	plan, err := service.ResumePlan(runID)
	if err != nil {
		return ResumePreparation{}, err
	}
	if plan.RunStatus == "SUCCESS" {
		return ResumePreparation{}, ErrRunTerminal
	}
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		switch node.Decision {
		case ResumeManualReview:
			return ResumePreparation{}, fmt.Errorf("%w: node %s", ErrResumeManualReview, node.NodeID)
		case ResumeRequiresIdempotency:
			if service.config.CapabilityResolver == nil || !service.config.CapabilityResolver.SupportsIdempotency(workflow.Node{ID: node.NodeID, ExecutionPolicy: node.ExecutionPolicy, IdempotencyHeader: node.IdempotencyHeader}) {
				return ResumePreparation{}, fmt.Errorf("%w: node %s", ErrResumeUnsafe, node.NodeID)
			}
			node.IdempotencyCapable = true
		}
	}
	return ResumePreparation{Plan: plan, ExecutionEnabled: false}, nil
}

func (service *Service) ResumePreparationContext(ctx context.Context, runID string) (ResumePreparation, error) {
	if ctx == nil {
		return ResumePreparation{}, errors.New("resume: context is required")
	}
	return service.PrepareResume(runID)
}
