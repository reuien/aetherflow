package runservice

import (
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
	ErrRunNotFound         = errors.New("run not found")
	ErrCapacity            = errors.New("run registry capacity reached")
	ErrIdempotencyRequired = errors.New("idempotency key is required")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request")
	ErrRunTerminal         = errors.New("run is already terminal")
)

var fallbackIDSequence atomic.Uint64

type Runner interface {
	Run(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error)
}

type RunnerFunc func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error)

func (runner RunnerFunc) Run(ctx context.Context, graph *dag.Graph, input map[string]any) (scheduler.RunResult, error) {
	return runner(ctx, graph, input)
}

type Config struct {
	MaxRecords    int
	MaxConcurrent int
	IDGenerator   func() string
	Logger        *slog.Logger
}

type SubmitRequest struct {
	IdempotencyKey string
	Definition     workflow.Definition
	Input          map[string]any
}

type Record struct {
	ID          string                    `json:"id"`
	Workflow    string                    `json:"workflow"`
	Status      workflowruntime.RunStatus `json:"status"`
	State       workflowruntime.Snapshot  `json:"state"`
	Outputs     map[string]any            `json:"outputs,omitempty"`
	Usage       executor.Usage            `json:"usage"`
	NodeUsage   map[string]executor.Usage `json:"node_usage,omitempty"`
	Error       string                    `json:"error,omitempty"`
	CreatedAt   time.Time                 `json:"created_at"`
	StartedAt   *time.Time                `json:"started_at,omitempty"`
	CompletedAt *time.Time                `json:"completed_at,omitempty"`
}

type storedRecord struct {
	record      Record
	cancel      context.CancelFunc
	idempotency string
	fingerprint [sha256.Size]byte
}

type Service struct {
	ctx    context.Context
	cancel context.CancelFunc
	runner Runner
	config Config
	sem    chan struct{}

	mu          sync.RWMutex
	records     map[string]*storedRecord
	idempotency map[string]string
	order       []string
	wg          sync.WaitGroup
	closeOnce   sync.Once
}

func New(parent context.Context, runner Runner, config Config) (*Service, error) {
	if parent == nil || runner == nil {
		return nil, errors.New("runservice: parent context and runner are required")
	}
	if config.MaxRecords <= 0 || config.MaxConcurrent <= 0 || config.MaxConcurrent > config.MaxRecords {
		return nil, errors.New("runservice: invalid capacity configuration")
	}
	if config.IDGenerator == nil {
		config.IDGenerator = randomID
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(parent)
	return &Service{
		ctx: ctx, cancel: cancel, runner: runner, config: config,
		sem: make(chan struct{}, config.MaxConcurrent), records: make(map[string]*storedRecord),
		idempotency: make(map[string]string), order: make([]string, 0, config.MaxRecords),
	}, nil
}

func (service *Service) Submit(request SubmitRequest) (Record, bool, error) {
	if request.IdempotencyKey == "" {
		return Record{}, false, ErrIdempotencyRequired
	}
	if err := workflow.ValidateInput(request.Definition, request.Input); err != nil {
		return Record{}, false, err
	}
	fingerprint, err := requestFingerprint(request)
	if err != nil {
		return Record{}, false, err
	}
	if record, found, err := service.findIdempotent(request.IdempotencyKey, fingerprint); found || err != nil {
		return record, false, err
	}
	graph, err := dag.Compile(request.Definition)
	if err != nil {
		return Record{}, false, err
	}

	service.mu.Lock()
	defer service.mu.Unlock()
	if runID, exists := service.idempotency[request.IdempotencyKey]; exists {
		stored := service.records[runID]
		if stored.fingerprint != fingerprint {
			return Record{}, false, ErrIdempotencyConflict
		}
		return cloneRecord(stored.record), false, nil
	}
	if len(service.records) >= service.config.MaxRecords && !service.evictOldestTerminalLocked() {
		return Record{}, false, ErrCapacity
	}

	runID := service.config.IDGenerator()
	runCtx, cancel := context.WithCancel(service.ctx)
	now := time.Now().UTC()
	stored := &storedRecord{
		record: Record{
			ID:        runID,
			Workflow:  request.Definition.Name,
			Status:    workflowruntime.RunPending,
			State:     workflowruntime.Snapshot{Status: workflowruntime.RunPending},
			CreatedAt: now,
			Outputs:   map[string]any{},
			NodeUsage: map[string]executor.Usage{},
		},
		cancel: cancel, idempotency: request.IdempotencyKey, fingerprint: fingerprint,
	}
	service.records[runID] = stored
	service.idempotency[request.IdempotencyKey] = runID
	service.order = append(service.order, runID)
	service.wg.Add(1)
	go service.execute(runCtx, stored, graph, cloneMap(request.Input))
	return cloneRecord(stored.record), true, nil
}

func (service *Service) Get(runID string) (Record, error) {
	service.mu.RLock()
	defer service.mu.RUnlock()
	stored, exists := service.records[runID]
	if !exists {
		return Record{}, ErrRunNotFound
	}
	return cloneRecord(stored.record), nil
}

func (service *Service) Cancel(runID string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	stored, exists := service.records[runID]
	if !exists {
		return ErrRunNotFound
	}
	if isTerminal(stored.record.Status) {
		return ErrRunTerminal
	}
	stored.cancel()
	return nil
}

func (service *Service) Close() {
	service.closeOnce.Do(func() {
		service.cancel()
		service.wg.Wait()
	})
}

func (service *Service) execute(ctx context.Context, stored *storedRecord, graph *dag.Graph, input map[string]any) {
	defer service.wg.Done()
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
	service.mu.Lock()
	stored.record.Status = workflowruntime.RunRunning
	stored.record.StartedAt = &started
	service.mu.Unlock()
	service.config.Logger.Info("workflow run started", "run_id", runID, "workflow", workflowName)

	result, runErr := service.runner.Run(ctx, graph, input)
	completed := time.Now().UTC()
	service.mu.Lock()
	stored.record.State = result.State
	stored.record.Status = result.State.Status
	stored.record.Outputs = cloneMap(result.Outputs)
	stored.record.Usage = result.Usage
	stored.record.NodeUsage = cloneUsage(result.NodeUsage)
	stored.record.CompletedAt = &completed
	if runErr != nil {
		stored.record.Error = runErr.Error()
	}
	service.mu.Unlock()
	service.config.Logger.Info("workflow run completed", "run_id", runID, "workflow", workflowName, "status", result.State.Status, "duration_ms", completed.Sub(started).Milliseconds(), "input_tokens", result.Usage.InputTokens, "output_tokens", result.Usage.OutputTokens)
}

func (service *Service) finishCancelled(stored *storedRecord, cause error) {
	completed := time.Now().UTC()
	service.mu.Lock()
	stored.record.Status = workflowruntime.RunCancelled
	stored.record.State = workflowruntime.Snapshot{Status: workflowruntime.RunCancelled}
	stored.record.CompletedAt = &completed
	stored.record.Error = cause.Error()
	service.mu.Unlock()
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
	}{Definition: request.Definition, Input: request.Input})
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
	record.Outputs = cloneMap(record.Outputs)
	record.State.Nodes = cloneNodes(record.State.Nodes)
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
		cloned[key] = value
	}
	return cloned
}

func isTerminal(status workflowruntime.RunStatus) bool {
	return status == workflowruntime.RunSuccess || status == workflowruntime.RunFailed || status == workflowruntime.RunCancelled
}
