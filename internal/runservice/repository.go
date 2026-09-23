package runservice

import (
	"context"
	"errors"

	"github.com/reuien/aetherflow/internal/workflow"
)

var (
	ErrVersionConflict    = errors.New("run version conflict")
	ErrTransitionRejected = errors.New("run state transition rejected")
)

// PersistedRun contains the durable execution record and the inputs required for recovery.
type PersistedRun struct {
	Record             Record
	Definition         workflow.Definition
	Input              map[string]any
	IdempotencyKey     string
	RequestFingerprint []byte
	Version            int64
}

// Repository is the persistence boundary owned by the run service domain.
type Repository interface {
	Create(context.Context, PersistedRun) (PersistedRun, bool, error)
	Get(context.Context, string) (PersistedRun, error)
	GetByIdempotencyKey(context.Context, string) (PersistedRun, error)
	Update(context.Context, Record, int64) (PersistedRun, error)
	ListRecoverable(context.Context, int) ([]PersistedRun, error)
}
