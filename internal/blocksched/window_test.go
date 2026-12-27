package blocksched

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestClosedWindowNeedsSourceUpdateAndKeepsRunningLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1, PrepareAhead: 120 * time.Second})
		defer s.Close()
		base := time.Now()
		started := make(chan time.Time, 1)
		closed := Need{ReadyBy: base.Add(125 * time.Second), LeaseUntil: base.Add(time.Hour), WindowClosed: true}
		task, _, err := s.Schedule("shared", 1, func(ctx context.Context, _ *Progress) Result {
			started <- time.Now()
			<-ctx.Done()
			return Result{Err: context.Cause(ctx)}
		}, closed)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if len(started) != 0 {
			t.Fatal("closed window admitted by wall time")
		}
		// An independent source retains its own entry time, even though the
		// closed contribution has an earlier ReadyBy.
		open := task.Add(Need{ReadyBy: base.Add(145 * time.Second), LeaseUntil: base.Add(time.Hour)})
		if at := <-started; at != base.Add(25*time.Second) {
			t.Fatal("closed contribution altered independent admission", at.Sub(base))
		}
		open.Close()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		select {
		case <-task.Done():
			t.Fatal("closing admission canceled an existing execution", task.Err())
		default:
		}
		if err := task.Err(); err != context.Canceled || time.Now() != closed.LeaseUntil {
			t.Fatal("closed window lost its lease expiry", err, time.Now())
		}
	})
}

func TestSettingCutoffDoesNotRequeueClosedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queued := 0
		s := New(Config{Observe: func(e Event) {
			if e.Kind == "queued" {
				queued++
			}
		}})
		defer s.Close()
		n := Need{ReadyBy: time.Now().Add(time.Minute), WindowClosed: true}
		task, d, err := s.Schedule("closed", 1, nil, n)
		if err != nil {
			t.Fatal(err)
		}
		n.LeaseUntil = time.Now().Add(2 * time.Second)
		if !d.Update(n) {
			t.Fatal("live demand rejected a fixed cutoff")
		}
		if err := task.Err(); err != context.Canceled || time.Now() != n.LeaseUntil {
			t.Fatal("task did not expire at the fixed cutoff", err, time.Now())
		}
		if queued != 1 {
			t.Fatalf("queued %d times for one closed window", queued)
		}
	})
}

func TestClosedWindowAllowsIndependentUntimedUseAndReads(t *testing.T) {
	for _, read := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s := New(Config{SoftLimit: 1})
			defer s.Close()
			started := make(chan struct{}, 1)
			task, _, err := s.Schedule("shared", 1, func(context.Context, *Progress) Result {
				started <- struct{}{}
				return Result{}
			}, Need{ReadyBy: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(time.Hour), WindowClosed: true})
			if err != nil {
				t.Fatal(err)
			}
			if read {
				waitForKey(t, s, "shared")
			} else {
				task.Add(Need{LeaseUntil: time.Now().Add(time.Hour)})
			}
			<-started
			if err := task.Err(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWindowBoundaryAndDeadlineDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ready   time.Duration
		wait    time.Duration
		overdue bool
	}{
		{"outside", 510 * time.Second, 10 * time.Second, false},
		{"window_equality", 500 * time.Second, 0, false},
		{"deadline_equality", 0, 0, false},
		{"past_deadline", -time.Second, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var events []Event
				s := New(Config{SoftLimit: 16, GrowInterval: time.Second, Observe: func(e Event) { events = append(events, e) }})
				defer s.Close()
				started := make(chan time.Time, 1)
				now := time.Now()
				_, _, _ = s.Schedule("one", standardBlockSize, func(ctx context.Context, _ *Progress) Result {
					started <- time.Now()
					<-ctx.Done()
					return Result{}
				}, Need{ReadyBy: now.Add(tc.ready), LeaseUntil: now.Add(time.Hour)})

				synctest.Wait()
				if tc.wait > 0 {
					if len(started) != 0 {
						t.Fatal("started outside window")
					}
					s.call(func(st *state) {
						if got := st.nextControlEvent(now); !got.Equal(now.Add(tc.wait)) {
							t.Error("incorrect window timer", got.Sub(now))
						}
					})
				}
				if at := <-started; at.Sub(now) != tc.wait {
					t.Fatal("boundary start", at.Sub(now))
				}
				synctest.Wait()
				s.call(func(st *state) {
					if st.control.open != 1 || !st.nextControlEvent(time.Now()).IsZero() {
						t.Error("running task requested a spurious control event")
					}
				})
				for _, e := range events {
					if e.Kind == "started" && e.Overdue != tc.overdue {
						t.Fatalf("incorrect deadline diagnosis: %+v", e)
					}
				}
			})
		})
	}
}

func TestWindowBacklogDrivesGrowthAndIdleResetsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 4, GrowInterval: time.Second})
		defer s.Close()
		started := make(chan string, 8)
		release := make(chan struct{})
		var demands []*Demand
		for _, key := range []string{"a", "b", "c", "d"} {
			_, demand, _ := s.Schedule(key, standardBlockSize, func(ctx context.Context, _ *Progress) Result {
				started <- key
				select {
				case <-release:
				case <-ctx.Done():
				}
				return Result{}
			}, need(time.Second, time.Hour))
			demands = append(demands, demand)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(started) != 2 {
			t.Fatal("initial ramp", len(started))
		}
		for _, d := range demands {
			d.Update(need(15*time.Minute, time.Hour))
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if len(started) != 2 {
			t.Fatal("growth continued without eligible backlog")
		}
		s.call(func(st *state) {
			if st.control.open != 2 || !st.control.nextGrow.IsZero() {
				t.Error("growth timer retained without window backlog")
			}
		})
		// Moving waiting work back into the window starts a fresh growth delay.
		for _, d := range demands[2:] {
			d.Update(need(time.Second, time.Hour))
		}
		time.Sleep(time.Second - time.Nanosecond)
		synctest.Wait()
		if len(started) != 2 {
			t.Fatal("accumulated growth credit")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(started) != 3 {
			t.Fatal("window backlog failed to grow")
		}
		for _, d := range demands {
			d.Update(need(15*time.Minute, time.Hour))
		}
		close(release)
		synctest.Wait()
		s.call(func(st *state) {
			if st.active != 0 || st.control.open != 1 || st.ready.Len() != 1 {
				t.Error("future queue prevented idle shrink")
			}
		})
	})
}

func TestSoftLimitWaitHasNoPastWindowWakeup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1, GrowInterval: time.Second})
		defer s.Close()
		for _, key := range []string{"running", "waiting"} {
			_, _, _ = s.Schedule(key, standardBlockSize, func(ctx context.Context, _ *Progress) Result { <-ctx.Done(); return Result{} }, need(-time.Second, time.Hour))

		}
		synctest.Wait()
		s.call(func(st *state) {
			if st.active != 1 || st.ready.Len() != 1 || !st.nextControlEvent(time.Now()).IsZero() {
				t.Error("full quota installed an already elapsed timer")
			}
		})
		time.Sleep(10 * time.Second)
		synctest.Wait()
	})
}

func TestCompletedSlowSampleDoesNotMoveWindowOrReorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SampleBytes: standardBlockSize, SoftLimit: 1})
		defer s.Close()
		started := make(chan string, 4)
		now := time.Now()
		probe, _, _ := s.Schedule("probe", standardBlockSize, func(_ context.Context, p *Progress) Result {
			time.Sleep(5 * time.Second)
			p.Ready()
			return Result{}
		}, need(0, time.Hour))

		for _, key := range []string{"later", "earlier"} {
			ready := now.Add(510 * time.Second)
			if key == "earlier" {
				ready = now.Add(509 * time.Second)
			}
			_, _, _ = s.Schedule(key, standardBlockSize, func(context.Context, *Progress) Result { started <- key; return Result{} }, Need{ReadyBy: ready, LeaseUntil: now.Add(time.Hour)})

		}
		<-probe.Done()
		if got := <-started; got != "earlier" || time.Since(now) != 9*time.Second {
			t.Fatal("sample moved earliest window", got, time.Since(now))
		}
		if got := <-started; got != "later" || time.Since(now) != 10*time.Second {
			t.Fatal("sample changed deadline order", got)
		}
	})
}

func TestUntimedWorkUsesSpareCapacityAndDeadlineUpdatesMoveHeaps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 1})
		defer s.Close()
		started := make(chan string, 8)
		gate := make(chan struct{})
		submit := func(key string, ready time.Duration) *Demand {
			_, demand, _ := s.Schedule(key, 1, func(ctx context.Context, _ *Progress) Result {
				started <- key
				select {
				case <-gate:
				case <-ctx.Done():
				}
				return Result{}
			}, need(ready, time.Hour))
			return demand
		}
		submit("future", time.Hour/2)
		submit("background", 0)
		if got := <-started; got != "background" {
			t.Fatal("future head blocked untimed work", got)
		}
		changed := submit("changed", 0)
		changed.Update(need(time.Second, time.Hour))
		changed.Update(need(0, time.Hour))
		changed.Update(need(time.Second, time.Hour))
		submit("last", 0)
		gate <- struct{}{}
		if got := <-started; got != "changed" {
			t.Fatal("eligible deadline lost to background", got)
		}
		gate <- struct{}{}
		if got := <-started; got != "last" {
			t.Fatal("untimed replacement missing", got)
		}
		promoted := submit("promoted", 0)
		waitForKey(t, s, "promoted")
		promoted.Update(need(0, time.Hour))
		if got := <-started; got != "promoted" {
			t.Fatal("untimed promotion did not bypass capacity", got)
		}
	})
}

func TestDeadlineUpdatesRearmWindowWithoutTouchingRunningWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 2, GrowInterval: time.Second, PrepareAhead: time.Second})
		defer s.Close()
		started := make(chan string, 2)
		run := func(key string) Run {
			return func(ctx context.Context, _ *Progress) Result {
				started <- key
				<-ctx.Done()
				return Result{}
			}
		}
		_, a, _ := s.Schedule("first", standardBlockSize, run("first"), need(10*time.Second, time.Hour))
		_, _, _ = s.Schedule("second", standardBlockSize, run("second"), need(20*time.Second, time.Hour))

		a.Update(need(30*time.Second, time.Hour))
		synctest.Wait()
		s.call(func(st *state) {
			if time.Until(st.nextControlEvent(time.Now())) != 19*time.Second {
				t.Error("deadline change did not move the timed heap head")
			}
		})
		if got := <-started; got != "second" {
			t.Fatal("obsolete window fired", got)
		}
		// The running block's overdue deadline must not trigger capacity growth.
		time.Sleep(5 * time.Second)
		synctest.Wait()
		s.call(func(st *state) {
			if st.control.open != 1 || !st.control.nextGrow.IsZero() {
				t.Error("running work requested another slot")
			}
		})
		a.Update(need(time.Second, time.Hour))
		now := time.Now()
		if got := <-started; got != "first" || time.Since(now) != time.Second {
			t.Fatal("earlier deadline failed to enter paced admission", got)
		}
	})
}

func TestLargePrepareAheadStillRampsAndCapsOrdinaryWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{SoftLimit: 4, GrowInterval: 250 * time.Millisecond, PrepareAhead: 500 * time.Second})
		defer s.Close()
		started := make(chan time.Time, 16)
		run := func(ctx context.Context, _ *Progress) Result { started <- time.Now(); <-ctx.Done(); return Result{} }
		now := time.Now()
		for i := range 10 {
			key := string(rune('a' + i))
			_, _, _ = s.Schedule(key, standardBlockSize, run, need(450*time.Second, time.Hour))

		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(started) != 4 {
			t.Fatal("large M bypassed soft limit", len(started))
		}
		for i := range 4 {
			if at := <-started; at.Sub(now) != time.Duration(i)*250*time.Millisecond {
				t.Fatal("large M bypassed ramp", at.Sub(now))
			}
		}
		waitForKey(t, s, "blocking")
		_, _, _ = s.Schedule("blocking", standardBlockSize, run, need(900*time.Second, time.Hour))

		if at := <-started; at != time.Now() {
			t.Fatal("Blocking waited for window or quota")
		}
		synctest.Wait()
		s.call(func(st *state) {
			if st.active != 5 || st.control.open != 4 || !st.nextControlEvent(time.Now()).IsZero() {
				t.Error("large window altered active accounting or left a past-time wakeup")
			}
		})
	})
}
