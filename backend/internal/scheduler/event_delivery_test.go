package scheduler

import (
	"context"
	"testing"
	"time"
)

func TestEventDeliveryCancellationWithUndrainedQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan schedulerEvent)
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		close(started)
		sendSchedulerEvent(ctx, events, schedulerEvent{nodeID: "retry", retryReady: true})
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("event sender leaked after cancellation with no consumer")
	}
}
