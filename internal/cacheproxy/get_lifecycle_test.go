package cacheproxy

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestGETWithdrawalTimeSurvivesDelayedReconciliation(t *testing.T) {
	for _, exit := range []string{"cancel", "close"} {
		for _, delay := range []time.Duration{time.Second, 3 * time.Second} {
			t.Run(exit+"/"+delay.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w, s := demandLifecycleSession(t)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					_, release := addTestDemand(t, s, ctx, w.v, true)
					defer release()
					reconcileSession(t, w)
					ready := w.jobs[0].published.ReadyBy
					time.Sleep(time.Second)
					removedAt := time.Now()
					if exit == "cancel" {
						cancel()
					} else {
						release()
					}
					synctest.Wait()
					// The source exits now, but the coordinator handles it later.
					time.Sleep(delay)
					cancel()
					release() // Repeated cleanup must not reset the withdrawal time.
					synctest.Wait()
					nextCheck := reconcileSession(t, w)
					j := w.jobs[0]
					if delay >= handoffGrace {
						assertUsageWithdrawn(t, j, nextCheck)
						return
					}
					until := removedAt.Add(handoffGrace)
					if j.retiring || !nextCheck.Equal(until) || !j.published.LeaseUntil.Equal(until) {
						t.Fatalf("GET handoff slid with processing: retiring=%v next=%v expiry=%v want=%v", j.retiring, nextCheck, j.published.LeaseUntil, until)
					}
					h := j.published
					if !h.WindowClosed || !h.ReadyBy.Equal(ready) {
						t.Fatal("handoff used processing time instead of the original clock", h)
					}
					if nextCheck = reconcileSession(t, w); !nextCheck.Equal(until) || j.published != h {
						t.Fatal("withdrawal replayed or renewed its handoff")
					}
					time.Sleep(time.Until(until))
					nextCheck = reconcileSession(t, w)
					assertUsageWithdrawn(t, j, nextCheck)
				})
			})
		}
	}
}
