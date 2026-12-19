package runservice

import (
	"context"
	"github.com/reuien/aetherflow/internal/workflow"
	"sync"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	runtime "github.com/reuien/aetherflow/internal/runtime"
)

// Event is a transient notification, never a durable checkpoint or replay record.
type Event struct {
	Stage      string              `json:"stage,omitempty"`
	DurationMS int64               `json:"duration_ms,omitempty"`
	Diagnostic *runtime.Diagnostic `json:"diagnostic,omitempty"`
	Type       string              `json:"type"`
	RunID      string              `json:"run_id"`
	NodeID     string              `json:"node_id,omitempty"`
	Attempt    int                 `json:"attempt,omitempty"`
	Delta      string              `json:"delta,omitempty"`
	Status     string              `json:"status,omitempty"`
	Time       time.Time           `json:"time"`
}
type eventHub struct {
	mu            sync.Mutex
	limit, buffer int
	dropped       uint64
	unsubscribed  uint64
	subscribers   map[chan Event]string
}

func newEventHub(limit, buffer int) *eventHub {
	if limit <= 0 {
		limit = 128
	}
	if buffer <= 0 {
		buffer = 64
	}
	return &eventHub{limit: limit, buffer: buffer, subscribers: make(map[chan Event]string)}
}
func (hub *eventHub) publish(event Event) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for ch, runID := range hub.subscribers {
		if runID == event.RunID {
			select {
			case ch <- event:
			default:
				hub.dropped++
				delete(hub.subscribers, ch)
				close(ch)
			}
		}
	}
}

// Subscribe registers before the caller fetches its initial snapshot to avoid missing completion.
// Overflow closes the subscription. Consumers must query the authoritative run on reconnect.
func (service *Service) Subscribe(runID string) (<-chan Event, func(), error) {
	return service.SubscribeContext(service.ctx, runID)
}

func (service *Service) SubscribeContext(ctx context.Context, runID string) (<-chan Event, func(), error) {
	if _, err := service.GetContext(ctx, runID); err != nil {
		return nil, nil, err
	}
	hub := service.events
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if service.ctx.Err() != nil {
		return nil, nil, context.Canceled
	}
	if len(hub.subscribers) >= hub.limit {
		return nil, nil, ErrCapacity
	}
	ch := make(chan Event, hub.buffer)
	hub.subscribers[ch] = runID
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			if _, ok := hub.subscribers[ch]; ok {
				hub.unsubscribed++
				delete(hub.subscribers, ch)
				close(ch)
			}
		})
	}, nil
}
func (service *Service) Done() <-chan struct{} { return service.ctx.Done() }
func (service *Service) streamContext(ctx context.Context, runID string) context.Context {
	return executor.WithDeltaObserver(ctx, func(nodeID string, attempt int, delta string) {
		service.events.publish(Event{Type: "text_delta", RunID: runID, NodeID: nodeID, Attempt: attempt, Delta: delta, Time: time.Now().UTC()})
	})
}

type notificationSink struct {
	workflowID  string
	types       map[string]workflow.NodeType
	service     *Service
	resumeOwner string
}

func (sink notificationSink) Handle(ctx context.Context, event runtime.RuntimeEvent) error {
	item := sink.trace(&event)
	if sink.service.checkpoint != nil {
		event.ResumeOwner = sink.resumeOwner
		checkpointCtx, cancel := context.WithTimeout(ctx, sink.service.config.PersistenceTimeout)
		defer cancel()
		if err := sink.service.checkpoint.Handle(checkpointCtx, event); err != nil {
			if ctx.Err() == nil {
				sink.service.config.Logger.Error("node checkpoint failed", "run_id", event.RunID, "workflow_id", sink.workflowID, "node_ref", reference(event.NodeID), "node_type", string(sink.types[event.NodeID]), "stage", "checkpoint", "error_code", "PERSISTENCE", "attempt", item.Attempt)
				sink.service.databaseFault(event.RunID, nil, 0)
			}
			return err
		}
	}
	if sessions := sink.service.config.Sessions; sessions != nil {
		c, stop := sink.service.persistenceContext()
		err := sessions.SaveNode(c, event)
		stop()
		if err != nil {
			sink.service.config.Logger.Error("Redis node snapshot failed", "run_id", event.RunID, "node_ref", reference(event.NodeID))
			if sink.service.repository == nil {
				return ErrPersistence
			}
		}
	}
	item.Time = time.Now().UTC()
	sink.service.events.publish(item)
	return nil
}
