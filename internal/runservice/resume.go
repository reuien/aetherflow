package runservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	runtime "github.com/reuien/aetherflow/internal/runtime"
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
	if err := service.prepareResumeNodes(ctx, runID, ownerID, &preparation.Plan); err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, err
	}
	preparation.OwnerID = claim.Owner
	preparation.ExecutionEnabled = service.config.ResumeExecutionEnabled
	if !service.config.ResumeExecutionEnabled {
		return preparation, nil
	}
	runner, ok := service.runner.(resumeRuntimeRunner)
	if !ok || service.checkpoint == nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, errors.New("resume execution is unavailable")
	}
	persisted, err := service.repository.Get(ctx, runID)
	if err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, persistenceError(err)
	}
	definition, resumeState, latest, err := service.reconstructor.Runtime(ctx, runID)
	if err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, persistenceError(err)
	}
	if err := service.validateResumePlan(&latest); err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, err
	}
	graph, err := dag.Compile(definition)
	if err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, err
	}
	if persisted.Record.Status != runtime.RunRunning {
		restarted := persisted.Record
		restarted.Status = runtime.RunRunning
		restarted.State.Status = runtime.RunRunning
		persisted, err = service.repository.Update(ctx, restarted, persisted.Version)
		if err != nil {
			_ = service.repository.ReleaseRun(ctx, runID, ownerID)
			return ResumePreparation{}, persistenceError(err)
		}
	}
	result, runErr := runner.RunWithResume(service.streamContext(ctx, runID), runID, graph, persisted.Input, resumeState, service.eventSink())
	completed := time.Now().UTC()
	record := persisted.Record
	record.State = result.State
	record.Status = result.State.Status
	record.Outputs = cloneMap(result.Outputs)
	record.Usage = result.Usage
	record.NodeUsage = cloneUsage(result.NodeUsage)
	record.CompletedAt = &completed
	if runErr != nil {
		record.Error = runErr.Error()
	}
	if _, err := service.repository.Update(ctx, record, persisted.Version); err != nil {
		_ = service.repository.ReleaseRun(ctx, runID, ownerID)
		return ResumePreparation{}, persistenceError(err)
	}
	_ = service.repository.ReleaseRun(ctx, runID, ownerID)
	preparation.Plan = latest
	return preparation, nil
}

// prepareResumeNodes durably claims interrupted candidates and records the
// resumed attempt before the execution gate. It deliberately stops before an
// Executor while ResumeExecutionEnabled is false.
func (service *Service) prepareResumeNodes(ctx context.Context, runID, ownerID string, plan *ResumePlan) error {
	checkpoints, err := service.reconstructor.Checkpoints(ctx, runID)
	if err != nil {
		return persistenceError(err)
	}
	byNode := make(map[string]NodeCheckpoint, len(checkpoints))
	for _, checkpoint := range checkpoints {
		byNode[checkpoint.NodeID] = checkpoint
	}
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		if node.Decision != ResumeReady {
			continue
		}
		checkpoint, exists := byNode[node.NodeID]
		if !exists || (checkpoint.Status != runtime.NodeRunning && checkpoint.Status != runtime.NodeRetrying) {
			continue
		}
		claimed, err := service.repository.ClaimNode(ctx, NodeClaim{
			RunID: runID, NodeID: node.NodeID, Owner: ownerID,
			LeaseUntil: time.Now().UTC().Add(30 * time.Second), ExpectedVersion: checkpoint.Version,
			LogicalExecutionGeneration: node.LogicalExecutionGeneration, ExecutionKey: node.ExecutionKey,
			ExpectedExecutionKey: checkpoint.ExecutionKey,
		})
		if err != nil {
			return fmt.Errorf("%w: claim node %s", ErrResumeConflict, node.NodeID)
		}
		startedAt := time.Now().UTC()
		attempts := runtime.NewResumeAttempt(claimed.Attempts, node.LogicalExecutionGeneration, startedAt)
		resumed, err := service.repository.SaveResumeAttempt(ctx, NodeCheckpoint{
			RunID: runID, NodeID: node.NodeID, Status: runtime.NodeRunning, Attempts: attempts,
			Output: claimed.Output, Usage: claimed.Usage, Error: claimed.Error, StartedAt: &startedAt,
			LogicalExecutionGeneration: node.LogicalExecutionGeneration, ExecutionKey: node.ExecutionKey,
		}, claimed.Version, ownerID)
		if err != nil {
			return fmt.Errorf("%w: persist resume attempt for node %s", ErrPersistence, node.NodeID)
		}
		if err := ValidateExecutionAuthorization(*node, resumed, ownerID); err != nil {
			return err
		}
	}
	return nil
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
