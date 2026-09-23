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
}

var _ runservice.Repository = (*RunRepository)(nil)

func NewRunRepository(pool *pgxpool.Pool) (*RunRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres: pool is required")
	}
	return &RunRepository{queries: postgresql.New(pool)}, nil
}

func (repository *RunRepository) Create(ctx context.Context, run runservice.PersistedRun) (runservice.PersistedRun, bool, error) {
	parameters, err := createRunParams(run)
	if err != nil {
		return runservice.PersistedRun{}, false, err
	}
	row, err := repository.queries.CreateRun(ctx, parameters)
	if err == nil {
		created, decodeErr := decodeRun(row)
		return created, true, decodeErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, false, fmt.Errorf("postgres: create run: %w", err)
	}
	existing, err := repository.queries.GetRunByIdempotencyKey(ctx, run.IdempotencyKey)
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
	if err == nil {
		return decodeRun(row)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return runservice.PersistedRun{}, fmt.Errorf("postgres: update run: %w", err)
	}
	existing, getErr := repository.Get(ctx, record.ID)
	if getErr != nil {
		return runservice.PersistedRun{}, getErr
	}
	if existing.Version != expectedVersion {
		return runservice.PersistedRun{}, runservice.ErrVersionConflict
	}
	return runservice.PersistedRun{}, runservice.ErrTransitionRejected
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
	return postgresql.CreateRunParams{
		ID: run.Record.ID, WorkflowName: run.Record.Workflow, IdempotencyKey: run.IdempotencyKey,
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
		{row.Definition, &run.Definition}, {row.Input, &run.Input}, {row.State, &run.Record.State},
		{row.Outputs, &run.Record.Outputs}, {row.Usage, &run.Record.Usage}, {row.NodeUsage, &run.Record.NodeUsage},
	}
	for _, decoder := range decoders {
		if err := json.Unmarshal(decoder.data, decoder.target); err != nil {
			return runservice.PersistedRun{}, fmt.Errorf("postgres: decode run %q: %w", row.ID, err)
		}
	}
	return run, nil
}

func nullableTime(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *value, Valid: true}
}
