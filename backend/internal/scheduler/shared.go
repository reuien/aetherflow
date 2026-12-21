package scheduler

import (
	"context"
	"errors"
	"math/bits"
	"sync"
	"sync/atomic"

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
		p := &fairPool{ctx: ctx, shards: make([]readyShard, min(4, n, maxRuns)), wake: make([]chan struct{}, n), idle: make([]atomic.Uint64, (n+63)/64)}
		p.workers.Add(n)
		for i := range n {
			p.wake[i] = make(chan struct{}, 1)
			go p.work(i)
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
			q.workers.Wait()
		}
	}, nil
}

type fairPool struct {
	http, model *fairPool
	ctx         context.Context
	slots       chan struct{}
	shards      []readyShard
	sequence    atomic.Uint64
	wake        []chan struct{}
	idle        []atomic.Uint64
	workers     sync.WaitGroup
}

// A single lock protects this ring and the pending FIFOs of its lanes.
// nonempty is only a scan hint; the ring is always rechecked under mu.
type readyShard struct {
	mu       sync.Mutex
	front    *runLane
	nonempty atomic.Bool
}

// A lane belongs to one invocation, even when callers reuse a run ID.
// Only the run's scheduler submits and closes. Workers own dequeued tasks.
type runLane struct {
	http, model *runLane
	pool        *fairPool
	key         uint64
	runner      Pool
	detach      func() bool
	prev, next  *runLane
	pending     []sharedTask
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
	// Use an admission sequence: external IDs may be empty or reused.
	return &runLane{pool: p, key: p.sequence.Add(1) - 1, runner: Pool{ctx: ctx}, detach: context.AfterFunc(p.ctx, cancel), pending: make([]sharedTask, s.config.MaxParallelism)}, nil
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
		*target = &runLane{pool: p, key: l.key, runner: Pool{ctx: l.runner.ctx}, pending: make([]sharedTask, len(l.pending))}
	}
	return *target
}

// Ready lanes form a circular list under p.mu. Reuse the lane itself
// so reactivating an empty queue needs no allocation and rotation is O(1).
func (p *readyShard) enqueue(l *runLane) {
	if p.front == nil {
		l.prev, l.next = l, l
		p.front = l
		p.nonempty.Store(true)
		return
	}
	l.prev, l.next = p.front.prev, p.front
	l.prev.next, l.next.prev = l, l
}

func (p *readyShard) remove(l *runLane) {
	if l.next == l {
		p.front = nil
		p.nonempty.Store(false)
	} else {
		l.prev.next, l.next.prev = l.next, l.prev
		if p.front == l {
			p.front = l.next
		}
	}
	l.prev, l.next = nil, nil
}

func (l *runLane) shard() *readyShard {
	return &l.pool.shards[l.key%uint64(len(l.pool.shards))]
}

// Graph dispatch delivers directly to the run's bounded event queue.
// Standalone Submit callers retain the one-shot completion contract.
type sharedTask struct {
	queuedTask
	events chan<- schedulerEvent
}

func (q sharedTask) finish(result executor.Result, err error) {
	if q.events == nil {
		complete(q.queuedTask, result, err)
		return
	}
	c := Completion{TaskID: q.task.ID, Result: result, Err: err}
	sendSchedulerEvent(q.ctx, q.events, schedulerEvent{nodeID: q.task.ID, completion: c})
}

func (l *runLane) Submit(ctx context.Context, t Task) (<-chan Completion, error) {
	ch := make(chan Completion, 1)
	if err := l.submit(sharedTask{queuedTask: queuedTask{task: t, ctx: ctx, completion: ch}}); err != nil {
		return nil, err
	}
	return ch, nil
}

func (l *runLane) submit(q sharedTask) error {
	p := l.shard()
	p.mu.Lock()
	if l.pool.ctx.Err() != nil {
		p.mu.Unlock()
		return ErrPoolClosed
	}
	if err := q.ctx.Err(); err != nil {
		p.mu.Unlock()
		return err
	}
	// dispatch counts queued tasks against MaxParallelism, bounding this FIFO.
	l.pending[(l.head+l.size)%len(l.pending)] = q
	if l.size == 0 {
		p.enqueue(l)
	}
	l.size++
	p.mu.Unlock()
	l.pool.notify()
	return nil
}

// Reserve one idle worker before signaling. A buffered notification already
// pending for that worker also guarantees a rescan, so signals can coalesce.
func (p *fairPool) notify() {
	for i := range p.idle {
		word := &p.idle[i]
		for mask := word.Load(); mask != 0; mask = word.Load() {
			if !word.CompareAndSwap(mask, mask&(mask-1)) {
				continue
			}
			id := 64*i + bits.TrailingZeros64(mask)
			select {
			case p.wake[id] <- struct{}{}:
			default:
			}
			return
		}
	}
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
	p := l.shard()
	p.mu.Lock()
	if l.next != nil {
		p.remove(l)
	}
	p.mu.Unlock()
	for i := range l.size {
		q := l.pending[(l.head+i)%len(l.pending)]
		q.finish(executor.Result{}, context.Canceled)
	}
	l.active.Wait()
}

func (p *readyShard) claimLocked() (*runLane, sharedTask) {
	if p.front == nil {
		p.mu.Unlock()
		return nil, sharedTask{}
	}
	l := p.front
	q := l.pending[l.head]
	l.pending[l.head] = sharedTask{}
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
	return l, q
}

// Rotate the first probe after each claim. A hot shard may use every
// worker in its class, but cannot monopolize the next scan.
func (p *fairPool) take(cursor *int, probe bool) (*runLane, sharedTask) {
	for range p.shards {
		sh := &p.shards[*cursor]
		*cursor = (*cursor + 1) % len(p.shards)
		if sh.nonempty.Load() {
			// Prefer immediately available work on the first scan. The
			// pre-park scan blocks on a busy shard so no work is stranded.
			if probe {
				if !sh.mu.TryLock() {
					continue
				}
			} else {
				sh.mu.Lock()
			}
			if l, q := sh.claimLocked(); l != nil {
				return l, q
			}
		}
	}
	return nil, sharedTask{}
}

func (p *fairPool) work(id int) {
	cursor := id % len(p.shards)
	word := &p.idle[id/64]
	bit := uint64(1) << (id % 64)
	wake := p.wake[id]
	defer p.workers.Done()
	for p.ctx.Err() == nil {
		l, q := p.take(&cursor, true)
		if l == nil {
			// Register before the second scan so a racing submit either becomes
			// visible to the scan or leaves a wake token. Tokens never own tasks.
			word.Or(bit)
			l, q = p.take(&cursor, false)
			if l == nil {
				select {
				case <-p.ctx.Done():
				case <-wake:
				}
				word.And(^bit)
				continue
			}
			// A submit may have reserved this worker while it was already
			// claiming another task. Pass that wake on before executing:
			// a slow task must not strand queued work behind sleeping peers.
			if word.And(^bit)&bit == 0 {
				p.notify()
			}
		}
		if p.ctx.Err() != nil {
			q.finish(executor.Result{}, ErrPoolClosed)
			l.active.Done()
			return
		}
		result, err := l.runner.executeTask(q.queuedTask, q.events != nil)
		q.finish(result, err)
		l.active.Done()
	}
}
