// Package runservice 管理 Workflow Run 的生命周期、持久化和恢复入口。
package runservice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrServiceClosed       = errors.New("run service closed")
	ErrRunNotFound         = errors.New("run not found")
	ErrCapacity            = errors.New("run registry capacity reached")
	ErrIdempotencyRequired = errors.New("idempotency key is required")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request")
	ErrRunTerminal         = errors.New("run is already terminal")
	ErrPersistence         = errors.New("run persistence unavailable")
	ErrResumeUnsafe        = errors.New("resume is unsafe for one or more nodes")
	ErrResumeManualReview  = errors.New("resume requires manual review")
	ErrResumeConflict      = errors.New("resume ownership conflict")
)

var fallbackIDSequence atomic.Uint64

type Runner interface {
	Run(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error)
}

type runtimeEventRunner interface {
	RunWithEvents(context.Context, string, *dag.Graph, map[string]any, workflowruntime.RuntimeEventSink) (scheduler.RunResult, error)
}

type resumeRuntimeRunner interface {
	RunWithResume(context.Context, string, *dag.Graph, map[string]any, scheduler.ResumeState, workflowruntime.RuntimeEventSink) (scheduler.RunResult, error)
}

type RunnerFunc func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error)

func (runner RunnerFunc) Run(ctx context.Context, graph *dag.Graph, input map[string]any) (scheduler.RunResult, error) {
	return runner(ctx, graph, input)
}

type Config struct {
	Sessions               Sessions
	MaxEventSubscribers    int
	EventBuffer            int
	MaxRecords             int
	MaxConcurrent          int
	PersistenceTimeout     time.Duration
	IDGenerator            func() string
	Logger                 *slog.Logger
	Repository             Repository
	CapabilityResolver     interface{ SupportsIdempotency(workflow.Node) bool }
	ResumeExecutionEnabled bool
	ModelQuotaEnabled      bool
	MaxResumePreparations  int
}

// WorkflowSource records the immutable publication or explicitly marks a draft trial.
type WorkflowSource struct {
	Mode         string `json:"mode"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
	WorkflowID   string `json:"workflow_id,omitempty"`
	Version      int64  `json:"version,omitempty"`
	DraftVersion int64  `json:"draft_version,omitempty"`
}

type SubmitRequest struct {
	Source         WorkflowSource
	IdempotencyKey string
	Definition     workflow.Definition
	Input          map[string]any
}

type Record struct {
	Source       WorkflowSource            `json:"workflow_source"`
	RetryNodeID  string                    `json:"retry_node_id,omitempty"`
	Topology     []TopologyNode            `json:"topology,omitempty"`
	OutputNodeID string                    `json:"output_node_id,omitempty"`
	ID           string                    `json:"id"`
	Workflow     string                    `json:"workflow"`
	Status       workflowruntime.RunStatus `json:"status"`
	State        workflowruntime.Snapshot  `json:"state"`
	Outputs      map[string]any            `json:"outputs,omitempty"`
	Usage        executor.Usage            `json:"usage"`
	NodeUsage    map[string]executor.Usage `json:"node_usage,omitempty"`
	Error        string                    `json:"error,omitempty"`
	CreatedAt    time.Time                 `json:"created_at"`
	StartedAt    *time.Time                `json:"started_at,omitempty"`
	CompletedAt  *time.Time                `json:"completed_at,omitempty"`
}

type storedRecord struct {
	transitionMu sync.Mutex
	record       Record
	cancel       context.CancelFunc
	idempotency  string
	fingerprint  [sha256.Size]byte
	version      int64
}

type Service struct {
	repairs                     repairs
	persistenceFault            atomic.Bool
	resumePreparationRejections atomic.Uint64
	resumePreparations          chan struct{}
	events                      *eventHub
	ctx                         context.Context
	cancel                      context.CancelFunc
	runner                      Runner
	config                      Config
	sem                         chan struct{}
	repository                  Repository
	checkpoint                  workflowruntime.RuntimeEventSink
	reconstructor               *Reconstructor

	submitMu    sync.Mutex
	mu          sync.RWMutex
	active      map[string]context.CancelFunc
	records     map[string]*storedRecord
	idempotency map[string]string
	order       []string
	wg          sync.WaitGroup
	closeOnce   sync.Once
	drained     chan struct{}
}

func New(parent context.Context, runner Runner, config Config) (*Service, error) {
	if parent == nil || runner == nil {
		return nil, errors.New("runservice: parent context and runner are required")
	}
	if config.MaxRecords <= 0 || config.MaxConcurrent <= 0 || config.MaxConcurrent > config.MaxRecords {
		return nil, errors.New("runservice: invalid capacity configuration")
	}
	if config.MaxResumePreparations < 0 || (config.MaxResumePreparations > 0 && config.Repository == nil) {
		return nil, errors.New("runservice: invalid resume preparation limit")
	}
	if config.IDGenerator == nil {
		config.IDGenerator = randomID
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.PersistenceTimeout <= 0 {
		config.PersistenceTimeout = 5 * time.Second
	}
	ctx, cancel := context.WithCancel(parent)
	service := &Service{
		ctx: ctx, cancel: cancel, runner: runner, config: config, events: newEventHub(config.MaxEventSubscribers, config.EventBuffer),
		sem: make(chan struct{}, config.MaxConcurrent), records: make(map[string]*storedRecord), active: make(map[string]context.CancelFunc),
		idempotency: make(map[string]string), order: make([]string, 0, config.MaxRecords), repository: config.Repository,
	}
	if config.MaxResumePreparations > 0 {
		service.resumePreparations = make(chan struct{}, config.MaxResumePreparations)
	}
	if config.Repository != nil {
		checkpoint, err := NewCheckpointService(config.Repository)
		if err != nil {
			cancel()
			return nil, err
		}
		service.checkpoint = checkpoint
		service.reconstructor, err = NewReconstructor(config.Repository)
		if err != nil {
			cancel()
			return nil, err
		}
	}
	if err := service.recover(); err != nil {
		cancel()
		service.wg.Wait()
		return nil, err
	}
	return service, nil
}

func (service *Service) Checkpoints(runID string) ([]NodeCheckpoint, error) {
	return service.CheckpointsContext(context.WithoutCancel(service.ctx), runID)
}

func (service *Service) CheckpointsContext(parent context.Context, runID string) ([]NodeCheckpoint, error) {
	if service.reconstructor == nil {
		return nil, ErrReconstructionUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, service.config.PersistenceTimeout)
	defer cancel()
	checkpoints, err := service.reconstructor.Checkpoints(ctx, runID)
	if err != nil {
		if errors.Is(err, ErrCorruptCheckpoint) {
			return nil, err
		}
		return nil, persistenceError(err)
	}
	return checkpoints, nil
}

func (service *Service) ResumePlan(runID string) (ResumePlan, error) {
	return service.ResumePlanContext(context.WithoutCancel(service.ctx), runID)
}

func (service *Service) ResumePlanContext(parent context.Context, runID string) (ResumePlan, error) {
	if service.reconstructor == nil {
		return ResumePlan{}, ErrReconstructionUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, service.config.PersistenceTimeout)
	defer cancel()
	plan, err := service.reconstructor.Plan(ctx, runID)
	if err != nil {
		if errors.Is(err, ErrCorruptCheckpoint) {
			return ResumePlan{}, err
		}
		return ResumePlan{}, persistenceError(err)
	}
	return plan, nil
}

func (service *Service) Submit(request SubmitRequest) (Record, bool, error) {
	return service.submit(request, nil)
}
func (service *Service) submit(request SubmitRequest, seed *retrySeed) (Record, bool, error) {
	service.submitMu.Lock()
	defer service.submitMu.Unlock()
	if service.ctx.Err() != nil {
		return Record{}, false, ErrServiceClosed
	}

	if service.persistenceFault.Load() && service.reconcile(service.ctx) != nil {
		return Record{}, false, ErrPersistence
	}
	if request.IdempotencyKey == "" {
		return Record{}, false, ErrIdempotencyRequired
	}
	if request.Source.Mode == "" {
		request.Source.Mode = "draft"
	}
	if !request.Source.valid() {
		return Record{}, false, workflow.ErrInvalidDefinition
	}
	normalized, err := workflow.PrepareInput(request.Definition, request.Input)
	if err != nil {
		return Record{}, false, err
	}
	request.Input = normalized
	fingerprint, err := requestFingerprint(request)
	if err != nil {
		return Record{}, false, err
	}
	if seed != nil {
		fingerprint = sha256.Sum256(append(fingerprint[:], seed.parent...))
	}
	if record, found, err := service.findIdempotent(request.IdempotencyKey, fingerprint); found || err != nil {
		return record, false, err
	}
	if service.repository != nil {
		persistenceCtx, cancelPersistence := service.persistenceContext()
		existing, lookupErr := service.repository.GetByIdempotencyKey(persistenceCtx, request.IdempotencyKey)
		cancelPersistence()
		switch {
		case lookupErr == nil:
			if !bytes.Equal(existing.RequestFingerprint, fingerprint[:]) {
				return Record{}, false, ErrIdempotencyConflict
			}
			return cloneRecord(existing.Record), false, nil
		case !errors.Is(lookupErr, ErrRunNotFound):
			return Record{}, false, persistenceError(lookupErr)
		}
	}
	graph, err := dag.Compile(request.Definition)
	if err != nil {
		return Record{}, false, err
	}

	service.mu.Lock()
	if len(service.records) >= service.config.MaxRecords && !service.evictOldestTerminalLocked() {
		service.mu.Unlock()
		return Record{}, false, ErrCapacity
	}
	service.mu.Unlock()

	runID := service.config.IDGenerator()
	now := time.Now().UTC()
	record := Record{
		Source:   request.Source,
		Topology: Topology(request.Definition), ID: runID, OutputNodeID: request.Definition.OutputID(), Workflow: request.Definition.Name, Status: workflowruntime.RunPending,
		State: workflowruntime.Snapshot{Status: workflowruntime.RunPending, Nodes: pendingNodeSnapshots(request.Definition)}, CreatedAt: now,
		Outputs: map[string]any{}, NodeUsage: map[string]executor.Usage{},
	}
	var sourceVersion int64
	if seed != nil {
		record.State.ParentRunID = seed.parent
		sourceVersion = seed.version
		for id, node := range seed.nodes {
			record.State.Nodes[id] = node
		}
		record.Outputs = seed.outputs
	}
	version := int64(0)
	if service.repository == nil && service.config.Sessions != nil {
		c, done := service.persistenceContext()
		previous, created, e := service.config.Sessions.Reserve(c, record, request.IdempotencyKey, fingerprint)
		done()
		if e != nil {
			return Record{}, false, persistenceError(e)
		}
		if !created {
			return previous, false, nil
		}
	}
	if service.repository != nil {
		persistenceCtx, cancelPersistence := service.persistenceContext()
		persisted, created, err := service.repository.Create(persistenceCtx, PersistedRun{
			SourceVersion: sourceVersion, Record: record, Definition: request.Definition, Input: cloneMap(request.Input),
			IdempotencyKey: request.IdempotencyKey, RequestFingerprint: append([]byte(nil), fingerprint[:]...),
		})
		cancelPersistence()
		if err != nil {
			return Record{}, false, persistenceError(err)
		}
		if !created {
			return cloneRecord(persisted.Record), false, nil
		}
		record = persisted.Record
		version = persisted.Version
		if service.config.Sessions != nil {
			_ = service.snapshot(record, version)
		}
	}

	runCtx, cancel := context.WithCancel(service.ctx)
	stored := &storedRecord{
		record: record, cancel: cancel, idempotency: request.IdempotencyKey,
		fingerprint: fingerprint, version: version,
	}
	service.mu.Lock()
	service.records[runID] = stored
	service.idempotency[request.IdempotencyKey] = runID
	service.order = append(service.order, runID)
	service.mu.Unlock()
	service.startExecution(runCtx, stored, graph, cloneMap(request.Input))
	return cloneRecord(record), true, nil
}

func (service *Service) Get(runID string) (Record, error) {
	return service.GetContext(context.WithoutCancel(service.ctx), runID)
}

func (service *Service) GetContext(parent context.Context, runID string) (Record, error) {
	if service.repository != nil {
		persistenceCtx, cancelPersistence := context.WithTimeout(parent, service.config.PersistenceTimeout)
		defer cancelPersistence()
		run, err := service.repository.Get(persistenceCtx, runID)
		if err != nil {
			return Record{}, persistenceError(err)
		}
		record := cloneRecord(run.Record)
		if service.config.ResumeExecutionEnabled && record.Status == workflowruntime.RunFailed {
			for _, n := range run.Definition.Nodes {
				v := record.State.Nodes[n.ID]
				if v.Status == workflowruntime.NodeFailed && retryCandidate(n, v.Attempts) {
					record.RetryNodeID = n.ID
					break
				}
			}
		}
		return record, nil
	}
	service.mu.RLock()
	stored, exists := service.records[runID]
	if !exists && service.config.Sessions != nil {
		service.mu.RUnlock()
		c, done := context.WithTimeout(parent, service.config.PersistenceTimeout)
		defer done()
		record, e := service.config.Sessions.ReadRun(c, runID)
		if e != nil {
			return Record{}, persistenceError(e)
		}
		return record, nil
	}
	defer service.mu.RUnlock()
	if !exists {
		return Record{}, ErrRunNotFound
	}
	return cloneRecord(stored.record), nil
}

func (service *Service) Cancel(runID string) error {
	service.mu.RLock()
	if cancel, ok := service.active[runID]; ok {
		service.mu.RUnlock()
		cancel()
		return nil
	}
	stored, exists := service.records[runID]
	if !exists {
		service.mu.RUnlock()
		return ErrRunNotFound
	}
	status := stored.record.Status
	cancel := stored.cancel
	service.mu.RUnlock()
	if isTerminal(status) {
		return ErrRunTerminal
	}
	if status == workflowruntime.RunWaiting {
		completed := time.Now().UTC()
		return service.updateRecord(stored, func(record *Record) {
			record.Status = workflowruntime.RunCancelled
			record.State.Status = workflowruntime.RunCancelled
			record.CompletedAt = &completed
			record.Error = "cancelled while waiting"
		})
	}
	cancel()
	return nil
}

func (service *Service) Close() {
	_ = service.CloseContext(context.Background())
}

// CloseContext cancels execution once. Repeated callers share one drain
// signal, but each caller controls how long it waits for durable cleanup.
func (service *Service) CloseContext(ctx context.Context) error {
	service.closeOnce.Do(func() {
		service.drained = make(chan struct{})
		service.cancel()
		go func() {
			// Cross the admission barrier before Wait: an in-flight submit or
			// resume may still register work after the cancellation above.
			service.submitMu.Lock()
			service.submitMu.Unlock()
			service.wg.Wait()
			close(service.drained)
		}()
	})
	select {
	case <-service.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (service *Service) startExecution(ctx context.Context, stored *storedRecord, graph *dag.Graph, input map[string]any) {
	service.mu.Lock()
	service.active[stored.record.ID] = stored.cancel
	service.mu.Unlock()
	service.wg.Add(1)
	go service.execute(ctx, stored, graph, input)
}

func (service *Service) updateRecord(stored *storedRecord, change func(*Record)) error {
	stored.transitionMu.Lock()
	defer stored.transitionMu.Unlock()

	service.mu.RLock()
	next := cloneRecord(stored.record)
	expectedVersion := stored.version
	service.mu.RUnlock()
	change(&next)

	if service.repository != nil {
		persistenceCtx, cancelPersistence := service.persistenceContext()
		persisted, err := service.repository.Update(persistenceCtx, next, expectedVersion)
		cancelPersistence()
		if err != nil {
			service.databaseFault(next.ID, &next, expectedVersion)
			return err
		}
		next = persisted.Record
		expectedVersion = persisted.Version
	}

	if service.config.Sessions != nil {
		if service.repository == nil {
			expectedVersion++
		}
		if err := service.snapshot(next, expectedVersion); err != nil && service.repository == nil {
			service.deferWrite(stored, next, expectedVersion)
			return ErrPersistence
		}
	}
	service.mu.Lock()
	stored.record = next
	stored.version = expectedVersion
	service.mu.Unlock()
	return nil
}

func (service *Service) persistenceContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(service.ctx), service.config.PersistenceTimeout)
}

func (service *Service) recover() error {
	if service.repository == nil && service.config.Sessions != nil {
		return service.restoreSessions()
	}
	if service.repository == nil {
		return nil
	}
	persistenceCtx, cancelPersistence := service.persistenceContext()
	runs, err := service.repository.ListRecoverable(persistenceCtx, service.config.MaxRecords+1)
	cancelPersistence()
	if err != nil {
		return fmt.Errorf("runservice: list recoverable runs: %w", err)
	}
	if len(runs) > service.config.MaxRecords {
		return fmt.Errorf("runservice: recoverable run count exceeds capacity %d: %w", service.config.MaxRecords, ErrCapacity)
	}
	type pendingRun struct {
		ctx    context.Context
		stored *storedRecord
		graph  *dag.Graph
		input  map[string]any
	}
	var pending []pendingRun
	for _, run := range runs {
		var fingerprint [sha256.Size]byte
		copy(fingerprint[:], run.RequestFingerprint)
		runCtx, cancel := context.WithCancel(service.ctx)
		stored := &storedRecord{
			record: run.Record, cancel: cancel, idempotency: run.IdempotencyKey,
			fingerprint: fingerprint, version: run.Version,
		}
		service.records[run.Record.ID] = stored
		service.idempotency[run.IdempotencyKey] = run.Record.ID
		service.order = append(service.order, run.Record.ID)

		switch run.Record.Status {
		case workflowruntime.RunPending:
			graph, compileErr := dag.Compile(run.Definition)
			if compileErr != nil {
				cancel()
				return fmt.Errorf("runservice: compile recovered run %q: %w", run.Record.ID, compileErr)
			}
			pending = append(pending, pendingRun{runCtx, stored, graph, cloneMap(run.Input)})
		case workflowruntime.RunRunning:
			cancel()
			checkpointCtx, finishCheckpoints := service.persistenceContext()
			checkpoints, err := service.repository.ListNodeCheckpoints(checkpointCtx, run.Record.ID)
			finishCheckpoints()
			if err != nil {
				return fmt.Errorf("runservice: inspect interrupted run %q: %w", run.Record.ID, err)
			}
			waiting := false
			for _, checkpoint := range checkpoints {
				if checkpoint.QuotaDelay != nil {
					waiting = true
					break
				}
			}
			if waiting {
				if err := service.updateRecord(stored, func(record *Record) {
					record.Status = workflowruntime.RunWaiting
					record.State.Status = workflowruntime.RunWaiting
				}); err != nil {
					return fmt.Errorf("runservice: park interrupted run %q: %w", run.Record.ID, err)
				}
				continue
			}
			completed := time.Now().UTC()
			if err := service.updateRecord(stored, func(record *Record) {
				record.Status = workflowruntime.RunFailed
				record.State.Status = workflowruntime.RunFailed
				record.CompletedAt = &completed
				record.Error = "execution interrupted before a safe checkpoint"
				record.State.Diagnostic = &workflowruntime.Diagnostic{Code: "INTERRUPTED", Stage: "recovery", Message: "执行在服务中断时停止", Hint: "请检查安全恢复计划，确认外部操作是否已完成"}
			}); err != nil {
				return fmt.Errorf("runservice: fail interrupted run %q: %w", run.Record.ID, err)
			}
		case workflowruntime.RunWaiting:
			// Waiting runs remain durable until a resume or cancellation request arrives.
		}
	}
	// Finish populating the registry before recovered workers can update it.
	for _, run := range pending {
		service.startExecution(run.ctx, run.stored, run.graph, run.input)
	}
	return nil
}

func (service *Service) execute(ctx context.Context, stored *storedRecord, graph *dag.Graph, input map[string]any) {
	defer service.wg.Done()
	defer func() { service.mu.Lock(); delete(service.active, stored.record.ID); service.mu.Unlock() }()
	select {
	case service.sem <- struct{}{}:
		defer func() { <-service.sem }()
	case <-ctx.Done():
		service.finishCancelled(stored, ctx.Err())
		return
	}

	started := time.Now().UTC()
	runID := stored.record.ID
	workflowName := stored.record.Workflow
	if err := service.updateRecord(stored, func(record *Record) {
		record.Status = workflowruntime.RunRunning
		record.State.Status = workflowruntime.RunRunning
		record.StartedAt = &started
	}); err != nil {
		service.config.Logger.Error("workflow run start persistence failed", "run_id", runID, "error", err)
		return
	}
	service.config.Logger.Info("workflow run started", "run_id", runID, "workflow_id", reference(workflowName))

	var result scheduler.RunResult
	var runErr error
	parentID := stored.record.State.ParentRunID
	if parentID != "" {
		runner, ok := service.runner.(resumeRuntimeRunner)
		if !ok {
			runErr = ErrResumeUnsafe
			result.State = stored.record.State
			result.State.Status = workflowruntime.RunFailed
		} else {
			seed := scheduler.ResumeState{Snapshot: stored.record.State, Outputs: stored.record.Outputs}
			result, runErr = runner.RunWithResume(service.streamContext(ctx, runID), runID, graph, input, seed, service.tracedSink(workflowName, "", graph))
		}
		result.State.ParentRunID = parentID
	} else if runner, ok := service.runner.(runtimeEventRunner); ok {
		result, runErr = runner.RunWithEvents(service.streamContext(ctx, runID), runID, graph, input, service.tracedSink(workflowName, "", graph))
	} else {
		result, runErr = service.runner.Run(ctx, graph, input)
	}
	completed := time.Now().UTC()
	if err := service.updateRecord(stored, func(record *Record) {
		record.State = result.State
		record.Status = result.State.Status
		record.Outputs = cloneMap(result.Outputs)
		record.Usage = result.Usage
		record.NodeUsage = cloneUsage(result.NodeUsage)
		record.CompletedAt = &completed
		finishDiagnostic(record, runErr)
	}); err != nil {
		service.config.Logger.Error("workflow run completion persistence failed", "run_id", runID, "error", err)
		return
	}
	service.config.Logger.Info("workflow run completed", "run_id", runID, "workflow_id", reference(workflowName), "status", result.State.Status, "duration_ms", completed.Sub(started).Milliseconds(), "input_tokens", result.Usage.InputTokens, "output_tokens", result.Usage.OutputTokens)
}

func (service *Service) finishCancelled(stored *storedRecord, cause error) {
	completed := time.Now().UTC()
	if err := service.updateRecord(stored, func(record *Record) {
		record.Status = workflowruntime.RunCancelled
		record.State = workflowruntime.Snapshot{Status: workflowruntime.RunCancelled, ParentRunID: record.State.ParentRunID}
		record.CompletedAt = &completed
		record.Error = cause.Error()
		if record.StartedAt == nil {
			record.StartedAt = &completed
		}
	}); err != nil {
		service.config.Logger.Error("workflow cancellation persistence failed", "run_id", stored.record.ID, "error", err)
	}
}

func (service *Service) findIdempotent(key string, fingerprint [sha256.Size]byte) (Record, bool, error) {
	service.mu.RLock()
	defer service.mu.RUnlock()
	runID, exists := service.idempotency[key]
	if !exists {
		return Record{}, false, nil
	}
	stored := service.records[runID]
	if stored.fingerprint != fingerprint {
		return Record{}, true, ErrIdempotencyConflict
	}
	return cloneRecord(stored.record), true, nil
}

func (service *Service) evictOldestTerminalLocked() bool {
	for index, runID := range service.order {
		stored := service.records[runID]
		if !isTerminal(stored.record.Status) {
			continue
		}
		delete(service.records, runID)
		delete(service.idempotency, stored.idempotency)
		service.order = append(service.order[:index], service.order[index+1:]...)
		return true
	}
	return false
}

func requestFingerprint(request SubmitRequest) ([sha256.Size]byte, error) {
	encoded, err := json.Marshal(struct {
		Definition workflow.Definition `json:"definition"`
		Input      map[string]any      `json:"input"`
		Source     *WorkflowSource     `json:"workflow_source,omitempty"`
	}{Definition: request.Definition, Input: request.Input, Source: fingerprintSource(request.Source)})
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("runservice: fingerprint request: %w", err)
	}
	return sha256.Sum256(encoded), nil
}

func randomID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("run_fallback_%d_%d", time.Now().UTC().UnixNano(), fallbackIDSequence.Add(1))
	}
	return "run_" + hex.EncodeToString(buffer)
}

func cloneRecord(record Record) Record {
	record.Topology = cloneTopology(record.Topology)
	record.Outputs = cloneMap(record.Outputs)
	record.State.Nodes = cloneNodes(record.State.Nodes)
	if d := record.State.Diagnostic; d != nil {
		v := *d
		record.State.Diagnostic = &v
	}
	record.NodeUsage = cloneUsage(record.NodeUsage)
	return record
}

func cloneUsage(values map[string]executor.Usage) map[string]executor.Usage {
	if values == nil {
		return nil
	}
	cloned := make(map[string]executor.Usage, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func cloneMap(values map[string]any) map[string]any {
	if values == nil {
		return nil
	}
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func cloneNodes(values map[string]workflowruntime.NodeSnapshot) map[string]workflowruntime.NodeSnapshot {
	if values == nil {
		return nil
	}
	cloned := make(map[string]workflowruntime.NodeSnapshot, len(values))
	for key, value := range values {
		value.Attempts = append([]workflowruntime.Attempt(nil), value.Attempts...)
		for i, a := range value.Attempts {
			if d := a.Diagnostic; d != nil {
				v := *d
				value.Attempts[i].Diagnostic = &v
			}
		}
		cloned[key] = value
	}
	return cloned
}

func pendingNodeSnapshots(definition workflow.Definition) map[string]workflowruntime.NodeSnapshot {
	nodes := make(map[string]workflowruntime.NodeSnapshot, len(definition.Nodes))
	for _, node := range definition.Nodes {
		nodes[node.ID] = workflowruntime.NodeSnapshot{Status: workflowruntime.NodePending}
	}
	return nodes
}

func isTerminal(status workflowruntime.RunStatus) bool {
	return status == workflowruntime.RunSuccess || status == workflowruntime.RunFailed || status == workflowruntime.RunCancelled
}

func persistenceError(err error) error {
	if errors.Is(err, ErrResumeConflict) || errors.Is(err, ErrCorruptCheckpoint) || errors.Is(err, ErrRunNotFound) || errors.Is(err, ErrIdempotencyConflict) ||
		errors.Is(err, ErrVersionConflict) || errors.Is(err, ErrTransitionRejected) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrPersistence, err)
}

func (source WorkflowSource) valid() bool {
	switch source.Mode {
	case "draft":
		return source.Version == 0 && source.DraftVersion >= 0 && (source.DraftVersion == 0 || source.WorkflowID != "")
	case "published":
		return source.WorkspaceID != "" && source.WorkflowID != "" && source.Version > 0 && source.DraftVersion == 0
	default:
		return false
	}
}
func fingerprintSource(source WorkflowSource) *WorkflowSource {
	// Retain the existing raw-draft request fingerprint across upgrades.
	if source.WorkflowID == "" && source.Version == 0 && source.DraftVersion == 0 && (source.Mode == "" || source.Mode == "draft") {
		return nil
	}
	return &source
}
