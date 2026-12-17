package runservice

import (
	"context"
	"errors"
	"time"

	rt "github.com/reuien/aetherflow/internal/runtime"
)

// Sessions stores workspace run views, separate from the recovery repository.
type Sessions interface {
	SaveNode(context.Context, rt.RuntimeEvent) error
	Reserve(context.Context, Record, string, [32]byte) (Record, bool, error)
	SaveRun(context.Context, Record, int64) error
	ReadRun(context.Context, string) (Record, error)
	Recent(context.Context, int) ([]string, error)
}

// Only the single-process, non-Postgres runtime restores recent views here.
// Never replay an interrupted external side effect based on a session snapshot.
func (s *Service) restoreSessions() error {
	ctx, cancel := s.persistenceContext()
	defer cancel()
	ids, err := s.config.Sessions.Recent(ctx, s.config.MaxRecords)
	if err != nil {
		return err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		r, err := s.config.Sessions.ReadRun(ctx, ids[i])
		// The TTL can elapse between reading the index and fetching its record.
		if errors.Is(err, ErrRunNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !isTerminal(r.Status) {
			now := time.Now().UTC()
			r.Status = rt.RunFailed
			r.State.Status = r.Status
			r.CompletedAt = &now
			r.Error = "execution interrupted before durable completion; manual review required"
			if err := s.config.Sessions.SaveRun(ctx, r, 2); err != nil {
				return err
			}
		}
		s.records[r.ID] = &storedRecord{record: r, cancel: func() {}}
		s.order = append(s.order, r.ID)
	}
	return nil
}
func (s *Service) snapshot(r Record, version int64) error {
	ctx, cancel := s.persistenceContext()
	defer cancel()
	var err error
	if s.repository == nil {
		err = s.confirmSnapshot(ctx, r, version)
	} else {
		err = s.config.Sessions.SaveRun(ctx, r, version)
	}
	if err != nil {
		s.config.Logger.Error("Redis run snapshot failed", "run_id", r.ID)
	}
	return err
}
