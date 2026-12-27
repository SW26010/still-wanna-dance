package cacheproxy

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/blocksched"
)

func assertUsageWithdrawn(t *testing.T, j *scheduledBlock, nextCheck time.Time) {
	t.Helper()
	if j.merged != nil || !nextCheck.IsZero() {
		t.Fatal("withdrawn source kept a demand or scheduled another check", nextCheck)
	}
	synctest.Wait()
	select {
	case <-j.task.Done():
		if !errors.Is(j.task.Err(), context.Canceled) {
			t.Fatal("last contribution ended with an unexpected result", j.task.Err())
		}
	default:
		t.Fatal("task survived without ordinary usage or local reads")
	}
}

func demandLifecycleSession(t *testing.T) (*downloadSession, *Server) {
	t.Helper()
	w, s := testSession(t)
	w.v.size = rangeBlockSize
	task, registered, err := s.scheduler.Schedule("queue", rangeBlockSize, func(ctx context.Context, _ *blocksched.Progress) blocksched.Result {
		<-ctx.Done()
		return blocksched.Result{Err: context.Canceled}
	}, blocksched.Need{ReadyBy: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	w.jobs[0] = &scheduledBlock{task: task, merged: registered}
	return w, s
}

func registerQueueResource(t *testing.T, s *Server, song, key string) {
	t.Helper()
	_, release := addTestDemand(t, s, s.queueDemandContext(context.Background(), song), video{key: key, songID: song, size: 20 * rangeBlockSize}, false)
	t.Cleanup(release)
}

func reconcileSession(t *testing.T, w *downloadSession) time.Time {
	t.Helper()
	for {
		now := time.Now()
		plan, changed, active := w.plan(now)
		nextCheck, retry, err := w.reconcile(plan, now, changed, active)
		if err != nil {
			t.Fatal(err)
		}
		if !retry {
			return nextCheck
		}
	}
}

func TestQueueReorderUsesOneTimeBase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := demandLifecycleSession(t)
		end := time.Now().Add(2 * time.Minute)
		base := end.Add(queueSongGap)
		setFormalPlaybackEnd(t, s, end)
		s.UpdatePrefetchQueue([]int64{1, 2, 3}, false)
		registerQueueResource(t, s, "2", w.v.key)
		registerQueueResource(t, s, "3", w.v.key)
		reconcileSession(t, w)
		original := w.jobs[0].merged
		time.Sleep(75 * time.Second)
		s.UpdatePrefetchQueue([]int64{2, 1, 3}, false)
		reconcileSession(t, w)
		j := w.jobs[0]
		if j.merged != original {
			t.Fatal("unchanged membership lost its handle while waiting")
		}
		if got := j.published.ReadyAt(time.Now()); got != base {
			t.Fatalf("new head lost priority: earliest=%v want=%v", got, base)
		}
		s.mu.Lock()
		raw, _ := testSourcePlan(s, w.v.key, time.Now())
		s.mu.Unlock()
		for source, p := range raw[0] {
			if source.id == s.prefetchSources["3"] && p.need.ReadyAt(time.Now()) != base.Add(2*(typicalDuration+queueSongGap)) {
				t.Fatal("unchanged third position retained previous epoch", p.need.Rolling)
			}
		}
		ready := j.published.Rolling
		time.Sleep(5 * time.Second)
		s.UpdatePrefetchQueue([]int64{2, 1, 3}, false)
		reconcileSession(t, w)
		if j.published.Rolling != ready {
			t.Fatal("identical queue snapshot slid the deadline")
		}
	})
}

func TestCoalescedQueueChangesPreserveWithdrawalSource(t *testing.T) {
	for _, tc := range []struct {
		name           string
		before, middle []int64
		delay          time.Duration
		handoff        bool
	}{
		{"promoted_then_removed", []int64{1, 2}, []int64{2, 1}, time.Second, true},
		{"demoted_then_removed", []int64{2, 1}, []int64{1, 2}, time.Second, false},
		{"expires_at_observation", []int64{1, 2}, []int64{2, 1}, 2 * time.Second, false},
		{"expired_before_observation", []int64{1, 2}, []int64{2, 1}, 3 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, s := demandLifecycleSession(t)
				s.UpdatePrefetchQueue(tc.before, false)
				registerQueueResource(t, s, "2", w.v.key)
				reconcileSession(t, w)
				time.Sleep(time.Second)
				s.UpdatePrefetchQueue(tc.middle, false)
				source := s.prefetchSources["2"]
				time.Sleep(time.Second)
				s.UpdatePrefetchQueue([]int64{1}, false)
				removedAt := time.Now()
				time.Sleep(tc.delay) // No coordinator observation of the intermediate state.
				nextCheck := reconcileSession(t, w)
				j := w.jobs[0]
				if tc.handoff {
					until := removedAt.Add(handoffGrace)
					if j.retiring || !nextCheck.Equal(until) || !j.published.LeaseUntil.Equal(until) {
						t.Fatalf("missing/freshened handoff: retiring=%v next=%v expiry=%v want=%v", j.retiring, nextCheck, j.published.LeaseUntil, until)
					}
					// Preserve the removed head's actual deadline, even if past.
					if !j.published.WindowClosed || !j.published.ReadyBy.Equal(source.readyBy(0, rangeBlockSize)) {
						t.Fatal("handoff used the stale ordinary-queue deadline", j.published.ReadyBy)
					}
					if nextCheck = reconcileSession(t, w); !nextCheck.Equal(until) || !j.published.LeaseUntil.Equal(until) {
						t.Fatal("withdrawal was replayed or renewed")
					}
				} else {
					assertUsageWithdrawn(t, j, nextCheck)
				}
			})
		})
	}
}
