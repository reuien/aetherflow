package scheduler

import (
	"context"
	"errors"
	"sync"

	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/workflow"
)

type runPool interface {
	Submit(context.Context, Task) (<-chan Completion, error)
	Close()
}

// Experimental, package-private. New continues to use a pool per run.
func newSharedScheduler(reg *executor.Registry, cfg Config, workers, maxRuns int) (*Scheduler, func(), error) {
	return newBudgetScheduler(reg, cfg, workers, maxRuns, 0, 0)
}

// newIsolatedScheduler reserves local workers from the total, never in addition to it.
func newIsolatedScheduler(reg *executor.Registry, cfg Config, total, maxRuns, httpWorkers, modelWorkers int) (*Scheduler, func(), error) {
	if httpWorkers < 1 || modelWorkers < 1 || httpWorkers >= total || modelWorkers >= total-httpWorkers {
		return nil, nil, errors.New("each worker class requires a positive budget")
	}
	return newBudgetScheduler(reg, cfg, total, maxRuns, httpWorkers, modelWorkers)
}

func newBudgetScheduler(reg *executor.Registry, cfg Config, workers, maxRuns, httpWorkers, modelWorkers int) (*Scheduler, func(), error) {
	s, err := New(reg, cfg)
	if err != nil {
		return nil, nil, err
	}
	if workers < 1 || maxRuns < 1 || workers > maxRuns*cfg.MaxParallelism {
		return nil, nil, errors.New("invalid shared pool budget")
	}
	ctx, stop := context.WithCancel(context.Background())
	start := func(n int) *fairPool {
		p := &fairPool{ctx: ctx}
		p.ready = sync.NewCond(&p.mu)
		p.workers.Add(n)
		for range n {
			go p.work()
		}
		return p
	}
	p := start(workers - httpWorkers - modelWorkers)
	p.slots = make(chan struct{}, maxRuns)
	pools := []*fairPool{p}
	if httpWorkers > 0 {
		p.http = start(httpWorkers)
		p.model = start(modelWorkers)
		pools = append(pools, p.http, p.model)
	}
	s.shared = p
	return s, func() {
		stop()
		for _, q := range pools {
			q.mu.Lock()
			// Synchronize with the empty-queue check before notifying waiters.
			q.mu.Unlock()
			q.ready.Broadcast()
		}
		for _, q := range pools {
			q.workers.Wait()
		}
	}, nil
}

type fairPool struct {
	http, model *fairPool
	ctx         context.Context
	slots       chan struct{}
	mu          sync.Mutex
	ready       *sync.Cond
	front       *runLane
	waiters     int
	workers     sync.WaitGroup
}

// A lane belongs to one invocation, even when callers reuse a run ID.
// Only the run's scheduler submits and closes. Workers own dequeued tasks.
type runLane struct {
	http, model *runLane
	pool        *fairPool
	runner      Pool
	detach      func() bool
	prev, next  *runLane
	pending     []queuedTask
	head, size  int
	active      sync.WaitGroup
}

func (s *Scheduler) openPool(ctx context.Context, cancel context.CancelFunc) (runPool, error) {
	p := s.shared
	if p == nil {
		return NewPool(ctx, s.config.MaxParallelism, s.config.QueueCapacity)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, ErrPoolClosed
	case p.slots <- struct{}{}:
	}
	if p.ctx.Err() != nil {
		<-p.slots
		return nil, ErrPoolClosed
	}
	return &runLane{pool: p, runner: Pool{ctx: ctx}, detach: context.AfterFunc(p.ctx, cancel), pending: make([]queuedTask, s.config.MaxParallelism)}, nil
}

// Only the dispatch loop allocates lanes. All classes share one admission
// slot, run context and the scheduler's existing per-run in-flight bound.
func (l *runLane) forNode(kind workflow.NodeType) *runLane {
	if l.pool.http == nil {
		return l
	}
	target, p := &l.http, l.pool.http
	switch kind {
	case workflow.NodeTypeLLM:
		target, p = &l.model, l.pool.model
	case workflow.NodeTypeHTTP:
	default:
		return l
	}
	if *target == nil {
		*target = &runLane{pool: p, runner: Pool{ctx: l.runner.ctx}, pending: make([]queuedTask, len(l.pending))}
	}
	return *target
}

// Ready lanes form a circular list under p.mu. Reuse the lane itself
// so reactivating an empty queue needs no allocation and rotation is O(1).
func (p *fairPool) enqueue(l *runLane) {
	if p.front == nil {
		l.prev, l.next = l, l
		p.front = l
		return
	}
	l.prev, l.next = p.front.prev, p.front
	l.prev.next, l.next.prev = l, l
}

func (p *fairPool) remove(l *runLane) {
	if l.next == l {
		p.front = nil
	} else {
		l.prev.next, l.next.prev = l.next, l.prev
		if p.front == l {
			p.front = l.next
		}
	}
	l.prev, l.next = nil, nil
}

func (l *runLane) Submit(ctx context.Context, t Task) (<-chan Completion, error) {
	p := l.pool
	ch := make(chan Completion, 1)
	q := queuedTask{task: t, ctx: ctx, completion: ch}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, ErrPoolClosed
	}
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	// dispatch counts queued tasks against MaxParallelism, bounding this FIFO.
	l.pending[(l.head+l.size)%len(l.pending)] = q
	if l.size == 0 {
		p.enqueue(l)
	}
	l.size++
	wake := p.waiters > 0
	p.mu.Unlock()
	if wake {
		p.ready.Signal()
	}
	return ch, nil
}

func (l *runLane) Close() {
	l.detach()
	for _, lane := range []*runLane{l, l.http, l.model} {
		if lane != nil {
			lane.drain()
		}
	}
	<-l.pool.slots
}

func (l *runLane) drain() {
	p := l.pool
	p.mu.Lock()
	if l.next != nil {
		p.remove(l)
	}
	p.mu.Unlock()
	for i := range l.size {
		q := l.pending[(l.head+i)%len(l.pending)]
		complete(q, executor.Result{}, context.Canceled)
	}
	l.active.Wait()
}

func (p *fairPool) work() {
	defer p.workers.Done()
	for {
		p.mu.Lock()
		for p.front == nil && p.ctx.Err() == nil {
			p.waiters++
			p.ready.Wait()
			p.waiters--
		}
		if p.ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		l := p.front
		q := l.pending[l.head]
		l.pending[l.head] = queuedTask{}
		l.head = (l.head + 1) % len(l.pending)
		l.size--
		if l.size == 0 {
			p.remove(l)
		} else {
			p.front = l.next
		}
		// Register ownership before drain can detach this lane and wait.
		l.active.Add(1)
		p.mu.Unlock()
		result, err := l.runner.execute(q)
		complete(q, result, err)
		l.active.Done()
	}
}
