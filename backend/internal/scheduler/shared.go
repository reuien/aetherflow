package scheduler

import (
	"container/list"
	"context"
	"errors"
	"sync"

	"github.com/reuien/aetherflow/internal/executor"
)

type runPool interface {
	Submit(context.Context, Task) (<-chan Completion, error)
	Close()
}

// Experimental, package-private. New continues to use a pool per run.
func newSharedScheduler(reg *executor.Registry, cfg Config, workers, maxRuns int) (*Scheduler, func(), error) {
	s, err := New(reg, cfg)
	if err != nil {
		return nil, nil, err
	}
	if workers < 1 || maxRuns < 1 || workers > maxRuns*cfg.MaxParallelism {
		return nil, nil, errors.New("invalid shared pool budget")
	}
	ctx, stop := context.WithCancel(context.Background())
	p := &fairPool{ctx: ctx, slots: make(chan struct{}, maxRuns)}
	p.ready = sync.NewCond(&p.mu)
	s.shared = p
	p.workers.Add(workers)
	for range workers {
		go p.work()
	}
	return s, func() {
		stop()
		p.mu.Lock()
		p.ready.Broadcast()
		p.mu.Unlock()
		p.workers.Wait()
	}, nil
}

type fairPool struct {
	ctx     context.Context
	slots   chan struct{}
	mu      sync.Mutex
	ready   *sync.Cond
	runs    list.List
	workers sync.WaitGroup
}

// A lane belongs to one invocation, even when callers reuse a run ID.
// Only the run's scheduler submits and closes. Workers own dequeued tasks.
type runLane struct {
	pool       *fairPool
	runner     Pool
	detach     func() bool
	entry      *list.Element
	pending    []queuedTask
	head, size int
	active     sync.WaitGroup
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
	<-p.slots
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
