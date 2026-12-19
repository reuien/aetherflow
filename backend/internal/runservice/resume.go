package runservice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

// StableNodeExecutionKey identifies a logical node execution, not an attempt.
// A crash and a later resume therefore produce the same key.
func StableNodeExecutionKey(runID, nodeID string, generation int64) string {
	return workflow.StableNodeExecutionKey(runID, nodeID, generation)
}

// ResumePreparation is the result of a validated Resume command. It never
// calls an Executor while the execution gate is disabled.
type ResumePreparation struct {
	Plan             ResumePlan `json:"plan"`
	ExecutionEnabled bool       `json:"execution_enabled"`
	OwnerID          string     `json:"owner_id,omitempty"`
}

// ResumeExecutionTimeout bounds a synchronous recovery, including quota waits.
const ResumeExecutionTimeout = 2 * time.Minute

// Resume acquires a database-backed owner after fresh reconstruction. It does
// not call an Executor while ResumeExecutionEnabled is false.
func (service *Service) Resume(runID string) (ResumePreparation, error) {
	service.submitMu.Lock()
	if service.ctx.Err() != nil {
		service.submitMu.Unlock()
		return ResumePreparation{}, ErrServiceClosed
	}
	service.mu.Lock()
	if _, ok := service.active[runID]; ok {
		service.mu.Unlock()
		service.submitMu.Unlock()
		return ResumePreparation{}, ErrResumeConflict
	}
	ctx, cancel := context.WithTimeout(service.ctx, ResumeExecutionTimeout)
	service.active[runID] = cancel
	service.mu.Unlock()
	service.wg.Add(1)
	service.submitMu.Unlock()
	defer service.wg.Done()
	defer cancel()
	defer func() { service.mu.Lock(); delete(service.active, runID); service.mu.Unlock() }()
	select {
	case service.sem <- struct{}{}:
		defer func() { <-service.sem }()
	default:
		return ResumePreparation{}, ErrCapacity
	}
	preparing := false
	if service.resumePreparations != nil {
		select {
		case service.resumePreparations <- struct{}{}:
			preparing = true
			defer func() {
				if preparing {
					<-service.resumePreparations
				}
			}()
		default:
			service.resumePreparationRejections.Add(1)
			return ResumePreparation{}, ErrCapacity
		}
	}
	preparation, err := service.ResumePreparationContext(ctx, runID)
	if err != nil {
		return ResumePreparation{}, err
	}
	if service.repository == nil {
		return ResumePreparation{}, ErrReconstructionUnavailable
	}
	ownerID := randomID()
	claim, err := service.repository.ClaimRun(ctx, runID, ownerID, time.Now().UTC().Add(3*time.Minute))
	if err != nil {
		if errors.Is(err, ErrVersionConflict) {
			return ResumePreparation{}, ErrResumeConflict
		}
		return ResumePreparation{}, persistenceError(err)
	}
	// The plan used for the claim is intentionally rebuilt after ownership is
	// acquired. This closes the stale-plan window between validation and claim.
	latest, err := service.ResumePlanContext(ctx, runID)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, err
	}
	preparation.Plan = latest
	if err := service.validateResumePlan(&preparation.Plan); err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, err
	}
	lateStarts, err := service.prepareResumeNodes(ctx, runID, ownerID, &preparation.Plan)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, err
	}
	preparation.OwnerID = claim.Owner
	preparation.ExecutionEnabled = service.config.ResumeExecutionEnabled
	if !service.config.ResumeExecutionEnabled {
		return preparation, nil
	}
	runner, ok := service.runner.(resumeRuntimeRunner)
	if !ok || service.checkpoint == nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, errors.New("resume execution is unavailable")
	}
	persisted, err := service.repository.Get(ctx, runID)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, persistenceError(err)
	}
	definition, resumeState, latest, err := service.reconstructor.Runtime(ctx, runID)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, persistenceError(err)
	}
	resumeState.LateStarts = lateStarts
	for nodeID := range lateStarts {
		node := resumeState.Snapshot.Nodes[nodeID]
		node.Attempts = resumeState.Attempts[nodeID]
		resumeState.Snapshot.Nodes[nodeID] = node
	}
	if err := service.validateResumePlan(&latest); err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, err
	}
	graph, err := dag.Compile(definition)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		return ResumePreparation{}, err
	}
	if persisted.Record.Status != runtime.RunRunning {
		restarted := persisted.Record
		restarted.Status = runtime.RunRunning
		restarted.State.Status = runtime.RunRunning
		restarted.Error = ""
		restarted.CompletedAt = nil
		persisted, err = service.repository.Update(ctx, restarted, persisted.Version)
		if err != nil {
			_ = service.releaseResumeClaim(runID, ownerID)
			return ResumePreparation{}, persistenceError(err)
		}
	}
	if preparing {
		<-service.resumePreparations
		preparing = false
	}
	result, runErr := runner.RunWithResume(service.streamContext(ctx, runID), runID, graph, persisted.Input, resumeState, service.tracedSink(definition.Name, ownerID, graph))
	completed := time.Now().UTC()
	record := persisted.Record
	result.State.ParentRunID = record.State.ParentRunID
	record.State = result.State
	record.Status = result.State.Status
	record.Outputs = cloneMap(result.Outputs)
	record.Usage = result.Usage
	record.NodeUsage = cloneUsage(result.NodeUsage)
	record.CompletedAt = &completed
	finishDiagnostic(&record, runErr)
	finishCtx, finishCancel := service.persistenceContext()
	defer finishCancel()
	finished, err := service.repository.Update(finishCtx, record, persisted.Version)
	if err != nil {
		_ = service.releaseResumeClaim(runID, ownerID)
		service.databaseFault(runID, nil, 0)
		return ResumePreparation{}, persistenceError(err)
	}
	if service.config.Sessions != nil {
		_ = service.snapshot(finished.Record, finished.Version)
	}
	service.mu.Lock()
	if stored, ok := service.records[runID]; ok {
		stored.record = cloneRecord(record)
		stored.version = persisted.Version + 1
	}
	service.mu.Unlock()
	_ = service.releaseResumeClaim(runID, ownerID)
	preparation.Plan = latest
	return preparation, nil
}

// prepareResumeNodes authorizes interrupted nodes. Quota-controlled nodes
// defer the claim and new attempt until the scheduler grants admission.
func (service *Service) prepareResumeNodes(ctx context.Context, runID, ownerID string, plan *ResumePlan) (map[string]scheduler.ResumeAttemptStarter, error) {
	checkpoints, err := service.reconstructor.Checkpoints(ctx, runID)
	if err != nil {
		return nil, persistenceError(err)
	}
	byNode := make(map[string]NodeCheckpoint, len(checkpoints))
	for _, checkpoint := range checkpoints {
		byNode[checkpoint.NodeID] = checkpoint
	}
	var lateStarts map[string]scheduler.ResumeAttemptStarter
	for _, node := range plan.Nodes {
		if node.Decision != ResumeReady {
			continue
		}
		checkpoint, exists := byNode[node.NodeID]
		if !exists || (checkpoint.Status != runtime.NodeRunning && checkpoint.Status != runtime.NodeRetrying) {
			continue
		}
		if checkpoint.QuotaDelay != nil || (service.config.ModelQuotaEnabled && service.config.ResumeExecutionEnabled && node.Type == workflow.NodeTypeLLM) {
			if !service.config.ResumeExecutionEnabled {
				continue
			}
			if lateStarts == nil {
				lateStarts = make(map[string]scheduler.ResumeAttemptStarter)
			}
			lateStarts[node.NodeID] = func(ctx context.Context, version int64) ([]runtime.Attempt, int64, error) {
				checkpointCtx, cancel := context.WithTimeout(ctx, service.config.PersistenceTimeout)
				defer cancel()
				resumed, err := service.authorizeResumeAttempt(checkpointCtx, runID, ownerID, node, checkpoint.ExecutionKey, version)
				return resumed.Attempts, resumed.Version, err
			}
			continue
		}
		if _, err := service.authorizeResumeAttempt(ctx, runID, ownerID, node, checkpoint.ExecutionKey, checkpoint.Version); err != nil {
			return nil, err
		}
	}
	return lateStarts, nil
}

func (service *Service) authorizeResumeAttempt(ctx context.Context, runID, ownerID string, node ResumePlanNode, expectedKey string, version int64) (NodeCheckpoint, error) {
	claimed, err := service.repository.ClaimNode(ctx, NodeClaim{
		RunID: runID, NodeID: node.NodeID, Owner: ownerID,
		LeaseUntil: time.Now().UTC().Add(3 * time.Minute), ExpectedVersion: version,
		LogicalExecutionGeneration: node.LogicalExecutionGeneration, ExecutionKey: node.ExecutionKey,
		ExpectedExecutionKey: expectedKey,
	})
	if err != nil {
		return NodeCheckpoint{}, fmt.Errorf("%w: claim node %s", ErrResumeConflict, node.NodeID)
	}
	startedAt := time.Now().UTC()
	attempts := runtime.NewResumeAttempt(claimed.Attempts, node.LogicalExecutionGeneration, startedAt)
	resumed, err := service.repository.SaveResumeAttempt(ctx, NodeCheckpoint{
		RunID: runID, NodeID: node.NodeID, Status: runtime.NodeRunning, Attempts: attempts,
		Output: claimed.Output, Usage: claimed.Usage, Error: claimed.Error, StartedAt: &startedAt,
		LogicalExecutionGeneration: node.LogicalExecutionGeneration, ExecutionKey: node.ExecutionKey,
	}, claimed.Version, ownerID)
	if err != nil {
		return NodeCheckpoint{}, fmt.Errorf("%w: persist resume attempt for node %s", ErrPersistence, node.NodeID)
	}
	return resumed, ValidateExecutionAuthorization(node, resumed, ownerID)
}

func (service *Service) validateResumePlan(plan *ResumePlan) error {
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		switch node.Decision {
		case ResumeManualReview:
			return fmt.Errorf("%w: node %s", ErrResumeManualReview, node.NodeID)
		case ResumeRequiresIdempotency:
			if service.config.CapabilityResolver == nil || !service.config.CapabilityResolver.SupportsIdempotency(workflow.Node{ID: node.NodeID, Type: node.Type, ExecutionPolicy: node.ExecutionPolicy, IdempotencyHeader: node.IdempotencyHeader}) {
				return fmt.Errorf("%w: node %s", ErrResumeUnsafe, node.NodeID)
			}
			node.IdempotencyCapable = true
			node.Decision = ResumeReady
		}
	}
	return nil
}

func (service *Service) PrepareResume(runID string) (ResumePreparation, error) {
	return service.ResumePreparationContext(context.WithoutCancel(service.ctx), runID)
}

func (service *Service) ResumePreparationContext(ctx context.Context, runID string) (ResumePreparation, error) {
	if ctx == nil {
		return ResumePreparation{}, errors.New("resume: context is required")
	}
	plan, err := service.ResumePlanContext(ctx, runID)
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
			if service.config.CapabilityResolver == nil || !service.config.CapabilityResolver.SupportsIdempotency(workflow.Node{ID: node.NodeID, Type: node.Type, ExecutionPolicy: node.ExecutionPolicy, IdempotencyHeader: node.IdempotencyHeader}) {
				return ResumePreparation{}, fmt.Errorf("%w: node %s", ErrResumeUnsafe, node.NodeID)
			}
			node.IdempotencyCapable = true
			node.Decision = ResumeReady
		}
	}
	return ResumePreparation{Plan: plan, ExecutionEnabled: false}, nil
}

func (service *Service) releaseResumeClaim(runID, owner string) error {
	ctx, cancel := service.persistenceContext()
	defer cancel()
	return service.repository.ReleaseRun(ctx, runID, owner)
}
