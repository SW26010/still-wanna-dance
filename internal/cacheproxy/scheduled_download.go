package cacheproxy

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"still-wanna-dance/internal/blocksched"
)

const (
	sourceLease         = 30 * time.Second
	sourceRenewInterval = sourceLease / 3
)

type scheduledBlock struct {
	task       *blocksched.Task
	merged     *blocksched.Demand
	published  blocksched.Need
	nextExpiry time.Time
	retiring   bool
}

// A plan keeps the resource change notification captured with its blocks.
type sessionPlan struct {
	blocks  map[int64]blockUse
	changed <-chan struct{}
	at      time.Time
	active  bool
}

type downloadSession struct {
	addressCtx     context.Context
	stopAddresses  context.CancelFunc
	s              *Server
	ctx            context.Context
	v              video
	f              *flight
	wake           chan struct{}
	reads          *blocksched.ReadRequests
	jobs           map[int64]*scheduledBlock // resource coordinator only
	finished       map[int64]bool            // Completed work in this session, including since-reclaimed blocks.
	capacity       <-chan struct{}
	sourceAt       time.Time
	admissionCheck atomic.Pointer[time.Time] // Next source check for the published plan. Read by starting workers.
	changes        *resourceChange
	leaseUntil     time.Time // Stable between confirmations; unrelated events cannot renew it.
}

func newDownloadSession(s *Server, ctx context.Context, v video, f *flight) *downloadSession {
	w := &downloadSession{s: s, ctx: ctx, v: v, f: f, wake: make(chan struct{}, 1), jobs: make(map[int64]*scheduledBlock)}
	w.addressCtx, w.stopAddresses = context.WithCancel(ctx)
	w.reads = s.scheduler.NewReadRequests(func(block int64) string { return downloadTaskKey(w.v.key, w.v.size, block) }, w.wake)
	s.mu.Lock()
	w.changes = s.watchResourceLocked(v.key)
	s.mu.Unlock()
	return w
}
func (w *downloadSession) exposeLocalReads(d *localResource) *spool {
	if w.f.spool != nil {
		return w.f.spool
	}
	if !w.f.discard {
		w.f.spool = d.makeSpool(func(ctx context.Context, offset int64) func() { return w.reads.Wait(ctx, offset/w.s.cfg.BlockSize) })
	}
	close(w.f.streaming)
	return w.f.spool
}

// run joins the task and session lifetimes before handing admitted work to the
// executor. Demand planning and task registration stay in the coordinator.
func (w *downloadSession) run(ctx context.Context, p *blocksched.Progress, block int64) blocksched.Result {
	if w.ctx.Err() != nil {
		return blocksched.Result{Err: context.Cause(w.ctx)}
	}
	if deadline, ok := w.ctx.Deadline(); ok {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, deadline)
		defer stop()
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(w.ctx, func() { cancel(context.Cause(w.ctx)) })
	defer stop()
	defer cancel(nil)
	return blocksched.Result{Err: w.fetchBlock(ctx, block, p)}
}

func (w *downloadSession) submit(block int64, j *scheduledBlock, n blocksched.Need) error {
	key := w.reads.Key(block)
	remaining := blockBytes(w.v.size, block, w.s.cfg.BlockSize)
	t, d, err := w.s.scheduler.Schedule(key, remaining, func(ctx context.Context, p *blocksched.Progress) blocksched.Result {
		// Capacity can open after a missing prefix expired, even while this
		// block has a later need-by. Replan before spending an upstream request.
		if at := w.admissionCheck.Load(); at != nil && !at.IsZero() && !time.Now().Before(*at) {
			return blocksched.Result{Err: blocksched.ErrDeferred}
		}
		return w.run(ctx, p, block)
	}, n)
	if err != nil {
		return err
	}
	t.Watch(w.wake)
	j.task, j.merged, j.published = t, d, n
	w.jobs[block] = j
	w.logDemand(block, j)
	return nil
}

func (w *downloadSession) plan(now time.Time) (map[int64]blockUse, <-chan struct{}, bool) {
	if !w.nextRenewal().After(now) {
		w.leaseUntil = now.Add(sourceLease)
	}
	blocks := blockCount(w.v.size, w.s.cfg.BlockSize)
	local := w.f.ranges
	needsExecution := func(block int64) bool {
		// A completed write can precede Done. Keep an existing execution's
		// demand until its result has been observed.
		return block >= 0 && block < blocks && (w.jobs[block] != nil || local == nil || !local.has(block))
	}
	w.s.mu.Lock()
	w.sourceAt = w.s.refreshDownloadDeadlinesLocked(w.f, w.v.key, now, w.f.ranges.firstMissing)
	plan, active := w.s.collectUsePlanLocked(w.v.key, now)
	newLookup := w.f.addresses.pending
	w.f.addresses.pending = false
	// Projection still checks actual source exits/expiry at now. Cap live
	// leases to this confirmation's fixed horizon; shorter handoffs retain
	// their original deadlines and continue to contribute nextExpiry.
	for block, use := range plan {
		// Check availability before consumption can release and reclaim a block
		// from this snapshot of ordinary usage.
		if !needsExecution(block) {
			delete(plan, block)
			continue
		}
		if use.need.LeaseUntil.After(w.leaseUntil) {
			use.need.LeaseUntil = w.leaseUntil
		}
		if use.nextExpiry.After(w.leaseUntil) {
			use.nextExpiry = w.leaseUntil
		}
		plan[block] = use
	}
	changed := w.changes.changed
	w.s.mu.Unlock()
	if newLookup {
		w.refreshAddresses(w.addressCtx, true)
	}
	for block := range w.reads.Requested() {
		if _, ok := plan[block]; !ok && needsExecution(block) {
			plan[block] = blockUse{} // The scheduler owns the independent read request.
		}
	}
	return plan, changed, active
}

// All source transitions for one block are merged before a single scheduler
// update. The scheduler never observes the intermediate GET/handoff ordering.
func (w *downloadSession) reconcile(plan map[int64]blockUse, now time.Time, changed <-chan struct{}, active bool) (time.Time, bool, error) {
	var until time.Time
	// A tighter cutoff applies before admission. Extend it only after every
	// task has received the new plan, including withdrawals.
	next := w.sourceAt
	previous := w.admissionCheck.Load()
	if previous == nil || (!next.IsZero() && (previous.IsZero() || next.Before(*previous))) {
		w.admissionCheck.Store(&next)
	}
	capacity := w.s.scheduler.CapacityChanged()
	w.capacity = nil
	order := make([]int64, 0, len(plan))
	for block := range plan {
		if j := w.jobs[block]; j == nil || j.task == nil {
			order = append(order, block)
		}
	}
	if len(order) > 1 {
		w.reads.OrderRegistration(order)
	}
	for _, block := range order {
		j := w.jobs[block]
		if j == nil {
			j = &scheduledBlock{}
		}
		j.nextExpiry = plan[block].nextExpiry
		if err := w.submit(block, j, plan[block].need); err != nil {
			if errors.Is(err, blocksched.ErrCapacity) {
				w.capacity = capacity
				continue
			}
			return until, false, err
		}
	}
	order = order[:0]
	for block, j := range w.jobs {
		if j.retiring {
			continue
		}
		use := plan[block]
		j.nextExpiry = use.nextExpiry
		until = maxTime(until, use.need.LeaseUntil)
		if j.merged == nil || j.published != use.need || !use.need.LeaseUntil.After(now) {
			order = append(order, block)
		}
	}

	// Stop accepting readers before canceling the last tasks or waiting for
	// their bodies and writes to close. A concurrent GET invalidates an idle
	// snapshot and must be planned before any irreversible task retirement.
	if !active && len(plan) == 0 && !until.After(now) && !w.s.preemptFlight(w.f, changed) {
		return until, true, nil
	}
	slices.Sort(order)
	for len(order) > 0 {
		if renewed := w.renewPrefix(order, plan, now); len(renewed) > 0 {
			for i, ok := range renewed {
				block := order[i]
				w.finishUpdate(block, plan[block].need, ok, capacity)
			}
			order = order[len(renewed):]
			continue
		}
		block := order[0]
		order = order[1:]
		j := w.jobs[block]
		n := plan[block].need
		if !n.LeaseUntil.After(now) {
			if j.merged != nil {
				j.merged.Close()
				j.merged = nil
			}
			j.published = blocksched.Need{}
			// The scheduler decides whether independent local reads still need
			// this execution. Withdrawing ordinary usage cannot cancel them.
			if j.task == nil {
				delete(w.jobs, block)
			}
			continue
		}
		if j.task == nil {
			continue // Registration above is waiting for scheduler capacity.
		}
		updated := j.merged != nil && j.merged.Update(n)
		w.finishUpdate(block, n, updated, capacity)
	}
	if previous != nil && !next.Equal(*previous) {
		w.admissionCheck.Store(&next)
	}
	return until, false, nil
}

// Only combine consecutive extensions to the session horizon. A withdrawal
// or clock change retains its position in the publication order.
func (w *downloadSession) renewPrefix(order []int64, plan map[int64]blockUse, now time.Time) []bool {
	if len(order) < 2 || !w.leaseUntil.After(now) {
		return nil
	}
	// Give pending reads a turn between large batches.
	const maxBatch = 128
	order = order[:min(len(order), maxBatch)]
	var demands []*blocksched.Demand
	for _, block := range order {
		j, n := w.jobs[block], plan[block].need
		if j.merged == nil || n.LeaseUntil != w.leaseUntil || !n.IsRenewalOf(j.published) {
			break
		}
		if demands == nil {
			demands = make([]*blocksched.Demand, 0, len(order))
		}
		demands = append(demands, j.merged)
	}
	if len(demands) < 2 {
		return nil
	}
	return w.s.scheduler.Renew(demands, w.leaseUntil)
}

func (w *downloadSession) finishUpdate(block int64, n blocksched.Need, updated bool, capacity <-chan struct{}) {
	j := w.jobs[block]
	if !updated {
		j.merged = j.task.Add(n)
		if !j.merged.Accepted() {
			// A retired task reports Done after cleanup. A task held by a
			// reader can wait for ordinary demand capacity without cancellation.
			j.merged = nil
			w.capacity = capacity
			return
		}
	}
	j.published = n
	w.logDemand(block, j)
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// reapCompleted drains task results after response and write cleanup.
func (w *downloadSession) reapCompleted() error {
	for block, j := range w.jobs {
		if j.task == nil {
			continue
		}
		select {
		case <-j.task.Done():
			if errors.Is(j.task.Err(), blocksched.ErrDeferred) {
				j.task, j.merged = nil, nil
				continue
			}
			// Lease expiry can finish before the coordinator marks retirement.
			// The scheduler's plain cancellation is still a stopped old task;
			// transport failures carry their own upstream error marker.
			j.retiring = j.retiring || j.task.Err() == context.Canceled
			if err := j.task.Err(); err != nil && !(j.retiring && errors.Is(err, context.Canceled)) {
				return err
			}
			delete(w.jobs, block)
			if j.task.Err() == nil && !w.f.discard {
				if w.finished == nil {
					w.finished = make(map[int64]bool)
				}
				w.finished[block] = true
			}
		default:
		}
	}
	return nil
}

func (w *downloadSession) close(result error) error {
	defer w.releaseResourceWatch()
	w.stopAddresses()
	defer w.f.addresses.wg.Wait()
	w.reads.Close()
	if errors.Is(result, errPreempted) {
		w.s.preemptFlight(w.f, nil)
	}
	for _, j := range w.jobs {
		if j.task != nil {
			j.task.Close()
		}
	}
	for _, j := range w.jobs {
		if j.task != nil && !errors.Is(j.task.Err(), blocksched.ErrDeferred) {
			result = preferDownloadError(result, j.task.Err())
		}
	}
	return result
}

func (w *downloadSession) releaseResourceWatch() {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	if w.changes != nil {
		w.s.unwatchResourceLocked(w.v.key)
		w.changes = nil
	}
}

func (w *downloadSession) nextPlan() (sessionPlan, error) {
	if w.ctx.Err() != nil {
		return sessionPlan{}, context.Cause(w.ctx)
	}
	if err := w.reapCompleted(); err != nil {
		return sessionPlan{}, err
	}
	now := time.Now()
	blocks, changed, active := w.plan(now)
	return sessionPlan{blocks: blocks, changed: changed, at: now, active: active}, nil
}

func (w *downloadSession) waitForChanges(timer *time.Timer, plan sessionPlan, until time.Time) {
	next := earlier(w.nextRenewal(), w.sourceAt)
	if !plan.active && len(plan.blocks) == 0 {
		next = earlier(next, until)
	}
	for _, j := range w.jobs {
		if j.nextExpiry.After(plan.at) {
			next = earlier(next, j.nextExpiry)
		}
	}
	timer.Reset(time.Until(next))
	select {
	case <-w.ctx.Done():
	case <-w.wake:
	case <-plan.changed:
	case <-w.capacity:
	case <-timer.C:
	}
}

func (s *Server) publishScheduled(ctx context.Context, path string, v video, f *flight) error {
	if f.ranges == nil {
		if f.discard {
			f.ranges = &localResource{blockSize: s.cfg.BlockSize, video: resourceVideo(v), done: make(map[int64]bool)}
		} else {
			var err error
			f.ranges, err = s.newLocalResource(v, f.log)
			if err != nil {
				return err
			}
		}
	}
	s.retentionMu.Lock()
	capture := !f.discard && (s.cfg.CacheUnlimited || s.cfg.VideoBudgetBytes > 0)
	s.retentionMu.Unlock()
	if capture {
		f.ranges.storage.beginPublicationCapture()
		defer func() {
			// Admission and reclamation both take mu. Close the old spool to
			// new GETs in the same step that makes its blocks reclaimable.
			s.mu.Lock()
			snapshot := f.ranges.storage.takePublicationSnapshot()
			if snapshot != nil {
				f.preempted = true
			}
			s.mu.Unlock()
			if snapshot != nil {
				snapshot.Close()
				s.requestBlockReclamation(v.key)
			}
		}()
	}
	if err := s.downloadAndPublish(ctx, path, v, f, capture); err != nil || f.discard {
		return err
	}
	// Keep complete blocks readable while this resource waits for its media row.
	f.progress.setStage("index")
	indexCtx, stopIndex := context.WithTimeout(ctx, s.cfg.DownloadTimeout)
	defer stopIndex()
	return s.recordVideo(indexCtx, v)
}

func (s *Server) downloadAndPublish(ctx context.Context, path string, v video, f *flight, capture bool) (result error) {
	w := newDownloadSession(s, ctx, v, f)
	defer func() { result = w.close(result) }()
	w.exposeLocalReads(f.ranges)
	f.progress.setStage("range_download")
	timer := time.NewTimer(sourceRenewInterval)
	defer timer.Stop()
	var snapshot *blockReader
	for {
		plan, err := w.nextPlan()
		if err != nil {
			return err
		}
		var complete bool
		if capture {
			snapshot = f.ranges.storage.publicationSnapshot()
			complete = snapshot != nil
		} else {
			complete = f.ranges.complete()
		}
		if complete && len(w.jobs) == 0 {
			break
		}
		if complete {
			// Drain the executors before publishing their captured data.
			select {
			case <-ctx.Done():
			case <-w.wake:
			}
			continue
		}
		if !f.discard && len(plan.blocks) == 0 && len(w.jobs) == 0 && w.allFetched() {
			if !s.preemptFlight(f, plan.changed) {
				continue // A new source invalidated completion based on old work.
			}
			return ErrNotRetained
		}
		until, retry, err := w.reconcile(plan.blocks, plan.at, plan.changed, plan.active)
		if err != nil {
			return err
		}
		if retry {
			continue
		}
		if !plan.active && len(plan.blocks) == 0 && !until.After(plan.at) {
			return errPreempted
		}
		w.waitForChanges(timer, plan, until)
	}
	// Hashing and publication stay bounded without charging the preceding
	// intentional waits between playback-driven block executions.
	if f.discard {
		return nil
	}
	if !capture {
		return ErrNotRetained
	}
	ctx, stopPublication := context.WithTimeout(ctx, s.cfg.DownloadTimeout)
	defer stopPublication()
	return s.publishBlocks(ctx, path, v, f, snapshot)
}

func (w *downloadSession) nextRenewal() time.Time {
	return w.leaseUntil.Add(sourceRenewInterval - sourceLease)
}

// Historical completion only permits exit when the plan has no remaining work.
// It never establishes current local availability.
func (w *downloadSession) allFetched() bool {
	for block := int64(0); block < blockCount(w.v.size, w.s.cfg.BlockSize); block++ {
		if !w.finished[block] && !w.f.ranges.has(block) {
			return false
		}
	}
	return true
}
