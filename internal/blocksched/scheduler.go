// Package blocksched schedules opaque pieces of work. Callers own
// content identity and storage; the scheduler owns demand leases and execution.
package blocksched

import (
	"container/heap"
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrClosed   = errors.New("block scheduler closed")
	ErrCapacity = errors.New("block scheduler metadata capacity reached")
	ErrDeferred = errors.New("queued block deferred for more urgent work")
)

// ReadyBy and Rolling independently contribute to the earliest source need-by.
type Need struct {
	ReadyBy, LeaseUntil time.Time
	Rolling             RollingDeadline
	// Opportunistic preserves an independent ordinary demand that can use
	// capacity before ReadyBy. It bypasses only the window, never the quota.
	Opportunistic bool
	// OpportunisticOrder sorts early work by preparation order, then by task
	// registration order. Finite admission ignores it.
	OpportunisticOrder uint64
	// WindowClosed keeps a valid source without admitting new work from it.
	// Only a source update can reopen it; elapsed time cannot. Independent
	// open contributions and actual reads still qualify, and running work
	// keeps its normal lease lifecycle.
	WindowClosed bool
}

// IsRenewalOf compares the published clocks, including both rolling fields.
// Their evaluated deadlines can coincide now and diverge later.
func (n Need) IsRenewalOf(previous Need) bool {
	if !n.LeaseUntil.After(previous.LeaseUntil) {
		return false
	}
	previous.LeaseUntil = n.LeaseUntil
	return n == previous
}

// priority is scheduler-owned. Callers can publish ordinary usage only;
// actual local read waits supply Blocking independently of those leases.
type priority struct {
	Need
	Blocking  bool
	WaitSince time.Time // earliest active read; observation only, not a deadline
}

type Result struct {
	Err error
}

// Run must close bodies and finish writes before returning. Cancellation ends
// this task; later work is scheduled anew. Queued tasks need no data buffer.
type Run func(context.Context, *Progress) Result

type Progress struct {
	// Written by the executor and read only after Run returns.
	admitted, ready time.Time
	work            int64

	promotionMu      sync.Mutex
	promotedSince    time.Time
	promotionChanged context.Context
	notifyPromotion  context.CancelFunc
}

// BlockingPromotion reports a read that promoted this already-running task.
// The executor starts observing after FirstDispatchNeedBy consumes any existing
// wait. Subsequent promotions and withdrawals cancel the returned context.
// An executor using AfterFunc should fetch a fresh snapshot before acting.
func (p *Progress) BlockingPromotion() (time.Time, context.Context) {
	p.promotionMu.Lock()
	defer p.promotionMu.Unlock()
	if p.promotionChanged == nil {
		p.promotionChanged, p.notifyPromotion = context.WithCancel(context.Background())
	}
	return p.promotedSince, p.promotionChanged
}

func (p *Progress) updatePromotion(previous, current priority) {
	if previous.Blocking == current.Blocking && previous.WaitSince.Equal(current.WaitSince) {
		return
	}
	p.promotionMu.Lock()
	defer p.promotionMu.Unlock()
	// A wait covered at admission or first dispatch stays covered as long
	// as any reader remains. A new blocking period can promote the task.
	if p.promotedSince.IsZero() && (previous.Blocking || !current.Blocking) {
		return
	}
	p.promotedSince = current.WaitSince
	if p.notifyPromotion != nil {
		p.notifyPromotion()
		p.promotionChanged, p.notifyPromotion = nil, nil
	}
}

// Ready records when a checked block becomes readable. Call only for a block,
// not a sequential whole-resource fallback. Cleanup may continue after Ready;
// the active slot is held until Run returns. The executor serializes this call
// and joins any worker that can publish a block before returning from Run.
func (p *Progress) Ready() {
	if p.ready.IsZero() {
		p.ready = time.Now()
	}
}

type Config struct {
	// SampleBytes selects comparable complete-work observations. Zero disables
	// sampling; callers define their work size independently of scheduling.
	SampleBytes int64
	// SoftLimit bounds ordinary admission. Actual blocked reads bypass both
	// this limit and growth pacing; metadata capacity still bounds total work.
	SoftLimit, MaxTasks, MaxDemands int
	GrowInterval                    time.Duration
	// PrepareAhead is the full lead M in ReadyBy <= now + M; zero uses DefaultPrepareAhead.
	PrepareAhead time.Duration
	// Optional event sink; it must be fast and must not call back into Scheduler.
	Observe func(Event)
}
type Event struct {
	Kind, Key, Reason       string
	Active, Open            int
	Blocking, Opportunistic bool
	ReadyBy, WaitSince      time.Time
	WorkBytes               int64
	BlockTime, PrepareAhead time.Duration
	Overdue                 bool
}

type Scheduler struct {
	commands chan func(*state)
	finished chan completion
	done     chan struct{}
	once     sync.Once
}

type Task struct {
	s    *Scheduler
	key  string
	done chan struct{}
	err  error // read only after Done
	wake chan<- struct{}
}

// TaskNeedBy returns the earliest current source need-by, or zero for untimed work.
func (s *Scheduler) TaskNeedBy(key string) (readyBy time.Time) {
	s.call(func(st *state) {
		if j := st.jobs[key]; j != nil {
			readyBy = j.priorityAt(time.Now()).ReadyBy
		}
	})
	return readyBy
}

// FirstDispatchNeedBy reads the deadline for the initial route selection.
// That selection serves an already waiting reader, so only a later transition
// from ordinary to blocking can start a second request. DNS discovery can
// cause the executor to refresh this snapshot before it sends the first request.
func (s *Scheduler) FirstDispatchNeedBy(key string) (needBy time.Time) {
	s.call(func(st *state) {
		if j := st.jobs[key]; j != nil {
			p := j.priorityAt(time.Now())
			needBy = p.ReadyBy
			if p.Blocking {
				waiting := st.withReads(key, Need{}).WaitSince
				if waiting.IsZero() {
					// A canceled GET can still be registered. Restore ordinary
					// priority before a later reader promotes this execution.
					st.refresh(j)
					return
				}
				needBy = earlier(needBy, waiting)
				if run := j.progress; run != nil {
					run.promotionMu.Lock()
					run.promotedSince = time.Time{}
					run.promotionMu.Unlock()
				}
			}
		}
	})
	return needBy
}

// Watch coalesces completion notifications for a resource coordinator. It does
// not create a waiting goroutine for every queued block.
func (t *Task) Watch(wake chan<- struct{}) {
	t.s.call(func(s *state) {
		t.wake = wake
		select {
		case <-t.done:
			notify(wake)
		default:
		}
	})
}
func notify(wake chan<- struct{}) {
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (t *Task) Done() <-chan struct{} { return t.done }
func (t *Task) Err() error            { <-t.done; return t.err }
func (t *Task) Close() {
	t.s.call(func(s *state) {
		if j := s.jobs[t.key]; j != nil && j.task == t {
			s.retire(j, context.Canceled)
		}
	})
}

type Demand struct {
	task *Task
	id   uint64
}

func (d *Demand) Accepted() bool { return d.id != 0 }

func (t *Task) Add(n Need) *Demand {
	d := &Demand{task: t}
	t.s.call(func(s *state) { d = s.add(t, n) })
	return d
}

func (s *state) add(t *Task, n Need) *Demand {
	d := &Demand{task: t}
	j := s.jobs[t.key]
	if j == nil || j.task != t || j.retiring || s.demandCount >= s.cfg.MaxDemands || !n.LeaseUntil.After(time.Now()) {
		return d
	}
	s.sequence++
	d.id = s.sequence
	v := &lease{id: d.id, job: j, need: n, index: -1}
	j.needs[d.id] = v
	s.demandCount++
	heap.Push(&s.expiry, v)
	s.refresh(j)
	return d
}

// Update cannot recreate an expired, closed or replaced demand.
func (d *Demand) Update(n Need) bool {
	ok := false
	d.task.s.call(func(s *state) {
		if v := s.lookup(d); v != nil && n.LeaseUntil.After(time.Now()) {
			s.update(v, n)
			ok = true
		}
	})
	return ok
}

func (s *state) update(v *lease, n Need) {
	renewal := n.IsRenewalOf(v.need)
	v.need = n
	heap.Fix(&s.expiry, v.index)
	// A reader's context can be canceled before its cleanup command arrives.
	if !renewal || len(s.reads[v.job.task.key]) != 0 {
		s.refresh(v.job)
	}
}

// Renew extends live demands to a common horizon. Each result corresponds to
// one handle; a rejected handle leaves the other renewals unaffected.
func (s *Scheduler) Renew(demands []*Demand, until time.Time) []bool {
	renewed := make([]bool, len(demands))
	s.call(func(st *state) {
		for i, d := range demands {
			if d == nil || d.task == nil || d.task.s != s {
				continue
			}
			// Check expiry at each handle, even if it was live at batch start.
			v := st.lookup(d)
			if v == nil || !until.After(v.need.LeaseUntil) {
				continue
			}
			n := v.need
			n.LeaseUntil = until
			st.update(v, n)
			renewed[i] = true
		}
	})
	return renewed
}

// Close withdraws this contribution. A late Update cannot recreate it.
func (d *Demand) Close() {
	d.task.s.call(func(s *state) {
		v := s.lookup(d)
		if v == nil {
			return
		}
		j := v.job
		s.removeLease(v)
		s.refresh(j)
	})
}

type job struct {
	task      *Task
	run       Run
	remaining int64
	needs     map[uint64]*lease
	need      priority
	index     [2]int // one membership per deadline/opportunistic heap
	rolling   map[time.Time]*rollingJob
	sequence  uint64
	cancel    context.CancelCauseFunc
	progress  *Progress
	retiring  bool
	terminal  error
}
type lease struct {
	id    uint64
	job   *job
	need  Need
	index int
}
type completion struct {
	job    *job
	result Result
}
type state struct {
	s                   *Scheduler
	cfg                 Config
	jobs                map[string]*job
	reads               map[string]map[*readWait]bool
	ready               readyHeap
	untimed             readyHeap
	rolling             map[time.Time]*rollingHeap
	expiry              leaseHeap
	sequence            uint64
	active, demandCount int
	closing             bool
	control             controller
	capacityChanged     chan struct{}
	observers           map[chan<- struct{}]bool
}

func New(cfg Config) *Scheduler {
	cfg.SoftLimit = max(1, cfg.SoftLimit)
	if cfg.PrepareAhead <= 0 {
		cfg.PrepareAhead = DefaultPrepareAhead
	}
	if cfg.MaxTasks <= 0 {
		cfg.MaxTasks = 4096
	}
	if cfg.MaxDemands <= 0 {
		cfg.MaxDemands = 32768
	}
	s := &Scheduler{commands: make(chan func(*state), 64), finished: make(chan completion, cfg.SoftLimit), done: make(chan struct{})}
	st := &state{s: s, cfg: cfg, jobs: make(map[string]*job), reads: make(map[string]map[*readWait]bool), capacityChanged: make(chan struct{})}
	st.untimed.slot = 1
	st.control.open = cfg.SoftLimit
	if cfg.GrowInterval > 0 {
		st.control.open = 1
	}
	go st.loop()
	return s
}

func (s *Scheduler) call(fn func(*state)) bool {
	ack := make(chan struct{})
	select {
	case s.commands <- func(st *state) { fn(st); close(ack) }:
		select {
		case <-ack:
			return true
		case <-s.done:
			return false
		}
	case <-s.done:
		return false
	}
}

func (s *Scheduler) Close() {
	s.once.Do(func() {
		s.call(func(st *state) {
			st.closing = true
			st.capacityAvailable()
			for _, j := range st.jobs {
				st.retire(j, ErrClosed)
			}
		})
	})
	<-s.done
}

// SetSoftLimit changes only ordinary admission. Existing executions drain;
// raising the ceiling still uses the configured growth interval. Call outside
// Observe, which runs on the scheduler goroutine.
func (s *Scheduler) SetSoftLimit(limit int) bool {
	if limit < 1 {
		return false
	}
	return s.call(func(st *state) {
		st.cfg.SoftLimit = limit
		st.control.open = min(st.control.open, limit)
		if st.cfg.GrowInterval <= 0 {
			st.control.open = limit
		}
		st.control.nextGrow = time.Time{}
		st.emit("capacity", "limit_changed", nil)
	})
}
func (s *state) lookup(d *Demand) *lease {
	j := s.jobs[d.task.key]
	if j == nil || j.task != d.task || j.retiring {
		return nil
	}
	v := j.needs[d.id]
	if v == nil || !v.need.LeaseUntil.After(time.Now()) {
		return nil
	}
	return v
}
func (s *state) removeLease(v *lease) {
	heap.Remove(&s.expiry, v.index)
	delete(v.job.needs, v.id)
	s.demandCount--
	s.capacityAvailable()
}
func (s *state) refresh(j *job) {
	previous := j.need
	n := Need{}
	hasLease := false
	var rolling map[time.Time]time.Duration
	now := time.Now()
	for _, v := range j.needs {
		if !v.need.LeaseUntil.After(now) {
			continue
		}
		if hasLease && !n.WindowClosed && v.need.WindowClosed {
			continue
		}
		if n.WindowClosed && !v.need.WindowClosed {
			n.ReadyBy, rolling = time.Time{}, nil
		}
		hasLease = true
		n.WindowClosed = v.need.WindowClosed
		if !v.need.WindowClosed && (v.need.Opportunistic || v.need.EarliestReady().IsZero()) {
			if !n.Opportunistic || v.need.OpportunisticOrder < n.OpportunisticOrder {
				n.OpportunisticOrder = v.need.OpportunisticOrder
			}
			n.Opportunistic = true
		}
		n.ReadyBy = earlier(n.ReadyBy, v.need.ReadyBy)
		if d := v.need.Rolling; !d.Base.IsZero() {
			if rolling == nil {
				rolling = make(map[time.Time]time.Duration)
			}
			if offset, ok := rolling[d.Base]; !ok || d.Offset < offset {
				rolling[d.Base] = d.Offset
			}
		}
	}
	p := priority{Need: n}
	if !j.retiring {
		p = s.withReads(j.task.key, n)
	}
	j.need = p
	if j.progress != nil {
		j.progress.updatePromotion(previous, p)
	}
	wasQueued := j.index[0] >= 0 || j.index[1] >= 0 || len(j.rolling) > 0
	rollingChanged := s.updateRolling(j, rolling)
	if rollingChanged || previous.Blocking != p.Blocking || previous.ReadyBy != p.ReadyBy || previous.Opportunistic != p.Opportunistic || previous.WindowClosed != p.WindowClosed {
		s.capacityAvailable()
	}
	if j.retiring {
		s.unqueue(j)
		if j.cancel != nil {
			j.cancel(j.terminal)
		}
		return
	}
	if !hasLease && !p.Blocking {
		s.emit("retired", "no_demand", j)
		s.retire(j, context.Canceled)
		return
	}
	if j.cancel != nil {
		return
	}
	s.ready.set(j, p.Blocking || !p.WindowClosed && !p.ReadyBy.IsZero())
	s.untimed.set(j, !p.Blocking && p.Opportunistic)
	if !wasQueued {
		s.emit("queued", "demand", j)
	}
}
func (s *state) unqueue(j *job) {
	s.ready.set(j, false)
	s.untimed.set(j, false)
	for _, entry := range j.rolling {
		s.dequeueRolling(entry)
	}
}
func needBefore(a, b priority) bool {
	if a.Blocking != b.Blocking {
		return a.Blocking
	}
	if a.Blocking {
		return false
	}
	if a.WindowClosed != b.WindowClosed {
		return !a.WindowClosed
	}
	if a.ReadyBy.IsZero() != b.ReadyBy.IsZero() {
		return !a.ReadyBy.IsZero()
	}
	return a.ReadyBy.Before(b.ReadyBy)
}
func (s *state) retire(j *job, err error) {
	if j.retiring {
		return
	}
	j.retiring, j.terminal = true, err
	s.observationChanged()
	for _, v := range j.needs {
		s.removeLease(v)
	}
	s.refresh(j)
	if j.cancel == nil {
		s.finish(j, err)
	}
}
func (s *state) finish(j *job, err error) {
	s.unqueue(j)
	for _, v := range j.needs {
		s.removeLease(v)
	}
	delete(s.jobs, j.task.key)
	s.capacityAvailable()
	j.task.err = err
	close(j.task.done)
	notify(j.task.wake)
}
func (s *state) emit(kind, reason string, j *job) {
	s.observationChanged()
	if s.cfg.Observe == nil {
		return
	}
	e := Event{Kind: kind, Reason: reason, Active: s.active, Open: s.control.open, PrepareAhead: s.cfg.PrepareAhead}
	if j != nil {
		now := time.Now()
		e.Key, e.Blocking, e.ReadyBy, e.WorkBytes = j.task.key, j.need.Blocking, j.priorityAt(now).ReadyBy, j.remaining
		e.WaitSince = j.need.WaitSince
		e.Opportunistic = j.need.Opportunistic
		if kind == "started" && !e.ReadyBy.IsZero() {
			e.Overdue = e.ReadyBy.Before(now)
		}
		if kind == "sample" {
			e.BlockTime = j.progress.ready.Sub(j.progress.admitted)
		}
	}
	s.cfg.Observe(e)
}
func (s *state) dispatch(now time.Time) {
	for {
		j := s.nextReady(now)
		if j == nil {
			return
		}
		// Read cancellation can precede its asynchronous cleanup command.
		// Refresh and select again before granting admission from stale Blocking.
		if j.need.Blocking && !s.withReads(j.task.key, j.need.Need).Blocking {
			s.refresh(j)
			continue
		}
		// Blocking bypasses admission but remains part of active until cleanup.
		if !j.need.Blocking && s.active >= s.control.open {
			return
		}
		s.unqueue(j)
		ctx, cancel := context.WithCancelCause(context.Background())
		j.cancel, j.progress = cancel, new(Progress)
		j.progress.admitted, j.progress.work = time.Now(), j.remaining
		s.active++
		s.emit("started", "demand", j)
		go func() { s.s.finished <- completion{j, j.run(ctx, j.progress)} }()
	}
}

func (s *state) expireLeases(now time.Time) {
	for len(s.expiry) > 0 && !s.expiry[0].need.LeaseUntil.After(now) {
		v := heap.Pop(&s.expiry).(*lease)
		delete(v.job.needs, v.id)
		s.demandCount--
		s.emit("expired", "lease", v.job)
		s.refresh(v.job)
	}
}

func (s *state) loop() {
	defer close(s.s.done)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		now := time.Now()
		s.expireLeases(now)
		s.dispatch(now)
		s.regulate(now)
		if s.closing && s.active == 0 {
			return
		}
		timer.Stop()
		var tick <-chan time.Time
		next := s.nextControlEvent(now)
		if len(s.expiry) > 0 {
			next = earlier(next, s.expiry[0].need.LeaseUntil)
		}
		if !next.IsZero() {
			timer.Reset(max(0, time.Until(next)))
			tick = timer.C
		}
		select {
		case fn := <-s.s.commands:
			// A command may win selection against a due timer. Apply actual
			// expiry first so a new demand cannot revive the expired task.
			now := time.Now()
			s.expireLeases(now)
			fn(s)
		case c := <-s.s.finished:
			j := c.job
			if c.result.Err == nil && j.progress.comparable(s.cfg.SampleBytes) {
				s.emit("sample", "readable_block", j)
			}
			j.cancel(nil)
			j.cancel = nil
			s.active--
			if j.retiring {
				err := j.terminal
				if c.result.Err != nil && !errors.Is(c.result.Err, context.Canceled) && !errors.Is(c.result.Err, context.DeadlineExceeded) {
					err = c.result.Err
				}
				s.finish(j, err)
			} else {
				s.emit("finished", "execution", j)
				s.finish(j, c.result.Err)
			}
		case <-tick:
		}
	}
}

type readyHeap struct {
	jobs []*job
	slot int
}

func (h readyHeap) Len() int    { return len(h.jobs) }
func (h readyHeap) first() *job { return h.jobs[0] }
func (h *readyHeap) set(j *job, member bool) {
	index := j.index[h.slot]
	if index >= 0 {
		if member {
			heap.Fix(h, index)
		} else {
			heap.Remove(h, index)
		}
	} else if member {
		heap.Push(h, j)
	}
}
func (h readyHeap) Less(i, j int) bool {
	a, b := h.jobs[i], h.jobs[j]
	if h.slot == 1 {
		if a.need.OpportunisticOrder != b.need.OpportunisticOrder {
			return a.need.OpportunisticOrder < b.need.OpportunisticOrder
		}
		return a.sequence < b.sequence
	}
	if needBefore(a.need, b.need) {
		return true
	}
	if needBefore(b.need, a.need) {
		return false
	}
	return a.sequence < b.sequence
}
func (h readyHeap) Swap(i, j int) {
	h.jobs[i], h.jobs[j] = h.jobs[j], h.jobs[i]
	h.jobs[i].index[h.slot], h.jobs[j].index[h.slot] = i, j
}
func (h *readyHeap) Push(v any) {
	j := v.(*job)
	j.index[h.slot] = len(h.jobs)
	h.jobs = append(h.jobs, j)
}
func (h *readyHeap) Pop() any {
	a := h.jobs
	j := a[len(a)-1]
	a[len(a)-1] = nil
	h.jobs = a[:len(a)-1]
	j.index[h.slot] = -1
	return j
}

type leaseHeap []*lease

func (h leaseHeap) Len() int           { return len(h) }
func (h leaseHeap) Less(i, j int) bool { return h[i].need.LeaseUntil.Before(h[j].need.LeaseUntil) }
func (h leaseHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *leaseHeap) Push(v any)        { l := v.(*lease); l.index = len(*h); *h = append(*h, l) }
func (h *leaseHeap) Pop() any {
	a := *h
	l := a[len(a)-1]
	a[len(a)-1] = nil
	*h = a[:len(a)-1]
	l.index = -1
	return l
}
