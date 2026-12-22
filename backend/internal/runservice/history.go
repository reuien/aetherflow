package runservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/pagination"
	rt "github.com/reuien/aetherflow/internal/runtime"
)

// RunSummary omits workflow definitions, inputs and outputs from history pages.
type RunSummary struct {
	Source      WorkflowSource `json:"workflow_source"`
	ID          string         `json:"id"`
	Workflow    string         `json:"workflow"`
	Status      rt.RunStatus   `json:"status"`
	Usage       executor.Usage `json:"usage"`
	CreatedAt   time.Time      `json:"created_at"`
	StartedAt   *time.Time     `json:"started_at,omitempty"`
	CompletedAt *time.Time     `json:"completed_at,omitempty"`
}

type RunListRequest struct {
	Limit    int
	Cursor   string
	Status   rt.RunStatus
	Workflow string
}

type HistoryQuery struct {
	Limit    int
	After    *pagination.Key
	Status   rt.RunStatus
	Workflow string
}

// HistoryRepository is an optional read-only boundary for persistent run listings.
type HistoryRepository interface {
	ListRuns(context.Context, HistoryQuery) ([]RunSummary, error)
}

type RunPage struct {
	Items      []RunSummary `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

func (service *Service) ListRuns(ctx context.Context, request RunListRequest) (RunPage, error) {
	if err := ctx.Err(); err != nil {
		return RunPage{}, err
	}
	if !utf8.ValidString(request.Workflow) || !validRunFilter(request.Status) {
		return RunPage{}, pagination.ErrInvalid
	}
	filters, _ := json.Marshal([]string{string(request.Status), request.Workflow})
	digest := sha256.Sum256(filters)
	scope := "runs:" + hex.EncodeToString(digest[:])
	limit, after, err := pagination.Parse(request.Limit, request.Cursor, scope)
	if err != nil {
		return RunPage{}, err
	}
	query := HistoryQuery{Limit: limit + 1, After: after, Status: request.Status, Workflow: request.Workflow}
	var items []RunSummary
	if service.repository != nil {
		repository, ok := service.repository.(HistoryRepository)
		if !ok {
			return RunPage{}, ErrReconstructionUnavailable
		}
		queryCtx, cancel := context.WithTimeout(ctx, service.config.PersistenceTimeout)
		defer cancel()
		items, err = repository.ListRuns(queryCtx, query)
		if err != nil {
			return RunPage{}, errors.Join(ErrPersistence, err)
		}
	} else {
		items = service.memoryHistory(query)
	}
	page := RunPage{Items: items}
	if page.Items == nil {
		page.Items = []RunSummary{}
	}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor, err = pagination.Encode(scope, pagination.Key{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	return page, err
}

func (service *Service) memoryHistory(query HistoryQuery) []RunSummary {
	service.mu.RLock()
	items := make([]RunSummary, 0, len(service.records))
	for _, stored := range service.records {
		record := stored.record
		if query.Status != "" && record.Status != query.Status {
			continue
		}
		if query.Workflow != "" && record.Workflow != query.Workflow {
			continue
		}
		key := pagination.Key{CreatedAt: record.CreatedAt, ID: record.ID}
		if query.After != nil && !pagination.Before(key, *query.After) {
			continue
		}
		items = append(items, RunSummary{
			Source: record.Source, ID: record.ID, Workflow: record.Workflow, Status: record.Status, Usage: record.Usage,
			CreatedAt: record.CreatedAt, StartedAt: historyTime(record.StartedAt), CompletedAt: historyTime(record.CompletedAt),
		})
	}
	service.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool {
		return pagination.Before(pagination.Key{CreatedAt: items[j].CreatedAt, ID: items[j].ID}, pagination.Key{CreatedAt: items[i].CreatedAt, ID: items[i].ID})
	})
	if len(items) > query.Limit {
		items = items[:query.Limit]
	}
	return items
}

func historyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func validRunFilter(status rt.RunStatus) bool {
	switch status {
	case "", rt.RunPending, rt.RunRunning, rt.RunWaiting, rt.RunSuccess, rt.RunFailed, rt.RunCancelled:
		return true
	default:
		return false
	}
}
