// Package workflowcatalog manages editable workflow drafts independently of execution.
package workflowcatalog

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/pagination"
	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrNotFound            = errors.New("workflow draft not found")
	ErrConflict            = errors.New("workflow draft version conflict")
	ErrInvalid             = errors.New("invalid workflow draft")
	ErrCapacity            = errors.New("workflow draft capacity reached")
	ErrIdempotencyConflict = errors.New("workflow draft idempotency conflict")
	ErrPersistence         = errors.New("workflow draft storage unavailable")
)

type Input struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Definition  json.RawMessage `json:"definition"`
}

type Summary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Draft struct {
	Summary
	CreationKey string          `json:"-"`
	Fingerprint []byte          `json:"-"`
	Definition  json.RawMessage `json:"definition"`
}

type ListQuery struct {
	Limit int
	After *pagination.Key
}

type Repository interface {
	Create(context.Context, Draft) (Draft, bool, error)
	Get(context.Context, string) (Draft, error)
	Update(context.Context, Draft, int64) (Draft, error)
	Delete(context.Context, string, int64) error
	List(context.Context, ListQuery) ([]Summary, error)
}

type Config struct {
	WorkspaceID        string
	MemoryLimit        int
	PersistenceTimeout time.Duration
}

type Service struct {
	workspace  string
	repository Repository
	timeout    time.Duration
}

func New(repository Repository, config Config) (*Service, error) {
	if config.MemoryLimit < 0 || config.PersistenceTimeout < 0 {
		return nil, ErrInvalid
	}
	if config.MemoryLimit == 0 {
		config.MemoryLimit = 1000
	}
	if config.PersistenceTimeout == 0 {
		config.PersistenceTimeout = 5 * time.Second
	}
	if repository == nil {
		repository = NewMemoryRepository(config.MemoryLimit)
	}
	if config.WorkspaceID == "" {
		config.WorkspaceID = "default"
	}
	if memory, ok := repository.(*MemoryRepository); ok {
		memory.mu.Lock()
		if memory.workspace != "" && memory.workspace != config.WorkspaceID {
			memory.mu.Unlock()
			return nil, ErrInvalid
		}
		memory.workspace = config.WorkspaceID
		memory.mu.Unlock()
	}
	return &Service{repository: repository, timeout: config.PersistenceTimeout, workspace: config.WorkspaceID}, nil
}

func (service *Service) Create(ctx context.Context, input Input, key string) (Draft, bool, error) {
	if strings.TrimSpace(key) == "" || len(key) > 256 || !utf8.ValidString(key) {
		return Draft{}, false, ErrInvalid
	}
	normalized, err := normalize(input)
	if err != nil {
		return Draft{}, false, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Draft{}, false, ErrInvalid
	}
	fingerprint := sha256.Sum256(payload)
	now := time.Now().UTC().Truncate(time.Microsecond)
	draft := Draft{Summary: Summary{ID: "wf_" + rand.Text(), Name: normalized.Name, Description: normalized.Description, Version: 1, CreatedAt: now, UpdatedAt: now}, Definition: normalized.Definition, CreationKey: key, Fingerprint: fingerprint[:]}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	stored, created, err := service.repository.Create(ctx, draft)
	return stored, created, storageError(err)
}

func (service *Service) Get(ctx context.Context, id string) (Draft, error) {
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	draft, err := service.repository.Get(ctx, id)
	return draft, storageError(err)
}

func (service *Service) Update(ctx context.Context, id string, input Input, version int64) (Draft, error) {
	if version < 1 {
		return Draft{}, ErrInvalid
	}
	normalized, err := normalize(input)
	if err != nil {
		return Draft{}, err
	}
	draft := Draft{Summary: Summary{ID: id, Name: normalized.Name, Description: normalized.Description, UpdatedAt: time.Now().UTC().Truncate(time.Microsecond)}, Definition: normalized.Definition}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	stored, err := service.repository.Update(ctx, draft, version)
	return stored, storageError(err)
}

func (service *Service) Delete(ctx context.Context, id string, version int64) error {
	if version < 1 {
		return ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	return storageError(service.repository.Delete(ctx, id, version))
}

type Page struct {
	Items      []Summary `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func (service *Service) List(ctx context.Context, limit int, cursor string) (Page, error) {
	limit, after, err := pagination.Parse(limit, cursor, "workflows")
	if err != nil {
		return Page{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	items, err := service.repository.List(ctx, ListQuery{Limit: limit + 1, After: after})
	if err != nil {
		return Page{}, storageError(err)
	}
	page := Page{Items: items}
	if page.Items == nil {
		page.Items = []Summary{}
	}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor, err = pagination.Encode("workflows", pagination.Key{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	return page, err
}

type Validation struct {
	ID      string   `json:"id"`
	Version int64    `json:"version"`
	Valid   bool     `json:"valid"`
	Errors  []string `json:"errors"`
	Order   []string `json:"topological_order"`
}

func (service *Service) Validate(ctx context.Context, id string) (Validation, error) {
	draft, err := service.Get(ctx, id)
	if err != nil {
		return Validation{}, err
	}
	result := Validation{ID: id, Version: draft.Version, Errors: []string{}, Order: []string{}}
	definition, err := workflow.Parse(draft.Definition, workflow.FormatJSON)
	if err != nil {
		result.Errors = append(result.Errors, err.Error())
		return result, nil
	}
	graph, err := dag.Compile(definition)
	if err != nil {
		result.Errors = append(result.Errors, err.Error())
		return result, nil
	}
	result.Valid = true
	result.Order = graph.TopologicalOrder()
	return result, nil
}

func normalize(input Input) (Input, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 200 || len(input.Description) > 4000 || !utf8.ValidString(input.Name) || !utf8.ValidString(input.Description) || len(input.Definition) > 1<<20 {
		return Input{}, ErrInvalid
	}
	if !json.Valid(input.Definition) {
		return Input{}, ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(input.Definition))
	decoder.UseNumber()
	var object map[string]any
	if decoder.Decode(&object) != nil || object == nil {
		return Input{}, ErrInvalid
	}
	// Canonical key ordering keeps retries stable across equivalent editor JSON.
	encoded, err := json.Marshal(object)
	if err != nil {
		return Input{}, ErrInvalid
	}
	input.Definition = encoded
	return input, nil
}

func storageError(err error) error {
	if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrCapacity) || errors.Is(err, ErrIdempotencyConflict) {
		return err
	}
	return errors.Join(ErrPersistence, err)
}
