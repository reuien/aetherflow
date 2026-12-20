package scheduler

import (
	"container/list"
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
			q.ready.Broadcast()
			q.mu.Unlock()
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
	runs        list.List
	workers     sync.WaitGroup
}

// A lane belongs to one invocation, even when callers reuse a run ID.
// Only the run's scheduler submits and closes. Workers own dequeued tasks.
type runLane struct {
	http, model *runLane
	pool        *fairPool
	runner      Pool
	detach      func() bool
	entry       *list.Element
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

func (l *runLane) Submit(ctx context.Context, t Task) (<-chan Completion, error) {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return nil, ErrPoolClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// dispatch counts queued tasks against MaxParallelism, bounding this FIFO.
	ch := make(chan Completion, 1)
	l.pending[(l.head+l.size)%len(l.pending)] = queuedTask{task: t, ctx: ctx, completion: ch}
	l.size++
	if l.entry == nil {
		l.entry = p.runs.PushBack(l)
	}
	p.ready.Signal()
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
	if l.entry != nil {
		p.runs.Remove(l.entry)
		l.entry = nil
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
		for p.runs.Len() == 0 && p.ctx.Err() == nil {
			p.ready.Wait()
		}
		if p.ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		l := p.runs.Front().Value.(*runLane)
		q := l.pending[l.head]
		l.pending[l.head] = queuedTask{}
		l.head = (l.head + 1) % len(l.pending)
		l.size--
		if l.size == 0 {
			p.runs.Remove(l.entry)
			l.entry = nil
		} else {
			p.runs.MoveToBack(l.entry)
		}
		l.active.Add(1)
		p.mu.Unlock()
		result, err := l.runner.execute(q)
		complete(q, result, err)
		l.active.Done()
	}
}
