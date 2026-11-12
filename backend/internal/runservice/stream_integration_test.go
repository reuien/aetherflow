package runservice

import (
	"context"
	"github.com/reuien/aetherflow/internal/executor"
	runtime "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
	"testing"
	"time"
)

func TestSchedulerStreamsAttemptEventsWithoutPersistence(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	registry := executor.NewRegistry()
	_ = registry.Register(workflow.NodeTypeLLM, executor.ExecutorFunc(func(ctx context.Context, r executor.Request) (executor.Result, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return executor.Result{}, ctx.Err()
		}
		if r.OnDelta == nil {
			t.Error("missing delta callback")
		} else {
			r.OnDelta("piece")
		}
		return executor.Result{Output: "piece"}, nil
	}))
	runner, err := scheduler.New(registry, scheduler.Config{MaxParallelism: 1, QueueCapacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, runner, 10, 1)
	record, _, err := service.Submit(SubmitRequest{IdempotencyKey: "stream", Definition: oneNodeDefinition()})
	if err != nil {
		t.Fatal(err)
	}
	ch, stop, err := service.Subscribe(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// Release through a separate signal to keep deferred close safe.
	gate <- struct{}{}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	seen := false
	for {
		select {
		case event := <-ch:
			if event.Type == "text_delta" {
				seen = true
				if event.Attempt != 1 || event.Delta != "piece" {
					t.Fatalf("event=%+v", event)
				}
			}
			if event.Type == string(runtime.EventNodeSucceeded) {
				if !seen {
					t.Fatal("success before delta")
				}
				waitForStatus(t, service, record.ID, runtime.RunSuccess)
				return
			}
		case <-timer.C:
			t.Fatal("missing stream lifecycle")
		}
	}
}
