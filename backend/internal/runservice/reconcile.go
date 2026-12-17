package runservice

import (
	"context"
	"errors"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"math/rand/v2"
	"sync"
	"time"
)

// Only unconfirmed transitions are retained. Admission stops while this set
// is nonempty, so it is bounded by the already admitted runs.
type repairs struct {
	mu       sync.Mutex
	checking sync.Mutex
	pending  map[string]pendingWrite
}
type pendingWrite struct {
	stored  *storedRecord
	target  Record
	version int64
}

func (s *Service) deferWrite(stored *storedRecord, target Record, version int64) {
	// A failed start has no worker left. Do not revive it as RUNNING.
	if target.Status == rt.RunRunning {
		now := time.Now().UTC()
		target.Status = rt.RunFailed
		target.State.Status = rt.RunFailed
		target.Error = "run start could not be confirmed; execution not started"
		target.CompletedAt = &now
		version++
	}
	s.repairs.mu.Lock()
	defer s.repairs.mu.Unlock()
	if s.repairs.pending == nil {
		s.repairs.pending = make(map[string]pendingWrite)
	}
	s.repairs.pending[target.ID] = pendingWrite{stored, target, version}
	s.persistenceFault.Store(true)
}

// Reuse the same version and payload on ambiguous acknowledgements. Never
// retry workflow actions or overwrite a conflicting version.
func (s *Service) confirmSnapshot(ctx context.Context, target Record, version int64) error {
	for n := 0; ; n++ {
		err := s.config.Sessions.SaveRun(ctx, target, version)
		if err == nil || n == 2 || errors.Is(err, ErrVersionConflict) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After((25 * time.Millisecond << n) + rand.N(20*time.Millisecond)):
		}
	}
}

func (s *Service) reconcile(parent context.Context) error {
	if !s.repairs.checking.TryLock() {
		return ErrPersistence
	}
	defer s.repairs.checking.Unlock()
	if !s.persistenceFault.Load() {
		return nil
	}
	s.repairs.mu.Lock()
	work := make([]pendingWrite, 0, len(s.repairs.pending))
	for _, p := range s.repairs.pending {
		work = append(work, p)
	}
	s.repairs.mu.Unlock()
	// Unknown faults (e.g. a rejected checkpoint) require manual recovery.
	if len(work) == 0 {
		return ErrPersistence
	}
	ctx, cancel := context.WithTimeout(parent, s.config.PersistenceTimeout)
	defer cancel()
	for _, p := range work {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.confirmSnapshot(ctx, p.target, p.version); err != nil {
			return ErrPersistence
		}
		r, err := s.config.Sessions.ReadRun(ctx, p.target.ID)
		if err != nil || r.ID != p.target.ID || r.Status != p.target.Status || r.CompletedAt == nil {
			return ErrPersistence
		}
		s.mu.Lock()
		p.stored.record = p.target
		p.stored.version = p.version
		s.mu.Unlock()
		s.repairs.mu.Lock()
		delete(s.repairs.pending, p.target.ID)
		s.repairs.mu.Unlock()
	}
	s.repairs.mu.Lock()
	defer s.repairs.mu.Unlock()
	if len(s.repairs.pending) > 0 {
		return ErrPersistence
	}
	s.persistenceFault.Store(false)
	return nil
}
