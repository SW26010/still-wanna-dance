package blocksched

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func waitForKey(t *testing.T, s *Scheduler, key string) func() {
	t.Helper()
	r := s.NewReadRequests(func(int64) string { return key }, nil)
	end := r.Wait(context.Background(), 0)
	t.Cleanup(r.Close)
	return end
}

func TestBlockingPromotionTracksOnlyLiveReadsAfterAdmission(t *testing.T) {
	for _, initiallyBlocking := range []bool{false, true} {
		t.Run(fmt.Sprint(initiallyBlocking), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := New(Config{SoftLimit: 1})
				defer s.Close()
				r := s.NewReadRequests(func(int64) string { return "block" }, nil)
				defer r.Close()
				if initiallyBlocking {
					endInitial := r.Wait(t.Context(), 0)
					defer endInitial()
				}
				start := make(chan *Progress, 1)
				_, demand, err := s.Schedule("block", 1, func(ctx context.Context, p *Progress) Result {
					start <- p
					<-ctx.Done()
					return Result{Err: ctx.Err()}
				}, need(0, time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				defer demand.Close()
				p := <-start
				since, changed := p.BlockingPromotion()
				if !since.IsZero() {
					t.Fatal("admission was reported as a promotion")
				}
				if initiallyBlocking {
					// Remove all admission reads without retiring this ordinary lease.
					r.Close()
					r = s.NewReadRequests(func(int64) string { return "block" }, nil)
					defer r.Close()
				}
				time.Sleep(time.Millisecond)
				firstAt := time.Now()
				endFirst := r.Wait(t.Context(), 0)
				<-changed.Done()
				since, changed = p.BlockingPromotion()
				if !since.Equal(firstAt) {
					t.Fatalf("first promotion %v, want %v", since, firstAt)
				}
				time.Sleep(time.Millisecond)
				secondAt := time.Now()
				endSecond := r.Wait(t.Context(), 0)
				select {
				case <-changed.Done():
					t.Fatal("a later reader duplicated the promotion")
				default:
				}
				endFirst()
				<-changed.Done()
				since, changed = p.BlockingPromotion()
				if !since.Equal(secondAt) {
					t.Fatal("waiting time still includes the withdrawn reader")
				}
				endSecond()
				<-changed.Done()
				if since, _ = p.BlockingPromotion(); !since.IsZero() {
					t.Fatal("withdrawn wait is still reported")
				}
			})
		})
	}
}

func TestDemandUpdateRechecksCanceledReadBeforeCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{})
		defer s.Close()
		started := make(chan *Progress, 1)
		task, d, err := s.Schedule("block", 1, func(ctx context.Context, p *Progress) Result {
			started <- p
			<-ctx.Done()
			return Result{Err: ctx.Err()}
		}, need(0, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		p := <-started
		reads := s.NewReadRequests(func(int64) string { return "block" }, nil)
		defer reads.Close()
		ctx, cancel := context.WithCancel(t.Context())
		end := reads.Wait(ctx, 0)
		since, _ := p.BlockingPromotion()
		cancel()
		until := time.Now().Add(2 * time.Second)
		if since.IsZero() || !d.Update(Need{LeaseUntil: until, WindowClosed: true}) {
			t.Fatal("missing promotion or rejected handoff")
		}
		if since, _ := p.BlockingPromotion(); !since.IsZero() {
			t.Fatal("canceled reader kept its promotion until cleanup")
		}
		end()
		if err := task.Err(); err != context.Canceled || time.Now() != until {
			t.Fatal("read cleanup disturbed the handoff cutoff", err, time.Now())
		}
	})
}

func TestCanceledReadBeforeAdmissionDoesNotStartClosedTask(t *testing.T) {
	for _, taskFirst := range []bool{false, true} {
		name := "read-before-task"
		if taskFirst {
			name = "task-before-read"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var runs atomic.Int32
				s := New(Config{SoftLimit: 1, Observe: func(e Event) {
					if e.Key == "block" && e.Kind == "queued" && e.Blocking {
						// Cancel before dispatch, while endRead is still pending.
						cancel()
					}
				}})
				defer s.Close()
				reads := s.NewReadRequests(func(int64) string { return "block" }, nil)
				defer reads.Close()
				if !taskFirst {
					defer reads.Wait(ctx, 0)()
				}
				n := Need{ReadyBy: time.Now().Add(time.Minute), LeaseUntil: time.Now().Add(15 * time.Second), WindowClosed: true}
				task, handoff, err := s.Schedule("block", 1, func(context.Context, *Progress) Result {
					runs.Add(1)
					return Result{}
				}, n)
				if err != nil {
					t.Fatal(err)
				}
				defer handoff.Close()
				if taskFirst {
					defer reads.Wait(ctx, 0)()
				}
				synctest.Wait()
				if ctx.Err() == nil || runs.Load() != 0 {
					t.Fatal("read canceled before admission still started closed work", ctx.Err(), runs.Load())
				}
				// The handoff remains valid, and an independent source can still
				// start this task before the canceled read's cleanup arrives.
				ordinary := task.Add(need(0, time.Minute))
				defer ordinary.Close()
				if !ordinary.Accepted() {
					t.Fatal("canceled read retired a task with a valid handoff")
				}
				if err := task.Err(); err != nil || runs.Load() != 1 {
					t.Fatal("independent demand could not start the retained task", err, runs.Load())
				}
			})
		})
	}
}

func TestReadWaitsBeforeRegistrationAndIndependentWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1, GrowInterval: time.Hour})
		defer s.Close()
		started := make(chan string, 3)
		run := func(key string) Run {
			return func(ctx context.Context, _ *Progress) Result {
				started <- key
				<-ctx.Done()
				return Result{Err: ctx.Err()}
			}
		}
		s.Schedule("held", 1, run("held"), need(0, time.Hour))
		<-started
		r := s.NewReadRequests(func(int64) string { return "shared" }, nil)
		defer r.Close()
		one, two := r.Wait(context.Background(), 7), r.Wait(context.Background(), 7)
		if len(r.Requested()) != 1 || !r.Requested()[7] {
			t.Fatal("read before task registration was lost")
		}
		task, ordinary, err := s.Schedule("shared", 1, run("shared"), need(time.Hour, 2*time.Hour))
		if err != nil || <-started != "shared" {
			t.Fatal("missing read did not bypass capacity/window", err)
		}
		assertBlocking := func(want bool) {
			t.Helper()
			s.call(func(st *state) {
				j := st.jobs["shared"]
				if j == nil || j.need.Blocking != want || j.retiring || j.need.ReadyBy != time.Now().Add(time.Hour) {
					t.Error("read cleanup lost a shared execution", want)
				}
			})
		}
		assertBlocking(true)
		one()
		one()
		assertBlocking(true)
		two()
		assertBlocking(false)
		if len(r.Requested()) != 0 {
			t.Fatal("ended reads retained metadata")
		}
		// Removing urgency keeps the original clock and the same execution.
		s.call(func(st *state) {
			if st.jobs["shared"].need.ReadyBy != time.Now().Add(time.Hour) || st.active != 2 {
				t.Error("read urgency contaminated ordinary usage or active accounting")
			}
		})
		ordinary.Close()
		if !errors.Is(task.Err(), context.Canceled) {
			t.Fatal("last contribution did not end execution")
		}
	})
}

func TestReadOnlyTaskSurvivesUsageWithdrawalAndStopsWithLastRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1})
		defer s.Close()
		r := s.NewReadRequests(func(int64) string { return "block" }, nil)
		end := r.Wait(context.Background(), 0)
		task, ordinary, err := s.Schedule("block", 1, func(ctx context.Context, _ *Progress) Result {
			<-ctx.Done()
			return Result{Err: ctx.Err()}
		}, need(time.Minute, time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		ordinary.Close()
		s.call(func(st *state) {
			if j := st.jobs["block"]; j == nil || j.retiring || !j.need.Blocking || len(j.needs) != 0 {
				t.Error("usage withdrawal canceled an independent read")
			}
		})
		end()
		if !errors.Is(task.Err(), context.Canceled) {
			t.Fatal("read-only task survived its last reader")
		}
		// Session close removes waits without a task and rejects old readers.
		r.Wait(context.Background(), 3)
		r.Close()
		r.Wait(context.Background(), 4)()
		if len(r.Requested()) != 0 {
			t.Fatal("closed session acquired a new read")
		}
		s.call(func(st *state) {
			if len(st.reads) != 0 {
				t.Error("session close leaked wait registry")
			}
		})
	})
}

func TestReadWaitDuringRetirementUsesFreshTaskAfterCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1, MaxTasks: 1})
		defer s.Close()
		started, cleanup := make(chan struct{}), make(chan struct{})
		old, demand, err := s.Schedule("block", 1, func(ctx context.Context, _ *Progress) Result {
			close(started)
			<-ctx.Done()
			<-cleanup
			return Result{Err: ctx.Err()}
		}, need(0, time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		<-started
		demand.Close()
		r := s.NewReadRequests(func(int64) string { return "block" }, nil)
		defer r.Close()
		end := r.Wait(context.Background(), 0)
		defer end()
		if demand.Update(need(0, time.Hour)) {
			t.Fatal("read revived a retired ordinary demand")
		}
		if _, _, err := s.Schedule("block", 1, nil, Need{}); !errors.Is(err, ErrCapacity) {
			t.Fatal("read overlapped old response cleanup", err)
		}
		close(cleanup)
		<-old.Done()
		next, ordinary, err := s.Schedule("block", 1, func(context.Context, *Progress) Result { return Result{} }, Need{})
		if err != nil || next == old || ordinary != nil {
			t.Fatal("pending read failed to acquire fresh work without a usage lease", err)
		}
		if err := next.Err(); err != nil {
			t.Fatal(err)
		}
		end()
		if len(r.Requested()) != 0 {
			t.Fatal("completed read survived cleanup")
		}
	})
}

func TestReadWaitKeepsSourceDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var events []Event
		s := New(Config{SoftLimit: 1, GrowInterval: time.Hour, Observe: func(e Event) { events = append(events, e) }})
		defer s.Close()
		started := make(chan string, 2)
		run := func(key string) Run {
			return func(ctx context.Context, _ *Progress) Result {
				started <- key
				<-ctx.Done()
				return Result{Err: ctx.Err()}
			}
		}
		s.Schedule("held", 1, run("held"), need(0, time.Hour))
		<-started
		base := time.Now()
		task, _, err := s.Schedule("block", 1, run("block"), need(time.Minute, time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		defer waitForKey(t, s, "block")()
		if key := <-started; key != "block" || time.Since(base) != 5*time.Second {
			t.Fatal("actual read did not bypass the occupied ordinary slot", key)
		}
		if needBy := s.TaskNeedBy("block"); !needBy.Equal(base.Add(time.Minute)) {
			t.Error("actual read changed the source need-by", needBy.Sub(base))
		}
		if view := s.Observation().Tasks["block"]; !view.WaitSince.Equal(base.Add(5 * time.Second)) {
			t.Error("observation lost the actual read wait", view)
		}
		s.call(func(*state) {
			seen := false
			for _, e := range events {
				if e.Key == "block" && e.Kind == "started" {
					seen = true
					if !e.WaitSince.Equal(base.Add(5*time.Second)) || !e.ReadyBy.Equal(base.Add(time.Minute)) || !e.Blocking || e.Overdue {
						t.Error("event conflated expected use and actual wait", e)
					}
				}
			}
			if !seen {
				t.Error("missing blocking start event")
			}
		})
		time.Sleep(30 * time.Second)
		synctest.Wait()
		select {
		case <-task.Done():
			t.Fatal("actual wait imposed an early 30-second deadline", task.Err())
		default:
		}
		time.Sleep(55 * time.Second)
		select {
		case <-task.Done():
			t.Fatal("source time interrupted a qualified read")
		default:
		}
	})
}

func TestPendingReadDoesNotCreateNeedByDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1})
		defer s.Close()
		r := s.NewReadRequests(func(int64) string { return "block" }, nil)
		defer r.Close()
		end := r.Wait(context.Background(), 0)
		time.Sleep(30 * time.Second)
		task, ordinary, err := s.Schedule("block", 1, func(ctx context.Context, _ *Progress) Result {
			<-ctx.Done()
			return Result{Err: ctx.Err()}
		}, Need{})
		if err != nil || ordinary != nil {
			t.Fatal("read-only registration invented an expired source", err)
		}
		time.Sleep(30 * time.Second)
		if deadline := s.TaskNeedBy("block"); !deadline.IsZero() {
			t.Fatal("read-only work acquired a finite need-by", deadline)
		}
		end()
		if err := task.Err(); !errors.Is(err, context.Canceled) {
			t.Fatal("last actual read did not cancel read-only work", err)
		}
	})
}

func TestFirstDispatchConsumesCurrentWaitAndIgnoresCanceledReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1})
		defer s.Close()
		deadline := time.Now().Add(time.Minute)
		start := make(chan *Progress, 1)
		_, demand, err := s.Schedule("block", 1, func(ctx context.Context, p *Progress) Result {
			start <- p
			<-ctx.Done()
			return Result{Err: ctx.Err()}
		}, Need{ReadyBy: deadline, LeaseUntil: deadline.Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		defer demand.Close()
		p := <-start
		reads := s.NewReadRequests(func(int64) string { return "block" }, nil)
		defer reads.Close()
		attach := func() (time.Time, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			at := time.Now()
			reads.Wait(ctx, 0) // Leave registered until reads.Close, after both cancellations.
			return at, cancel
		}
		check := func(want time.Time) {
			t.Helper()
			if got := s.FirstDispatchNeedBy("block"); !got.Equal(want) {
				t.Fatalf("first dispatch need-by %v, want %v", got, want)
			}
			if !s.TaskNeedBy("block").Equal(deadline) {
				t.Fatal("a waiting reader changed the source deadline")
			}
			if since, _ := p.BlockingPromotion(); !since.IsZero() {
				t.Fatalf("first dispatch left the same promotion pending: %v", since)
			}
		}
		first, cancelFirst := attach()
		time.Sleep(time.Millisecond)
		second, cancelSecond := attach()
		check(first)
		cancelFirst()
		check(second)
		cancelSecond()
		check(deadline)
		time.Sleep(time.Millisecond)
		third, cancelThird := attach()
		defer cancelThird()
		if since, _ := p.BlockingPromotion(); !since.Equal(third) {
			t.Fatalf("new reader after first dispatch reported promotion %v, want %v", since, third)
		}
	})
}

func TestReadRegistersBeforeOrdinaryWorkFillsTaskCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1, MaxTasks: 1})
		defer s.Close()
		r := s.NewReadRequests(func(block int64) string { return fmt.Sprint(block) }, nil)
		defer r.Close()
		defer r.Wait(context.Background(), 1)()
		blocks := []int64{0, 1}
		r.OrderRegistration(blocks)
		started := make(chan int64, 2)
		for _, block := range blocks {
			_, _, err := s.Schedule(r.Key(block), 1, func(ctx context.Context, _ *Progress) Result {
				started <- block
				<-ctx.Done()
				return Result{Err: ctx.Err()}
			}, need(0, time.Hour))
			if block == 1 && err != nil || block == 0 && !errors.Is(err, ErrCapacity) {
				t.Fatal("ordinary registration took the waiting read's task slot", block, err)
			}
		}
		if block := <-started; block != 1 {
			t.Fatal("ordinary execution blocked required read registration", block)
		}
	})
}
