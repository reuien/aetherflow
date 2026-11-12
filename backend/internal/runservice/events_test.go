package runservice

import (
	"context"
	"errors"
	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/scheduler"
	"testing"
)

func TestSubscriptionsCapacityOverflowAndCleanup(t *testing.T) {
	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return successfulResult("node"), nil
	}), 10, 1)
	service.events = newEventHub(1, 1)
	record, _, err := service.Submit(SubmitRequest{IdempotencyKey: "events", Definition: oneNodeDefinition()})
	if err != nil {
		t.Fatal(err)
	}
	ch, stop, err := service.Subscribe(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Subscribe(record.ID); !errors.Is(err, ErrCapacity) {
		t.Fatalf("capacity=%v", err)
	}
	service.events.publish(Event{RunID: record.ID, Delta: "first"})
	service.events.publish(Event{RunID: record.ID, Delta: "overflow"})
	if (<-ch).Delta != "first" {
		t.Fatal("first event lost")
	}
	if _, ok := <-ch; ok {
		t.Fatal("overflow subscription open")
	}
	stop()
	stop()
	_, stop2, err := service.Subscribe(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	stop2()
}

func TestPersistenceFaultIsVisibleToOperations(t *testing.T) {
	service := newTestService(t, RunnerFunc(func(context.Context, *dag.Graph, map[string]any) (scheduler.RunResult, error) {
		return successfulResult("node"), nil
	}), 10, 1)
	service.persistenceFault.Store(true)
	if service.Ready(context.Background()) == nil || !service.Stats().PersistenceFault {
		t.Fatal("persistence fault hidden")
	}
}
