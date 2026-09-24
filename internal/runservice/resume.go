package runservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/reuien/aetherflow/internal/workflow"
)

// StableNodeExecutionKey identifies a logical node execution, not an attempt.
// A crash and a later resume therefore produce the same key.
func StableNodeExecutionKey(runID, nodeID string, generation int64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("aetherflow/node/%s/%s/%d", runID, nodeID, generation)))
	return "af_" + hex.EncodeToString(digest[:])
}

// ResumePreparation is the result of a validated Resume command. It never
// calls an Executor while the execution gate is disabled.
type ResumePreparation struct {
	Plan             ResumePlan `json:"plan"`
	ExecutionEnabled bool       `json:"execution_enabled"`
	OwnerID          string     `json:"owner_id,omitempty"`
}

// Resume acquires a database-backed owner after fresh reconstruction. It does
// not call an Executor while ResumeExecutionEnabled is false.
func (service *Service) Resume(runID string) (ResumePreparation, error) {
	preparation, err := service.PrepareResume(runID)
	if err != nil {
		return ResumePreparation{}, err
	}
	if service.repository == nil {
		return ResumePreparation{}, ErrReconstructionUnavailable
	}
	ownerID := randomID()
	ctx, cancel := service.persistenceContext()
	defer cancel()
	claim, err := service.repository.ClaimRun(ctx, runID, ownerID, time.Now().UTC().Add(30*time.Second))
	if err != nil {
		if errors.Is(err, ErrVersionConflict) {
			return ResumePreparation{}, ErrResumeConflict
		}
		return ResumePreparation{}, persistenceError(err)
	}
	// The plan used for the claim is intentionally rebuilt after ownership is
	// acquired. This closes the stale-plan window between validation and claim.
	latest, err := service.ResumePlan(runID)
	if err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, err
	}
	preparation.Plan = latest
	if err := service.validateResumePlan(&preparation.Plan); err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, err
	}
	preparation.OwnerID = claim.Owner
	preparation.ExecutionEnabled = service.config.ResumeExecutionEnabled
	if !service.config.ResumeExecutionEnabled {
		if err := service.repository.ReleaseRun(ctx, runID, ownerID); err != nil {
			return ResumePreparation{}, persistenceError(err)
		}
		preparation.OwnerID = ""
	}
	return preparation, nil
}

func (service *Service) validateResumePlan(plan *ResumePlan) error {
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		switch node.Decision {
		case ResumeManualReview:
			return fmt.Errorf("%w: node %s", ErrResumeManualReview, node.NodeID)
		case ResumeRequiresIdempotency:
			if service.config.CapabilityResolver == nil || !service.config.CapabilityResolver.SupportsIdempotency(workflow.Node{ID: node.NodeID, ExecutionPolicy: node.ExecutionPolicy, IdempotencyHeader: node.IdempotencyHeader}) {
				return fmt.Errorf("%w: node %s", ErrResumeUnsafe, node.NodeID)
			}
			node.IdempotencyCapable = true
		}
	}
	return nil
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
