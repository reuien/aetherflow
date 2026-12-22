package workflowcatalog

import (
	"bytes"
	"context"
	"sort"
	"sync"

	"github.com/reuien/aetherflow/internal/pagination"
)

type MemoryRepository struct {
	workspace string
	mu        sync.RWMutex
	drafts    map[string]Draft
	byKey     map[string]string
	limit     int
	releases  map[string][]Release
}

func NewMemoryRepository(limit int) *MemoryRepository {
	return &MemoryRepository{drafts: make(map[string]Draft), byKey: make(map[string]string), limit: limit, releases: make(map[string][]Release)}
}

func (repository *MemoryRepository) Create(ctx context.Context, draft Draft) (Draft, bool, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Draft{}, false, err
	}
	if id, exists := repository.byKey[draft.CreationKey]; exists {
		previous := repository.drafts[id]
		if !bytes.Equal(previous.Fingerprint, draft.Fingerprint) {
			return Draft{}, false, ErrIdempotencyConflict
		}
		return cloneDraft(previous), false, nil
	}
	if _, exists := repository.drafts[draft.ID]; exists {
		return Draft{}, false, ErrConflict
	}
	if len(repository.drafts) >= repository.limit {
		return Draft{}, false, ErrCapacity
	}
	repository.drafts[draft.ID] = cloneDraft(draft)
	repository.byKey[draft.CreationKey] = draft.ID
	return cloneDraft(draft), true, nil
}

func (repository *MemoryRepository) Get(ctx context.Context, id string) (Draft, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	draft, exists := repository.drafts[id]
	if !exists {
		return Draft{}, ErrNotFound
	}
	return cloneDraft(draft), nil
}

func (repository *MemoryRepository) Update(ctx context.Context, draft Draft, version int64) (Draft, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	previous, exists := repository.drafts[draft.ID]
	if !exists {
		return Draft{}, ErrNotFound
	}
	if previous.Version != version {
		return Draft{}, ErrConflict
	}
	draft.CreationKey = previous.CreationKey
	draft.Fingerprint = previous.Fingerprint
	draft.Version = previous.Version + 1
	draft.CreatedAt = previous.CreatedAt
	repository.drafts[draft.ID] = cloneDraft(draft)
	return cloneDraft(draft), nil
}

func (repository *MemoryRepository) Delete(ctx context.Context, id string, version int64) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	previous, exists := repository.drafts[id]
	if !exists {
		return ErrNotFound
	}
	if previous.Version != version {
		return ErrConflict
	}
	delete(repository.byKey, previous.CreationKey)
	delete(repository.drafts, id)
	return nil
}

func (repository *MemoryRepository) List(ctx context.Context, query ListQuery) ([]Summary, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := make([]Summary, 0, len(repository.drafts))
	for _, draft := range repository.drafts {
		key := pagination.Key{CreatedAt: draft.CreatedAt, ID: draft.ID}
		if query.After == nil || pagination.Before(key, *query.After) {
			items = append(items, draft.Summary)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return pagination.Before(pagination.Key{CreatedAt: items[j].CreatedAt, ID: items[j].ID}, pagination.Key{CreatedAt: items[i].CreatedAt, ID: items[i].ID})
	})
	if len(items) > query.Limit {
		items = items[:query.Limit]
	}
	return items, nil
}

func cloneDraft(draft Draft) Draft {
	draft.Definition = append([]byte(nil), draft.Definition...)
	draft.Fingerprint = append([]byte(nil), draft.Fingerprint...)
	return draft
}
