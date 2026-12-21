package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
)

var (
	ErrPoolClosed  = errors.New("worker pool closed")
	ErrInvalidTask = errors.New("invalid task")
	ErrTaskPanic   = errors.New("task panic")
)

// Task is one bounded unit of executable work.
type Task struct {
	ID      string
	Timeout time.Duration
	Execute func(context.Context) (executor.Result, error)
}

// Completion is delivered exactly once for each accepted task.
type Completion struct {
	TaskID string
	Result executor.Result
	Err    error
}

type queuedTask struct {
	task       Task
	ctx        context.Context
	completion chan Completion
}

// Pool executes tasks with fixed concurrency and bounded queue capacity.
type Pool struct {
	ctx    context.Context
	cancel context.CancelFunc
	jobs   chan queuedTask

	closeOnce sync.Once
	stateMu   sync.Mutex
	closed    bool
	submitWG  sync.WaitGroup
	workerWG  sync.WaitGroup
}

// NewPool starts workerCount workers. queueCapacity may be zero for direct handoff.
func NewPool(parent context.Context, workerCount, queueCapacity int) (*Pool, error) {
	if parent == nil {
		return nil, errors.New("scheduler: parent context is required")
	}
	if workerCount <= 0 {
		return nil, errors.New("scheduler: worker count must be positive")
	}
	if queueCapacity < 0 {
		return nil, errors.New("scheduler: queue capacity cannot be negative")
	}

	ctx, cancel := context.WithCancel(parent)
	pool := &Pool{
		ctx:    ctx,
		cancel: cancel,
		jobs:   make(chan queuedTask, queueCapacity),
	}
	pool.workerWG.Add(workerCount)
	for range workerCount {
		go pool.worker()
	}
	go func() {
		<-ctx.Done()
		pool.Close()
	}()
	return pool, nil
}

// Submit queues a task or returns when backpressure is interrupted.
func (pool *Pool) Submit(ctx context.Context, task Task) (<-chan Completion, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context is required", ErrInvalidTask)
	}
	if task.ID == "" || task.Execute == nil {
		return nil, ErrInvalidTask
	}
	if !pool.beginSubmit() {
		return nil, ErrPoolClosed
	}
	defer pool.submitWG.Done()

	completion := make(chan Completion, 1)
	queued := queuedTask{task: task, ctx: ctx, completion: completion}
	select {
	case pool.jobs <- queued:
		return completion, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-pool.ctx.Done():
		return nil, ErrPoolClosed
	}
}

// Close rejects submissions, cancels work, resolves queued tasks, and waits for workers.
func (pool *Pool) Close() {
	pool.closeOnce.Do(func() {
		pool.stateMu.Lock()
		pool.closed = true
		pool.stateMu.Unlock()
		pool.cancel()
		pool.submitWG.Wait()
		pool.workerWG.Wait()
		pool.rejectQueued()
	})
}

func (pool *Pool) beginSubmit() bool {
	pool.stateMu.Lock()
	defer pool.stateMu.Unlock()
	if pool.closed {
		return false
	}
	pool.submitWG.Add(1)
	return true
}

func (pool *Pool) worker() {
	defer pool.workerWG.Done()
	for {
		select {
		case <-pool.ctx.Done():
			return
		case queued := <-pool.jobs:
			if pool.ctx.Err() != nil {
				complete(queued, executor.Result{}, ErrPoolClosed)
				continue
			}
			result, err := pool.execute(queued)
			complete(queued, result, err)
		}
	}
}

func (pool *Pool) execute(queued queuedTask) (result executor.Result, err error) {
	return pool.executeTask(queued, false)
}

// Dispatch in a shared lane already passes the lane's run context. Only
// independent submission contexts require an additional cancellation hook.
func (pool *Pool) executeTask(queued queuedTask, inheritsRun bool) (result executor.Result, err error) {
	ctx, cancel := context.WithCancel(queued.ctx)
	var stop func() bool
	if !inheritsRun {
		stop = context.AfterFunc(pool.ctx, cancel)
	}
	defer func() {
		if stop != nil {
			stop()
		}
		cancel()
		if recovered := recover(); recovered != nil {
			result = executor.Result{}
			err = fmt.Errorf("%w: %v", ErrTaskPanic, recovered)
		}
	}()
	if err := ctx.Err(); err != nil {
		return executor.Result{}, err
	}
	if queued.task.Timeout > 0 {
		var cancelTimeout context.CancelFunc
		ctx, cancelTimeout = context.WithTimeout(ctx, queued.task.Timeout)
		defer cancelTimeout()
	}
	result, err = queued.task.Execute(ctx)
	if err == nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return executor.Result{}, contextErr
		}
		if poolErr := pool.ctx.Err(); poolErr != nil {
			return executor.Result{}, poolErr
		}
	}
	return result, err
}

func (pool *Pool) rejectQueued() {
	for {
		select {
		case queued := <-pool.jobs:
			complete(queued, executor.Result{}, ErrPoolClosed)
		default:
			return
		}
	}
}

func complete(queued queuedTask, result executor.Result, err error) {
	queued.completion <- Completion{TaskID: queued.task.ID, Result: result, Err: err}
	close(queued.completion)
}
