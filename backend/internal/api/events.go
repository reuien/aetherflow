package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/reuien/aetherflow/internal/runservice"
	runtime "github.com/reuien/aetherflow/internal/runtime"
)

type eventService interface {
	SubscribeContext(context.Context, string) (<-chan runservice.Event, func(), error)
	Done() <-chan struct{}
}

func terminalStatus(status runtime.RunStatus) bool {
	return status == runtime.RunSuccess || status == runtime.RunFailed || status == runtime.RunCancelled
}
func (handler *Handler) events(writer http.ResponseWriter, request *http.Request) {
	if request.Header.Get("Last-Event-ID") != "" {
		writeError(writer, 400, "event_replay_unsupported", fmt.Errorf("event replay is not supported"))
		return
	}
	service, ok := handler.service.(eventService)
	if !ok {
		writeError(writer, 503, errorCodeServiceUnavailable, fmt.Errorf("events unavailable"))
		return
	}
	ch, unsubscribe, err := service.SubscribeContext(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	defer unsubscribe()
	record, err := handler.getRecord(request)
	if err != nil {
		handler.writeServiceError(request, writer, err)
		return
	}
	controller := http.NewResponseController(writer)
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache, no-store")
	writer.Header().Set("X-Accel-Buffering", "no")
	send := func(kind string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if err = controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", kind, data); err != nil {
			return err
		}
		if err := controller.Flush(); err != nil {
			return err
		}
		// A deadline bounds a write, not the idle interval until the next heartbeat.
		if err := controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		return nil
	}
	defer controller.SetWriteDeadline(time.Time{})
	// Snapshot deliberately excludes inputs and outputs; GET run provides the full authoritative result.
	snapshot := func(record runservice.Record) map[string]any {
		return map[string]any{"run_id": record.ID, "status": record.Status, "usage": record.Usage}
	}
	if send("snapshot", snapshot(record)) != nil {
		return
	}
	if terminalStatus(record.Status) {
		_ = send("run_terminal", snapshot(record))
		return
	}
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case <-service.Done():
			return
		case event, ok := <-ch:
			if !ok {
				_ = send("subscription_closed", map[string]string{"reason": "slow_consumer", "action": "query_run"})
				return
			}
			if send(event.Type, event) != nil {
				return
			}
		case <-poll.C:
			record, err := handler.getRecord(request)
			if err != nil {
				_ = send("subscription_closed", map[string]string{"reason": "run_unavailable"})
				return
			}
			if terminalStatus(record.Status) {
				// Drain accepted notifications before reporting terminal state.
				for {
					select {
					case event, ok := <-ch:
						if !ok {
							_ = send("subscription_closed", map[string]string{"reason": "slow_consumer"})
							return
						}
						if send(event.Type, event) != nil {
							return
						}
					default:
						_ = send("run_terminal", snapshot(record))
						return
					}
				}
			}
		case <-heartbeat.C:
			if send("heartbeat", map[string]string{"run_id": record.ID}) != nil {
				return
			}
		}
	}
}

// Unwrap allows ResponseController to reach transport flush/deadline capabilities.
func (writer *responseWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }
