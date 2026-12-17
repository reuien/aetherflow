package runservice

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	rt "github.com/reuien/aetherflow/internal/runtime"
)

// Only unconfirmed transitions are retained. Admission stops while this set
// is nonempty, so it is bounded by the already admitted runs.
type repairs struct {
	mu       sync.Mutex
	checking sync.Mutex
	pending  map[string]pendingWrite
	database map[string]*databaseFault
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
		if journal, ok := s.config.Sessions.(interface{ StageFailure(Record, int64) error }); ok {
			if err := journal.StageFailure(target, version); err != nil {
				s.config.Logger.Error("unable to persist failed start", "run_id", target.ID)
			}
		}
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
	if s.repository != nil {
		return s.checkDatabase(parent)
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

// Checkpoint and resume failures carry no replay authority. For an ordinary
// terminal write only, CAS may complete the same transition at its old version.
type databaseFault struct {
	target  *Record
	version int64
}

func (s *Service) databaseFault(id string, target *Record, version int64) {
	s.repairs.mu.Lock()
	defer s.repairs.mu.Unlock()
	if s.repairs.database == nil {
		s.repairs.database = make(map[string]*databaseFault)
	}
	s.repairs.database[id] = &databaseFault{target, version}
	s.persistenceFault.Store(true)
}

func (s *Service) checkDatabase(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, s.config.PersistenceTimeout)
	defer cancel()
	s.repairs.mu.Lock()
	work := make(map[string]*databaseFault, len(s.repairs.database))
	for id, f := range s.repairs.database {
		work[id] = f
	}
	s.repairs.mu.Unlock()
	if len(work) == 0 {
		return ErrPersistence
	}
	for id, f := range work {
		s.mu.RLock()
		_, active := s.active[id]
		s.mu.RUnlock()
		if active {
			continue
		}
		current, err := s.repository.Get(ctx, id)
		if err != nil {
			return ErrPersistence
		}
		if f.target != nil && isTerminal(f.target.Status) && !isTerminal(current.Record.Status) && current.Version == f.version {
			if _, err = s.repository.Update(ctx, *f.target, f.version); err != nil {
				return ErrPersistence
			}
			current, err = s.repository.Get(ctx, id)
		}
		if err != nil || current.Record.ID != id || !isTerminal(current.Record.Status) || current.Record.CompletedAt == nil {
			return ErrPersistence
		}
		s.mu.Lock()
		if stored := s.records[id]; stored != nil && stored.version < current.Version {
			stored.record = cloneRecord(current.Record)
			stored.version = current.Version
		}
		s.mu.Unlock()
		if s.config.Sessions != nil {
			_ = s.config.Sessions.SaveRun(ctx, current.Record, current.Version)
		}
		s.repairs.mu.Lock()
		if s.repairs.database[id] == f {
			delete(s.repairs.database, id)
		}
		s.repairs.mu.Unlock()
	}
	s.repairs.mu.Lock()
	defer s.repairs.mu.Unlock()
	if len(s.repairs.database) != 0 {
		return ErrPersistence
	}
	s.persistenceFault.Store(false)
	return nil
}
