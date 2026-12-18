package runtime

import (
	"context"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
)

// EventType identifies a recovery-critical runtime transition.
type EventType string

const (
	EventQuotaDeferred  EventType = "QUOTA_DEFERRED"
	EventQuotaExpired   EventType = "QUOTA_EXPIRED"
	EventAttemptStarted EventType = "ATTEMPT_STARTED"
	EventAttemptFailed  EventType = "ATTEMPT_FAILED"
	EventNodeSkipped    EventType = "NODE_SKIPPED"
	EventNodeSucceeded  EventType = "NODE_SUCCEEDED"
	EventNodeFailed     EventType = "NODE_FAILED"
	EventNodeCancelled  EventType = "NODE_CANCELLED"
)

// RuntimeEvent is an atomic durable-checkpoint request for one node.
type RuntimeEvent struct {
	Type            EventType
	RunID           string
	NodeID          string
	Status          NodeStatus
	Attempts        []Attempt
	Output          any
	Usage           executor.Usage
	Error           string
	ExpectedVersion int64
	QuotaDelay      *QuotaDelay
	ResumeOwner     string
	StartedAt       *time.Time
	CompletedAt     *time.Time
}

// RuntimeEventSink durably handles recovery-critical scheduler events.
type RuntimeEventSink interface {
	Handle(context.Context, RuntimeEvent) error
}

// QuotaDelay is a persisted admission window, independent of attempts.
type QuotaDelay struct {
	NotBefore time.Time `json:"not_before"`
	Deadline  time.Time `json:"deadline"`
}
