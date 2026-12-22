package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/reuien/aetherflow/internal/pagination"
	postgresql "github.com/reuien/aetherflow/internal/persistence/postgres/generated"
	"github.com/reuien/aetherflow/internal/runservice"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

type DraftRepository struct {
	pool    *pgxpool.Pool
	queries *postgresql.Queries
}

var _ workflowcatalog.Repository = (*DraftRepository)(nil)
var _ runservice.HistoryRepository = (*RunRepository)(nil)

func NewDraftRepository(pool *pgxpool.Pool) (*DraftRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres: draft pool is required")
	}
	return &DraftRepository{queries: postgresql.New(pool), pool: pool}, nil
}

func (repository *DraftRepository) Create(ctx context.Context, draft workflowcatalog.Draft) (workflowcatalog.Draft, bool, error) {
	row, err := repository.queries.CreateDraft(ctx, postgresql.CreateDraftParams{
		ID: draft.ID, Name: draft.Name, Description: draft.Description, Definition: draft.Definition,
		CreationKey: draft.CreationKey, CreationFingerprint: draft.Fingerprint,
		CreatedAt: nullableTime(&draft.CreatedAt), UpdatedAt: nullableTime(&draft.UpdatedAt),
	})
	if err == nil {
		return decodeDraft(row), true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return workflowcatalog.Draft{}, false, fmt.Errorf("postgres: create draft: %w", err)
	}
	existing, err := repository.queries.GetDraftByKey(ctx, draft.CreationKey)
	if err != nil {
		return workflowcatalog.Draft{}, false, fmt.Errorf("postgres: read duplicate draft: %w", err)
	}
	if !bytes.Equal(existing.CreationFingerprint, draft.Fingerprint) {
		return workflowcatalog.Draft{}, false, workflowcatalog.ErrIdempotencyConflict
	}
	return decodeDraft(existing), false, nil
}

func (repository *DraftRepository) Get(ctx context.Context, id string) (workflowcatalog.Draft, error) {
	row, err := repository.queries.GetDraft(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return workflowcatalog.Draft{}, workflowcatalog.ErrNotFound
	}
	if err != nil {
		return workflowcatalog.Draft{}, fmt.Errorf("postgres: get draft: %w", err)
	}
	return decodeDraft(row), nil
}

func (repository *DraftRepository) Update(ctx context.Context, draft workflowcatalog.Draft, version int64) (workflowcatalog.Draft, error) {
	row, err := repository.queries.UpdateDraft(ctx, postgresql.UpdateDraftParams{
		ID: draft.ID, Name: draft.Name, Description: draft.Description, Definition: draft.Definition,
		UpdatedAt: nullableTime(&draft.UpdatedAt), ExpectedVersion: version,
	})
	if err != nil {
		return workflowcatalog.Draft{}, repository.mutationError(ctx, draft.ID, err)
	}
	return decodeDraft(row), nil
}

func (repository *DraftRepository) Delete(ctx context.Context, id string, version int64) error {
	_, err := repository.queries.DeleteDraft(ctx, postgresql.DeleteDraftParams{ID: id, ExpectedVersion: version})
	if err == nil {
		return nil
	}
	return repository.mutationError(ctx, id, err)
}

func (repository *DraftRepository) mutationError(ctx context.Context, id string, err error) error {
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("postgres: mutate draft: %w", err)
	}
	if _, err := repository.Get(ctx, id); err != nil {
		return err
	}
	return workflowcatalog.ErrConflict
}

func (repository *DraftRepository) List(ctx context.Context, query workflowcatalog.ListQuery) ([]workflowcatalog.Summary, error) {
	if query.Limit < 1 || query.Limit > 101 {
		return nil, pagination.ErrInvalid
	}
	parameters := postgresql.ListDraftsParams{PageLimit: int32(query.Limit)}
	if query.After != nil {
		parameters.BeforeTime = nullableTime(&query.After.CreatedAt)
		parameters.BeforeID = query.After.ID
	}
	rows, err := repository.queries.ListDrafts(ctx, parameters)
	if err != nil {
		return nil, fmt.Errorf("postgres: list drafts: %w", err)
	}
	result := make([]workflowcatalog.Summary, 0, len(rows))
	for _, row := range rows {
		result = append(result, workflowcatalog.Summary{ID: row.ID, Name: row.Name, Description: row.Description, Version: row.Version, CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time})
	}
	return result, nil
}

func decodeDraft(row postgresql.WorkflowDraft) workflowcatalog.Draft {
	return workflowcatalog.Draft{
		Summary:    workflowcatalog.Summary{ID: row.ID, Name: row.Name, Description: row.Description, Version: row.Version, CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time},
		Definition: append([]byte(nil), row.Definition...), CreationKey: row.CreationKey, Fingerprint: append([]byte(nil), row.CreationFingerprint...),
	}
}

func (repository *RunRepository) ListRuns(ctx context.Context, query runservice.HistoryQuery) ([]runservice.RunSummary, error) {
	if query.Limit < 1 || query.Limit > 101 {
		return nil, pagination.ErrInvalid
	}
	parameters := postgresql.ListRunHistoryParams{StatusFilter: string(query.Status), WorkflowFilter: query.Workflow, PageLimit: int32(query.Limit)}
	if query.After != nil {
		parameters.BeforeTime = nullableTime(&query.After.CreatedAt)
		parameters.BeforeID = query.After.ID
	}
	rows, err := repository.queries.ListRunHistory(ctx, parameters)
	if err != nil {
		return nil, fmt.Errorf("postgres: list run history: %w", err)
	}
	result := make([]runservice.RunSummary, 0, len(rows))
	for _, row := range rows {
		summary := runservice.RunSummary{ID: row.ID, Workflow: row.WorkflowName, Status: rt.RunStatus(row.Status), CreatedAt: row.CreatedAt.Time, StartedAt: historyTimestamp(row.StartedAt), CompletedAt: historyTimestamp(row.CompletedAt)}
		if err := json.Unmarshal(row.WorkflowSource, &summary.Source); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(row.Usage, &summary.Usage); err != nil {
			return nil, fmt.Errorf("postgres: decode run history usage: %w", err)
		}
		result = append(result, summary)
	}
	return result, nil
}

func historyTimestamp(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}
