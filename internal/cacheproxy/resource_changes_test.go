package cacheproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/blocksched"
	"still-wanna-dance/internal/testlog"
)

func futureGET(t *testing.T, s *Server, key string, blocks int64) (*downloadSession, *downloadDemand) {
	t.Helper()
	v := video{key: key, size: blocks * rangeBlockSize}
	clock := &playbackClock{at: time.Now().Add(time.Hour), limit: v.size, media: estimateMediaTiming(v.size, 0)}
	ctx := context.WithValue(context.Background(), playbackClockKey{}, clock)
	ctx = context.WithValue(ctx, httpGETKey{}, true)
	d, release := addTestDemand(t, s, ctx, v, true)
	t.Cleanup(release)
	return testResourceSession(t, s, v), d
}

func TestConsumptionOnlyNotifiesItsResource(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprint("shared=", shared), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
				a, d := futureGET(t, s, "a", 2)
				b, _ := futureGET(t, s, "b", 4)
				if shared {
					futureGET(t, s, "a", 2)
				}
				_, changedA, _ := a.plan(time.Now())
				before, changedB, _ := b.plan(time.Now())
				capacity := s.DemandCapacityChanged()
				g := &getConsumption{s: s, demand: d, size: a.v.size}
				g.start(http.StatusOK, nil)
				time.Sleep(time.Millisecond)
				g.accept(rangeBlockSize)
				assertNotification(t, changedA, true)
				assertNotification(t, changedB, false)
				assertNotification(t, capacity, !shared)
				after, _, _ := b.plan(time.Now())
				for block, use := range before {
					if after[block] != use {
						t.Errorf("unrelated resource block %d changed after consumption", block)
					}
				}
			})
		})
	}
}

func assertNotification(t *testing.T, changed <-chan struct{}, want bool) {
	t.Helper()
	notified := false
	select {
	case <-changed:
		notified = true
	default:
	}
	if notified != want {
		t.Errorf("notification=%v, want %v", notified, want)
	}
}

func demandPublicationLog(count *atomic.Int32) *slog.Logger {
	return slog.New(flightEventHandler{
		Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}),
		handle: func(r slog.Record) {
			if testlog.EventName(r) == "block_demand" {
				count.Add(1)
			}
		},
	})
}

func TestWaitingQueueNeedsOnlySourceEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		if err := s.UpdatePrefetchQueue([]int64{1, 2, 3, 4}, false); err != nil {
			t.Fatal(err)
		}
		v := video{key: "queued", size: s.cfg.BlockSize, songID: "4"}
		_, release := addTestDemand(t, s, s.queueDemandContext(context.Background(), "4"), v, false)
		release() // The queue member owns the need after preparation returns.
		w := testResourceSession(t, s, v)
		now := time.Now()
		plan, changed, active := w.plan(now)
		recheck, retry, err := w.reconcile(plan, now, changed, active)
		if err != nil || retry || !active || !recheck.IsZero() || w.jobs[0] == nil {
			t.Fatal("stable queue should wait for a change", recheck, retry, active, err)
		}
		job := w.jobs[0]
		if !job.published.WindowClosed || !job.published.LeaseUntil.IsZero() {
			t.Fatal("unexpected waiting demand", job.published)
		}
		timer := time.NewTimer(time.Hour)
		defer timer.Stop()
		woke := make(chan struct{})
		go func() {
			w.waitForChanges(timer, changed, recheck)
			close(woke)
		}()
		synctest.Wait()
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		assertNotification(t, woke, false)
		assertNotification(t, job.task.Done(), false)

		if err := s.UpdatePrefetchQueue(nil, true); err != nil {
			t.Fatal(err)
		}
		<-woke
		reconcileSession(t, w)
		if err := job.task.Err(); !errors.Is(err, context.Canceled) {
			t.Fatal("queue withdrawal did not release the waiting block", err)
		}
	})
}

func TestSessionAppliesSourceChangesAndRecoversLostHandles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		w, _ := futureGET(t, s, "content", 4)
		reconcileSession(t, w)
		now := time.Now()
		plan, changed, active := w.plan(now)
		// One task survives the loss of its ordinary handle. Another has
		// already retired when the new source clock is published.
		shared := w.jobs[0].task
		hold := shared.Add(blocksched.Need{ReadyBy: now.Add(2 * time.Hour)})
		w.jobs[0].merged.Close()
		w.jobs[1].task.Close()
		for block := range plan {
			use := plan[block]
			use.need.Rolling = blocksched.RollingDeadline{Base: now, Offset: use.need.ReadyBy.Sub(now)}
			use.need.ReadyBy = time.Time{}
			plan[block] = use
		}
		delete(plan, 3)
		if _, _, err := w.reconcile(plan, now, changed, active); err != nil {
			t.Fatal(err)
		}
		hold.Close()
		if w.capacity == nil || w.jobs[1].merged != nil {
			t.Fatal("retired task accepted a late update")
		}
		if err := w.jobs[3].task.Err(); err != context.Canceled {
			t.Fatal("withdrawal did not end the task", err)
		}
		time.Sleep(time.Second)
		for _, block := range []int64{0, 2} {
			if got := s.scheduler.TaskNeedBy(w.reads.Key(block)); got != plan[block].need.ReadyAt(time.Now()) {
				t.Fatal("source clock update was lost", block, got)
			}
		}
	})
}

func TestElapsedHandoffUpdateWithdrawsOpenEndedDemand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		w, _ := futureGET(t, s, "content", 1)
		reconcileSession(t, w)
		task := w.jobs[0].task
		at := time.Now()
		plan, changed, active := w.plan(at)
		use := plan[0]
		use.need.WindowClosed = true
		use.need.LeaseUntil = at.Add(handoffGrace)
		use.nextExpiry = use.need.LeaseUntil
		plan[0] = use

		// The coordinator captured the handoff before its cutoff, but the
		// scheduler processes the update after the entire handoff has elapsed.
		time.Sleep(handoffGrace)
		if _, _, err := w.reconcile(plan, at, changed, active); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		assertNotification(t, task.Done(), true)
	})
}

func TestResourceSnapshotRejectsOnlyRelevantChanges(t *testing.T) {
	s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
	a := testResourceSession(t, s, video{key: "a", size: rangeBlockSize})
	b := testResourceSession(t, s, video{key: "b", size: rangeBlockSize})
	_, changedA, _ := a.plan(time.Now())
	_, changedB, _ := b.plan(time.Now())
	futureGET(t, s, "b", 1)
	if !s.preemptFlight(a.f, changedA) || s.preemptFlight(b.f, changedB) {
		t.Fatal("retirement ignored a new source or depended on an unrelated resource")
	}
	_, changedA, _ = a.plan(time.Now())
	_, changedB, _ = b.plan(time.Now())
	capacity := s.DemandCapacityChanged()
	s.notifyResourceAvailability("b")
	assertNotification(t, changedA, false)
	assertNotification(t, changedB, true)
	assertNotification(t, capacity, false)
}

func TestPreparationObservesSharingAndReleasesSubscription(t *testing.T) {
	for _, cancelWaiting := range []bool{false, true} {
		t.Run(fmt.Sprint("cancel=", cancelWaiting), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
				s.ctx = context.Background()
				_, release := addTestDemand(t, s, context.Background(), video{key: "full", size: backgroundUseBlocks * rangeBlockSize}, false)
				defer release()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				result := make(chan error, 1)
				v := video{key: "pending", size: rangeBlockSize}
				go func() {
					_, closeSource, err := s.addPreparation(ctx, v)
					if closeSource != nil {
						closeSource()
					}
					result <- err
				}()
				synctest.Wait()
				select {
				case err := <-result:
					t.Fatal("preparation did not wait", err)
				default:
				}
				capacity := s.DemandCapacityChanged()
				if cancelWaiting {
					cancel()
				} else {
					// A GET can use reserved headroom. Sharing its block must
					// admit the pending preparation without any capacity release.
					_, closeGET := addTestDemand(t, s, context.Background(), v, true)
					defer closeGET()
				}
				err := <-result
				if cancelWaiting && !errors.Is(err, context.Canceled) || !cancelWaiting && err != nil {
					t.Fatal("wrong preparation outcome", err)
				}
				assertNotification(t, capacity, false)
				s.mu.Lock()
				defer s.mu.Unlock()
				if len(s.resourceChanges) != 0 {
					t.Fatal("completed/canceled preparation retained an unused subscription")
				}
			})
		})
	}
}

func TestFormalClockChangeNotifiesDependentQueueResources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		if err := s.UpdatePrefetchQueue([]int64{1, 2}, false); err != nil {
			t.Fatal(err)
		}
		registerQueueResource(t, s, "1", "queue-a")
		registerQueueResource(t, s, "2", "queue-b")
		var sessions []*downloadSession
		var changes []<-chan struct{}
		for _, key := range []string{"queue-a", "queue-b", "unrelated"} {
			w := testResourceSession(t, s, video{key: key, size: 20 * rangeBlockSize})
			_, changed, _ := w.plan(time.Now())
			sessions = append(sessions, w)
			changes = append(changes, changed)
		}
		end := time.Now().Add(time.Hour)
		setFormalPlaybackEnd(t, s, end)
		for i, changed := range changes {
			assertNotification(t, changed, i < 2)
		}
		plan, _, _ := sessions[0].plan(time.Now())
		start := end.Add(queueSongGap)
		if plan[0].need.ReadyAt(time.Now()) != start || protectionFor(s, "queue-a", 0).start != start.Add(-s.cfg.prepareAhead()) {
			t.Fatal("queue download and protection failed to follow formal clock")
		}
		_, changed, _ := sessions[1].plan(time.Now())
		s.mu.Lock()
		s.clearFormalLocked(time.Now())
		s.mu.Unlock()
		assertNotification(t, changed, true)
		plan, _, _ = sessions[0].plan(time.Now())
		if plan[0].need.ReadyAt(time.Now()) != time.Now() || !protectionFor(s, "queue-a", 0).active(time.Now()) {
			t.Fatal("queue download and protection did not advance on stop")
		}
	})
}

func TestQueueResourceReplacementNotifiesBothIdentities(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		if err := s.UpdatePrefetchQueue([]int64{1}, false); err != nil {
			t.Fatal(err)
		}
		registerQueueResource(t, s, "1", "old")
		old := testResourceSession(t, s, video{key: "old", size: 20 * rangeBlockSize})
		next := testResourceSession(t, s, video{key: "new", size: 20 * rangeBlockSize})
		_, oldChanged, _ := old.plan(time.Now())
		_, newChanged, _ := next.plan(time.Now())
		registerQueueResource(t, s, "1", "new")
		assertNotification(t, oldChanged, true)
		assertNotification(t, newChanged, true)
		plan, _, _ := old.plan(time.Now())
		if len(plan) != 0 || !protectionFor(s, "old", 0).start.IsZero() {
			t.Fatal("replaced queue content retained active usage/protection")
		}
		plan, _, _ = next.plan(time.Now())
		if len(plan) != 20 || protectionFor(s, "new", 0).start.IsZero() {
			t.Fatal("replacement content lost usage/protection")
		}
	})
}

func TestScheduledDemandIgnoresUnchangedResourceEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSessionServer(t, blocksched.Config{SoftLimit: 1})
		w, _ := futureGET(t, s, "content", 2)
		var publications atomic.Int32
		log := demandPublicationLog(&publications)
		f := &flight{discard: true, log: log, streaming: make(chan struct{}),
			progress: &downloadProgress{log: log},
			ranges:   &localResource{blockSize: s.cfg.BlockSize, video: w.v, done: make(map[int64]bool)}}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- s.publishScheduled(ctx, "", w.v, f) }()
		synctest.Wait()
		for range 3 {
			time.Sleep(time.Minute)
			s.notifyResourceAvailability(w.v.key)
			synctest.Wait()
			if got := publications.Load(); got != 2 {
				t.Fatalf("expected only the two initial block publications, got %d", got)
			}
		}
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal("coordinator failed to stop on cancellation", err)
		}
	})
}
