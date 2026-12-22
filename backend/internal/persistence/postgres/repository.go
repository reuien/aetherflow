package postgres

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	postgresql "github.com/reuien/aetherflow/internal/persistence/postgres/generated"
	"github.com/reuien/aetherflow/internal/runservice"
	workflowruntime "github.com/reuien/aetherflow/internal/runtime"
)

type RunRepository struct {
	queries *postgresql.Queries
	pool    *pgxpool.Pool
}

var _ runservice.Repository = (*RunRepository)(nil)

func NewRunRepository(pool *pgxpool.Pool) (*RunRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres: pool is required")
	}
	return &RunRepository{queries: postgresql.New(pool), pool: pool}, nil
}

func (repository *RunRepository) ClaimRun(ctx context.Context, runID, owner string, leaseUntil time.Time) (runservice.RunClaim, error) {
	var claim runservice.RunClaim
	err := repository.pool.QueryRow(ctx, `update workflow_runs
set resume_owner = $2, resume_lease_until = $3,
    resume_generation = case when resume_owner = $2 then resume_generation else resume_generation + 1 end,
    updated_at = now()
where id = $1 and status in ('PENDING', 'RUNNING', 'WAITING', 'FAILED')
  and (resume_owner is null or resume_lease_until < now() or resume_owner = $2)
returning id, resume_owner, resume_lease_until, resume_generation`, runID, owner, leaseUntil).
		Scan(&claim.RunID, &claim.Owner, &claim.LeaseUntil, &claim.Generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return runservice.RunClaim{}, runservice.ErrVersionConflict
	}
	if err != nil {
		return runservice.RunClaim{}, fmt.Errorf("postgres: claim run: %w", err)
	}
	return claim, nil
}

func (repository *RunRepository) ReleaseRun(ctx context.Context, runID, owner string) error {
	result, err := repository.pool.Exec(ctx, `update workflow_runs set resume_owner = null, resume_lease_until = null, updated_at = now() where id = $1 and resume_owner = $2`, runID, owner)
	if err != nil {
		return fmt.Errorf("postgres: release run claim: %w", err)
	}
	if result.RowsAffected() != 1 {
		return runservice.ErrVersionConflict
	}
	return nil
}

func (repository *RunRepository) ClaimNode(ctx context.Context, claim runservice.NodeClaim) (runservice.NodeCheckpoint, error) {
	var checkpoint runservice.NodeCheckpoint
	var status string
	var attempts, output, usage []byte
	err := repository.pool.QueryRow(ctx, `update workflow_run_nodes
set status = 'RUNNING', claim_owner = $3, claim_lease_until = $4,
    logical_execution_generation = $5, execution_key = $6,
    version = version + 1, updated_at = now()
where run_id = $1 and node_id = $2 and version = $7
  and exists (select 1 from workflow_runs where id = $1 and resume_owner = $3 and resume_lease_until > now())
  and status in ('PENDING', 'READY', 'RUNNING', 'RETRYING')
  and (claim_owner is null or claim_lease_until < now() or claim_owner = $3)
  and (execution_key is null or execution_key = $8)
returning run_id, node_id, status, attempts, output, usage, error, version,
          started_at, completed_at, logical_execution_generation, execution_key`,
		claim.RunID, claim.NodeID, claim.Owner, claim.LeaseUntil, claim.LogicalExecutionGeneration, claim.ExecutionKey, claim.ExpectedVersion, claim.ExpectedExecutionKey).
		Scan(&checkpoint.RunID, &checkpoint.NodeID, &status, &attempts, &output, &usage, &checkpoint.Error, &checkpoint.Version, &checkpoint.StartedAt, &checkpoint.CompletedAt, &checkpoint.LogicalExecutionGeneration, &checkpoint.ExecutionKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return runservice.NodeCheckpoint{}, runservice.ErrVersionConflict
	}
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: claim node: %w", err)
	}
	checkpoint.Status = workflowruntime.NodeStatus(status)
	if err := json.Unmarshal(attempts, &checkpoint.Attempts); err != nil {
		return runservice.NodeCheckpoint{}, err
	}
	if len(output) > 0 {
		if err := json.Unmarshal(output, &checkpoint.Output); err != nil {
			return runservice.NodeCheckpoint{}, err
		}
	}
	if err := json.Unmarshal(usage, &checkpoint.Usage); err != nil {
		return runservice.NodeCheckpoint{}, err
	}
	return checkpoint, nil
}

func (repository *RunRepository) SaveResumeAttempt(ctx context.Context, checkpoint runservice.NodeCheckpoint, expectedVersion int64, owner string) (runservice.NodeCheckpoint, error) {
	attempts, err := json.Marshal(checkpoint.Attempts)
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: encode resume attempts: %w", err)
	}
	var rowData postgresql.WorkflowRunNode
	err = repository.pool.QueryRow(ctx, `update workflow_run_nodes
set attempts = $3, started_at = $4, quota_not_before = null, quota_deadline = null, version = version + 1, updated_at = now()
where run_id = $1 and node_id = $2 and version = $5 and status = 'RUNNING' and claim_owner = $6 and claim_lease_until > now()
 and exists (select 1 from workflow_runs where id=$1 and resume_owner=$6 and resume_lease_until > now())
returning run_id, node_id, status, attempts, output, usage, error, version, created_at, started_at, completed_at, updated_at, logical_execution_generation, execution_key, claim_owner, claim_lease_until`,
		checkpoint.RunID, checkpoint.NodeID, attempts, nullableTime(checkpoint.StartedAt), expectedVersion, owner).Scan(
		&rowData.RunID, &rowData.NodeID, &rowData.Status, &rowData.Attempts, &rowData.Output, &rowData.Usage, &rowData.Error,
		&rowData.Version, &rowData.CreatedAt, &rowData.StartedAt, &rowData.CompletedAt, &rowData.UpdatedAt,
		&rowData.LogicalExecutionGeneration, &rowData.ExecutionKey, &rowData.ClaimOwner, &rowData.ClaimLeaseUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return runservice.NodeCheckpoint{}, runservice.ErrVersionConflict
	}
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: save resume attempt: %w", err)
	}
	return decodeNodeCheckpoint(rowData)
}

func (repository *RunRepository) Create(ctx context.Context, run runservice.PersistedRun) (runservice.PersistedRun, bool, error) {
	parameters, err := createRunParams(run)
	if err != nil {
		return runservice.PersistedRun{}, false, err
	}
	queries := repository.queries
	var tx pgx.Tx
	if parent := run.Record.State.ParentRunID; parent != "" {
		tx, err = repository.pool.Begin(ctx)
		if err != nil {
			return runservice.PersistedRun{}, false, err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			_ = tx.Rollback(cleanup)
		}()
		queries = postgresql.New(tx)
		var locked string
		err = tx.QueryRow(ctx, `select id from workflow_runs where id=$1 and status='FAILED' and version=$2 and (resume_owner is null or resume_lease_until<now()) for update`, parent, run.SourceVersion).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return runservice.PersistedRun{}, false, runservice.ErrResumeConflict
		}
		if err != nil {
			return runservice.PersistedRun{}, false, err
		}
	}
	row, err := queries.CreateRun(ctx, parameters)
	if err == nil {
		created, decodeErr := decodeRun(row)
		if tx != nil && decodeErr == nil {
			// Seed immutable terminal nodes atomically with the child. Never inherit leases or usage charges.
			tag, e := tx.Exec(ctx, `insert into workflow_run_nodes(run_id,node_id,status,attempts,output,version,started_at,completed_at)
 select $1,node_id,status,attempts,output,1,started_at,completed_at from workflow_run_nodes
 where run_id=$2 and status in ('SUCCESS','SKIPPED')`, run.Record.ID, run.Record.State.ParentRunID)
			if e != nil {
				return runservice.PersistedRun{}, false, e
			}
			var expected int64
			for _, node := range run.Record.State.Nodes {
				if node.Status == workflowruntime.NodeSuccess || node.Status == workflowruntime.NodeSkipped {
					expected++
				}
			}
			if tag.RowsAffected() != expected {
				return runservice.PersistedRun{}, false, runservice.ErrCorruptCheckpoint
			}
			if e = tx.Commit(ctx); e != nil {
				return runservice.PersistedRun{}, false, e
			}
		}
		return created, true, decodeErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, false, fmt.Errorf("postgres: create run: %w", err)
	}
	existing, err := queries.GetRunByIdempotencyKey(ctx, run.IdempotencyKey)
	if err != nil {
		return runservice.PersistedRun{}, false, fmt.Errorf("postgres: read idempotent run: %w", err)
	}
	if subtle.ConstantTimeCompare(existing.RequestFingerprint, run.RequestFingerprint) != 1 {
		return runservice.PersistedRun{}, false, runservice.ErrIdempotencyConflict
	}
	decoded, err := decodeRun(existing)
	return decoded, false, err
}

func (repository *RunRepository) Get(ctx context.Context, runID string) (runservice.PersistedRun, error) {
	row, err := repository.queries.GetRun(ctx, runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, runservice.ErrRunNotFound
	}
	if err != nil {
		return runservice.PersistedRun{}, fmt.Errorf("postgres: get run: %w", err)
	}
	return decodeRun(row)
}

func (repository *RunRepository) GetByIdempotencyKey(ctx context.Context, key string) (runservice.PersistedRun, error) {
	row, err := repository.queries.GetRunByIdempotencyKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, runservice.ErrRunNotFound
	}
	if err != nil {
		return runservice.PersistedRun{}, fmt.Errorf("postgres: get run by idempotency key: %w", err)
	}
	return decodeRun(row)
}

func (repository *RunRepository) SaveNodeCheckpoint(ctx context.Context, checkpoint runservice.NodeCheckpoint, expectedVersion int64) (runservice.NodeCheckpoint, error) {
	if delay := checkpoint.QuotaDelay; delay != nil {
		row, err := repository.queries.SaveQuotaDeferral(ctx, postgresql.SaveQuotaDeferralParams{
			RunID: checkpoint.RunID, NodeID: checkpoint.NodeID, ExpectedVersion: expectedVersion,
			QuotaNotBefore: nullableTime(&delay.NotBefore), QuotaDeadline: nullableTime(&delay.Deadline),
			ResumeOwner: checkpoint.ResumeOwner,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return runservice.NodeCheckpoint{}, runservice.ErrVersionConflict
		}
		if err != nil {
			return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: save quota deferral: %w", err)
		}
		return decodeNodeCheckpoint(row)
	}
	attempts, err := json.Marshal(checkpoint.Attempts)
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: encode node attempts: %w", err)
	}
	output, err := json.Marshal(checkpoint.Output)
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: encode node output: %w", err)
	}
	usage, err := json.Marshal(checkpoint.Usage)
	if err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: encode node usage: %w", err)
	}
	row, err := repository.queries.SaveNodeCheckpoint(ctx, postgresql.SaveNodeCheckpointParams{
		RunID: checkpoint.RunID, NodeID: checkpoint.NodeID, Status: string(checkpoint.Status),
		Attempts: attempts, Output: output, Usage: usage, Error: checkpoint.Error,
		StartedAt: nullableTime(checkpoint.StartedAt), CompletedAt: nullableTime(checkpoint.CompletedAt),
		ExpectedVersion: expectedVersion, ResumeOwner: checkpoint.ResumeOwner,
	})
	if err == nil {
		return decodeNodeCheckpoint(row)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: save node checkpoint: %w", err)
	}
	existing, getErr := repository.queries.GetRunNode(ctx, postgresql.GetRunNodeParams{
		RunID: checkpoint.RunID, NodeID: checkpoint.NodeID,
	})
	if errors.Is(getErr, pgx.ErrNoRows) {
		return runservice.NodeCheckpoint{}, runservice.ErrTransitionRejected
	}
	if getErr != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: read rejected node checkpoint: %w", getErr)
	}
	if existing.Version != expectedVersion {
		return runservice.NodeCheckpoint{}, runservice.ErrVersionConflict
	}
	return runservice.NodeCheckpoint{}, runservice.ErrTransitionRejected
}

func (repository *RunRepository) ListNodeCheckpoints(ctx context.Context, runID string) ([]runservice.NodeCheckpoint, error) {
	rows, err := repository.queries.ListRunNodes(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list node checkpoints: %w", err)
	}
	checkpoints := make([]runservice.NodeCheckpoint, 0, len(rows))
	for _, row := range rows {
		checkpoint, err := decodeNodeCheckpoint(row)
		if err != nil {
			return nil, err
		}
		checkpoints = append(checkpoints, checkpoint)
	}
	return checkpoints, nil
}

func (repository *RunRepository) Update(ctx context.Context, record runservice.Record, expectedVersion int64) (runservice.PersistedRun, error) {
	state, outputs, usage, nodeUsage, err := encodeRecordPayloads(record)
	if err != nil {
		return runservice.PersistedRun{}, err
	}
	row, err := repository.queries.UpdateRunState(ctx, postgresql.UpdateRunStateParams{
		NewStatus: string(record.Status), State: state, Outputs: outputs, Usage: usage,
		NodeUsage: nodeUsage, Error: record.Error, StartedAt: nullableTime(record.StartedAt),
		CompletedAt: nullableTime(record.CompletedAt), ID: record.ID, ExpectedVersion: expectedVersion,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, fmt.Errorf("postgres: update run: %w", err)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		existingRow, getErr := repository.queries.GetRun(ctx, record.ID)
		if errors.Is(getErr, pgx.ErrNoRows) {
			return runservice.PersistedRun{}, runservice.ErrRunNotFound
		}
		if getErr != nil {
			return runservice.PersistedRun{}, fmt.Errorf("postgres: get run after rejected update: %w", getErr)
		}
		existing, getErr := decodeRun(existingRow)
		if getErr != nil {
			return runservice.PersistedRun{}, getErr
		}
		if existing.Version != expectedVersion {
			return runservice.PersistedRun{}, runservice.ErrVersionConflict
		}
		return runservice.PersistedRun{}, runservice.ErrTransitionRejected
	}
	return decodeRun(row)
}

func (repository *RunRepository) ListRecoverable(ctx context.Context, limit int) ([]runservice.PersistedRun, error) {
	if limit <= 0 || int64(limit) > int64(^uint32(0)>>1) {
		return nil, errors.New("postgres: recovery limit must fit a positive int32")
	}
	rows, err := repository.queries.ListRecoverableRuns(ctx, int32(limit))
	if err != nil {
		return nil, fmt.Errorf("postgres: list recoverable runs: %w", err)
	}
	runs := make([]runservice.PersistedRun, 0, len(rows))
	for _, row := range rows {
		run, err := decodeRun(row)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func createRunParams(run runservice.PersistedRun) (postgresql.CreateRunParams, error) {
	definition, err := json.Marshal(run.Definition)
	if err != nil {
		return postgresql.CreateRunParams{}, fmt.Errorf("postgres: encode workflow definition: %w", err)
	}
	input, err := json.Marshal(run.Input)
	if err != nil {
		return postgresql.CreateRunParams{}, fmt.Errorf("postgres: encode workflow input: %w", err)
	}
	state, outputs, usage, nodeUsage, err := encodeRecordPayloads(run.Record)
	if err != nil {
		return postgresql.CreateRunParams{}, err
	}
	source := run.Record.Source
	if source.Mode == "" {
		source.Mode = "draft"
	}
	sourceJSON, err := json.Marshal(source)
	if err != nil {
		return postgresql.CreateRunParams{}, err
	}
	return postgresql.CreateRunParams{
		WorkflowSource: sourceJSON,
		ID:             run.Record.ID, WorkflowName: run.Record.Workflow, IdempotencyKey: run.IdempotencyKey,
		RequestFingerprint: run.RequestFingerprint, Definition: definition, Input: input,
		Status: string(run.Record.Status), State: state, Outputs: outputs, Usage: usage,
		NodeUsage: nodeUsage, Error: run.Record.Error, CreatedAt: pgtype.Timestamptz{Time: run.Record.CreatedAt, Valid: true},
		StartedAt: nullableTime(run.Record.StartedAt), CompletedAt: nullableTime(run.Record.CompletedAt),
	}, nil
}

func encodeRecordPayloads(record runservice.Record) ([]byte, []byte, []byte, []byte, error) {
	values := []any{record.State, record.Outputs, record.Usage, record.NodeUsage}
	encoded := make([][]byte, len(values))
	for index, value := range values {
		payload, err := json.Marshal(value)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("postgres: encode run payload: %w", err)
		}
		encoded[index] = payload
	}
	return encoded[0], encoded[1], encoded[2], encoded[3], nil
}

func decodeRun(row postgresql.WorkflowRun) (runservice.PersistedRun, error) {
	run := runservice.PersistedRun{
		IdempotencyKey: row.IdempotencyKey, RequestFingerprint: append([]byte(nil), row.RequestFingerprint...),
		Version: row.Version,
		Record:  runservice.Record{ID: row.ID, Workflow: row.WorkflowName, Error: row.Error, CreatedAt: row.CreatedAt.Time},
	}
	run.Record.Status = workflowruntime.RunStatus(row.Status)
	if row.StartedAt.Valid {
		run.Record.StartedAt = &row.StartedAt.Time
	}
	if row.CompletedAt.Valid {
		run.Record.CompletedAt = &row.CompletedAt.Time
	}
	decoders := []struct {
		data   []byte
		target any
	}{
		{row.WorkflowSource, &run.Record.Source}, {row.Definition, &run.Definition}, {row.Input, &run.Input}, {row.State, &run.Record.State},
		{row.Outputs, &run.Record.Outputs}, {row.Usage, &run.Record.Usage}, {row.NodeUsage, &run.Record.NodeUsage},
	}
	for _, decoder := range decoders {
		if err := json.Unmarshal(decoder.data, decoder.target); err != nil {
			return runservice.PersistedRun{}, fmt.Errorf("postgres: decode run %q: %w", row.ID, err)
		}
	}
	run.Record.Topology = runservice.Topology(run.Definition)
	run.Record.OutputNodeID = run.Definition.OutputID()
	return run, nil
}

func decodeNodeCheckpoint(row postgresql.WorkflowRunNode) (runservice.NodeCheckpoint, error) {
	checkpoint := runservice.NodeCheckpoint{
		RunID: row.RunID, NodeID: row.NodeID, Status: workflowruntime.NodeStatus(row.Status),
		Error: row.Error, Version: row.Version,
		LogicalExecutionGeneration: row.LogicalExecutionGeneration,
	}
	if row.QuotaNotBefore.Valid && row.QuotaDeadline.Valid {
		checkpoint.QuotaDelay = &workflowruntime.QuotaDelay{NotBefore: row.QuotaNotBefore.Time, Deadline: row.QuotaDeadline.Time}
	}
	if row.ExecutionKey != nil {
		checkpoint.ExecutionKey = *row.ExecutionKey
	}
	if row.StartedAt.Valid {
		checkpoint.StartedAt = &row.StartedAt.Time
	}
	if row.CompletedAt.Valid {
		checkpoint.CompletedAt = &row.CompletedAt.Time
	}
	if err := json.Unmarshal(row.Attempts, &checkpoint.Attempts); err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: decode node %q attempts: %w", row.NodeID, err)
	}
	if len(row.Output) > 0 {
		if err := json.Unmarshal(row.Output, &checkpoint.Output); err != nil {
			return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: decode node %q output: %w", row.NodeID, err)
		}
	}
	if err := json.Unmarshal(row.Usage, &checkpoint.Usage); err != nil {
		return runservice.NodeCheckpoint{}, fmt.Errorf("postgres: decode node %q usage: %w", row.NodeID, err)
	}
	return checkpoint, nil
}

func nullableTime(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *value, Valid: true}
}
