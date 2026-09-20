package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
)

func TestPoolBoundsConcurrency(t *testing.T) {
	t.Parallel()

	pool, err := NewPool(context.Background(), 3, 20)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	defer pool.Close()

	var running atomic.Int32
	var maximum atomic.Int32
	futures := make([]<-chan Completion, 0, 20)
	for index := range 20 {
		future, submitErr := pool.Submit(context.Background(), Task{
			ID: "task",
			Execute: func(context.Context) (executor.Result, error) {
				current := running.Add(1)
				for current > maximum.Load() && !maximum.CompareAndSwap(maximum.Load(), current) {
				}
				time.Sleep(time.Millisecond)
				running.Add(-1)
				return executor.Result{Output: index}, nil
			},
		})
		if submitErr != nil {
			t.Fatalf("Submit() error = %v", submitErr)
		}
		futures = append(futures, future)
	}
	for _, future := range futures {
		if completion := <-future; completion.Err != nil {
			t.Fatalf("completion error = %v", completion.Err)
		}
	}
	if got := maximum.Load(); got > 3 {
		t.Fatalf("maximum concurrency = %d, want <= 3", got)
	}
}

func TestPoolAppliesQueueBackpressure(t *testing.T) {
	t.Parallel()

	pool, err := NewPool(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	defer pool.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	first, err := pool.Submit(context.Background(), blockingTask("first", started, release))
	if err != nil {
		t.Fatalf("Submit(first) error = %v", err)
	}
	<-started
	second, err := pool.Submit(context.Background(), blockingTask("second", nil, release))
	if err != nil {
		t.Fatalf("Submit(second) error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err = pool.Submit(ctx, Task{ID: "third", Execute: noOpTask}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Submit(third) error = %v, want deadline exceeded", err)
	}

	close(release)
	if completion := <-first; completion.Err != nil {
		t.Fatalf("first completion error = %v", completion.Err)
	}
	if completion := <-second; completion.Err != nil {
		t.Fatalf("second completion error = %v", completion.Err)
	}
}

func TestPoolContainsTaskPanic(t *testing.T) {
	t.Parallel()

	pool, err := NewPool(context.Background(), 1, 0)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	defer pool.Close()

	future, err := pool.Submit(context.Background(), Task{
		ID: "panic",
		Execute: func(context.Context) (executor.Result, error) {
			panic("boom")
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if completion := <-future; !errors.Is(completion.Err, ErrTaskPanic) {
		t.Fatalf("completion error = %v, want ErrTaskPanic", completion.Err)
	}
}

func TestPoolCloseCancelsRunningAndQueuedTasks(t *testing.T) {
	t.Parallel()

	pool, err := NewPool(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}

	started := make(chan struct{})
	running, err := pool.Submit(context.Background(), Task{
		ID: "running",
		Execute: func(ctx context.Context) (executor.Result, error) {
			close(started)
			<-ctx.Done()
			return executor.Result{}, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Submit(running) error = %v", err)
	}
	<-started
	queued, err := pool.Submit(context.Background(), Task{ID: "queued", Execute: noOpTask})
	if err != nil {
		t.Fatalf("Submit(queued) error = %v", err)
	}

	pool.Close()
	if completion := <-running; !errors.Is(completion.Err, context.Canceled) {
		t.Fatalf("running completion error = %v, want context canceled", completion.Err)
	}
	if completion := <-queued; !errors.Is(completion.Err, ErrPoolClosed) {
		t.Fatalf("queued completion error = %v, want ErrPoolClosed", completion.Err)
	}
	if _, err := pool.Submit(context.Background(), Task{ID: "late", Execute: noOpTask}); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("late Submit() error = %v, want ErrPoolClosed", err)
	}
}

func TestPoolParentCancellationClosesPool(t *testing.T) {
	t.Parallel()

	parent, cancel := context.WithCancel(context.Background())
	pool, err := NewPool(parent, 1, 1)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}

	started := make(chan struct{})
	future, err := pool.Submit(context.Background(), Task{
		ID: "running",
		Execute: func(ctx context.Context) (executor.Result, error) {
			close(started)
			<-ctx.Done()
			return executor.Result{}, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	<-started
	cancel()

	if completion := <-future; !errors.Is(completion.Err, context.Canceled) {
		t.Fatalf("completion error = %v, want context canceled", completion.Err)
	}
	pool.Close()
	if _, err := pool.Submit(context.Background(), Task{ID: "late", Execute: noOpTask}); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("late Submit() error = %v, want ErrPoolClosed", err)
	}
}

func blockingTask(id string, started chan<- struct{}, release <-chan struct{}) Task {
	return Task{
		ID: id,
		Execute: func(context.Context) (executor.Result, error) {
			if started != nil {
				close(started)
			}
			<-release
			return executor.Result{}, nil
		},
	}
}

func noOpTask(context.Context) (executor.Result, error) {
	return executor.Result{}, nil
}
