package runservice

import (
	"context"
)

// Ready reports whether the process can safely accept work. Only acknowledged repairs reopen admission.
func (service *Service) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if service.ctx.Err() != nil {
		return ErrServiceClosed
	}
	if service.persistenceFault.Load() {
		return service.reconcile(ctx)
	}
	return nil
}

// OperationalStats contains counts and limits only, never workflow input or output.
type OperationalStats struct {
	ResumePreparations          int    `json:"resume_preparations"`
	MaxResumePreparations       int    `json:"max_resume_preparations"`
	ResumePreparationRejections uint64 `json:"resume_preparation_rejections"`
	RegisteredRuns              int    `json:"registered_runs"`
	ActiveRuns                  int    `json:"active_runs"`
	ExecutingRuns               int    `json:"executing_runs"`
	QueuedRuns                  int    `json:"queued_runs"`
	MaxRecords                  int    `json:"max_records"`
	MaxConcurrent               int    `json:"max_concurrent"`
	Subscribers                 int    `json:"subscribers"`
	MaxSubscribers              int    `json:"max_subscribers"`
	EventBuffer                 int    `json:"event_buffer"`
	NormalUnsubscribes          uint64 `json:"normal_unsubscribes"`
	SlowConsumerDisconnects     uint64 `json:"slow_consumer_disconnects"`
	PersistenceFault            bool   `json:"persistence_fault"`
}

func (service *Service) Stats() OperationalStats {
	service.mu.RLock()
	stats := OperationalStats{RegisteredRuns: len(service.records), ActiveRuns: len(service.active), ExecutingRuns: len(service.sem), MaxRecords: service.config.MaxRecords, MaxConcurrent: service.config.MaxConcurrent, PersistenceFault: service.persistenceFault.Load()}
	service.mu.RUnlock()
	stats.ResumePreparations = len(service.resumePreparations)
	stats.MaxResumePreparations = cap(service.resumePreparations)
	stats.ResumePreparationRejections = service.resumePreparationRejections.Load()
	stats.QueuedRuns = max(0, stats.ActiveRuns-stats.ExecutingRuns)
	hub := service.events
	hub.mu.Lock()
	stats.Subscribers = len(hub.subscribers)
	stats.MaxSubscribers = hub.limit
	stats.EventBuffer = hub.buffer
	stats.NormalUnsubscribes = hub.unsubscribed
	stats.SlowConsumerDisconnects = hub.dropped
	hub.mu.Unlock()
	return stats
}
