package cacheproxy

import (
	"context"
	"errors"
	"testing"
	"time"

	"still-wanna-dance/internal/blocksched"
)

func aggregateUse(plan map[blockSource]plannedNeed, now time.Time) blockUse {
	var result blockUse
	for _, p := range plan {
		result = mergeUse(result, p.use(now, blocksched.DefaultPrepareAhead))
	}
	return result
}

func TestClosedContributionsKeepIndependentClocksAndLeases(t *testing.T) {
	now := time.Now()
	get, queue := blockSource{"get", 1}, blockSource{"queue", 2}
	need := func(ready, lease time.Duration) blocksched.Need {
		return blocksched.Need{ReadyBy: now.Add(ready), LeaseUntil: now.Add(lease)}
	}
	handoff := need(15*time.Second-sourceGrace, 20*time.Second)
	handoff.WindowClosed = true
	sources := map[blockSource]plannedNeed{
		get:                       {need: need(5*time.Second, 10*time.Second)},
		queue:                     {need: need(7*time.Second, 30*time.Second)},
		blockSource{"handoff", 3}: {need: handoff},
	}
	summary := aggregateUse(sources, now)
	n := summary.need
	if !n.ReadyBy.Equal(now.Add(5 * time.Second)) {
		t.Fatal("closed contribution changed an open source clock", n)
	}
	if !n.LeaseUntil.Equal(now.Add(30*time.Second)) || !summary.nextExpiry.Equal(now.Add(10*time.Second)) {
		t.Fatal("winner overwrote another lease", n)
	}
	if summary.protectAt != handoff.ReadyBy.Add(-blocksched.DefaultPrepareAhead) {
		t.Fatal("download urgency filtering removed finite usage protection", summary)
	}
	if sources[blockSource{"handoff", 3}].need.LeaseUntil != now.Add(20*time.Second) {
		t.Fatal("suppression changed handoff expiry")
	}
	// Any independent open source competes without regard to GET identity.
	p := sources[queue]
	p.need.ReadyBy = now.Add(time.Second)
	sources[queue] = p
	if n := aggregateUse(sources, now).need; !n.ReadyBy.Equal(now.Add(time.Second)) {
		t.Fatal("GET suppressed independent queue", n)
	}
	p.need.ReadyBy = now.Add(7 * time.Second)
	sources[queue] = p
	// Expiry works even before the source record has been physically removed.
	if n := aggregateUse(sources, now.Add(11*time.Second)).need; !n.ReadyBy.Equal(now.Add(7 * time.Second)) {
		t.Fatal("closed handoff changed the remaining queue's clock", n)
	}
	if n := aggregateUse(sources, now.Add(21*time.Second)).need; !n.ReadyBy.Equal(now.Add(7 * time.Second)) {
		t.Fatal("handoff renewed itself or removed queue", n)
	}
	delete(sources, get)
	delete(sources, queue)
	summary = aggregateUse(sources, now.Add(11*time.Second))
	if want := now.Add(15 * time.Second); summary.nextExpiry != want {
		t.Fatalf("next recheck = %v, want source deadline %v", summary.nextExpiry, want)
	}
	if n := summary.need; !n.WindowClosed || n.Opportunistic || n.ReadyBy != handoff.ReadyBy || n.LeaseUntil != handoff.LeaseUntil {
		t.Fatal("closed contribution lost its independent clock or gained admission", n)
	}
	sources[blockSource{"batch", 4}] = plannedNeed{need: blocksched.Need{LeaseUntil: now.Add(time.Minute)}}
	if n := aggregateUse(sources, now).need; n.WindowClosed || !n.Opportunistic || !n.ReadyBy.IsZero() {
		t.Fatal("closed contribution poisoned independent untimed work", n)
	}
}

func TestClosedQueueWindowDoesNotOverrideIndependentSources(t *testing.T) {
	now := time.Now()
	for _, source := range []string{"get", "batch", "queue"} {
		closed := plannedNeed{need: blocksched.Need{
			WindowClosed: true,
			Rolling:      blocksched.RollingDeadline{Base: now.Add(-time.Hour), Offset: blocksched.DefaultPrepareAhead + 5*time.Second},
		}}
		independent := plannedNeed{
			need: blocksched.Need{ReadyBy: now.Add(145 * time.Second), LeaseUntil: now.Add(20 * time.Second)}}
		if source == "batch" {
			independent.need.ReadyBy = time.Time{}
		}
		sources := map[blockSource]plannedNeed{{"queue", 1}: closed, {"other", 2}: independent}
		for range 20 { // Map iteration must not change which source qualifies.
			use := aggregateUse(sources, now)
			if use.need.WindowClosed || use.need.ReadyAt(now) != independent.need.ReadyBy || use.protectAt != independent.need.WindowAt(blocksched.DefaultPrepareAhead) {
				t.Fatal("closed queue changed independent source timing", source, use)
			}
			if use.need.Opportunistic != (source == "batch") {
				t.Fatal("closed queue changed independent opportunistic qualification", source, use)
			}
			if !use.need.LeaseUntil.IsZero() || use.nextExpiry != independent.need.LeaseUntil {
				t.Fatal("shared need must outlive the independent contributor's expiry", source, use)
			}
		}
		if remaining := aggregateUse(sources, independent.need.LeaseUntil); remaining.need != closed.need || !remaining.nextExpiry.IsZero() {
			t.Fatal("expired source kept its admission or displaced the continuing queue", source, remaining)
		}
	}
}

func TestQueuePromotionDemotionDoesNotCreateHandoff(t *testing.T) {
	w, s := testSession(t)
	task, registered, _ := s.scheduler.Schedule("test", 1, func(ctx context.Context, _ *blocksched.Progress) blocksched.Result {
		<-ctx.Done()
		return blocksched.Result{Err: context.Canceled}
	}, blocksched.Need{ReadyBy: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(2 * time.Hour)})
	w.jobs[0] = &scheduledBlock{task: task, merged: registered}
	now := time.Now()
	key := blockSource{"queue", "song"}
	for i := range 3 {
		p := plannedNeed{need: blocksched.Need{ReadyBy: now.Add(time.Duration(i+1) * time.Second)}}
		if _, _, err := w.reconcile(map[int64]blockUse{0: aggregateUse(map[blockSource]plannedNeed{key: p}, now)}, now, nil, false); err != nil {
			t.Fatal(err)
		}
		j := w.jobs[0]
		if !j.published.ReadyBy.Equal(p.need.ReadyBy) {
			t.Fatal("reorder created handoff or kept stale deadline")
		}
	}
	// Its current source is ordinary queue; removal must end it directly.
	if until, _, err := w.reconcile(nil, now, nil, false); err != nil || !until.IsZero() {
		t.Fatal("ordinary queue removal acquired grace", until, err)
	}
	if err := task.Err(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestQueueSourceIdentityOnlySurvivesContinuousMembership(t *testing.T) {
	_, s := testSession(t)
	s.UpdatePrefetchQueue([]int64{1, 2}, false)
	first := s.prefetchSources["1"]
	oldContext := s.queueDemandContext(context.Background(), "1")
	s.UpdatePrefetchQueue([]int64{2, 1}, false)
	if s.prefetchSources["1"] != first {
		t.Fatal("reorder replaced original source")
	}
	s.UpdatePrefetchQueue([]int64{2}, false)
	s.UpdatePrefetchQueue([]int64{1, 2}, false)
	next := s.prefetchSources["1"]
	if next == first {
		t.Fatal("removed queue source was revived")
	}
	s.UpdatePrefetchQueue([]int64{1, 2}, true)
	if s.prefetchSources["1"] == next {
		t.Fatal("room reset inherited old source attributes")
	}
	late, release := addTestDemand(t, s, oldContext, video{songID: "1", key: "old-result"}, false)
	defer release()
	if s.validQueueSourceLocked(late) || s.prefetchSources["1"].use.key != "" {
		t.Fatal("late URL result revived a canceled queue source")
	}
	fresh, releaseFresh := addTestDemand(t, s, s.queueDemandContext(context.Background(), "1"), video{songID: "1", key: "new-result"}, false)
	defer releaseFresh()
	if !s.validQueueSourceLocked(fresh) || s.prefetchSources["1"].use.key != "new-result" {
		t.Fatal("fresh queue source was not accepted")
	}
}

func TestManySharedSourcesUseOneDownloadSummary(t *testing.T) {
	w, s := testSession(t)
	for range 150 {
		_, release := addTestDemand(t, s, context.Background(), w.v, false)
		defer release()
	}
	plan, _, _ := w.plan(time.Now())
	if len(plan) != 20 || useCount(s) != 20 {
		t.Fatal("shared identities multiplied block quota", len(plan), useCount(s))
	}
	for _, p := range plan {
		if !p.need.Opportunistic || !p.need.LeaseUntil.IsZero() || !p.nextExpiry.IsZero() {
			t.Fatal("invalid source-free summary", p)
		}
	}
}
