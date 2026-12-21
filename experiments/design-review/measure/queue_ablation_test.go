//go:build swd_experiment

package measure_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/experiments/design-review/measure"
	"still-wanna-dance/internal/blocksched"
	"still-wanna-dance/internal/cacheproxy"
)

// Run actual scheduler goroutines against a single reproducible bottleneck.
// One task per key. Only the test driver changes simulated byte counts.
func queueTrial(t *testing.T, seed, limit int, capacity float64, scene, arm string) measure.Sample {
	const blocks = 12
	const tick = 50 * time.Millisecond
	timed := arm == "current" || arm == "head"
	ranked := arm == "ranked"
	deep := arm == "current" || arm == "fixed" || arm == "paced" || ranked
	cfg := blocksched.Config{SoftLimit: limit}
	if arm != "fixed" && arm != "simple" {
		cfg.GrowInterval = cacheproxy.DefaultDownloadGrowInterval
	}
	s := blocksched.New(cfg)
	defer s.Close()
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	reads := s.NewReadRequests(key, nil)
	defer reads.Close()
	rng := rand.New(rand.NewPCG(uint64(seed), 502))
	type block struct {
		demand                       *blocksched.Demand
		active                       atomic.Bool
		complete, consumed           bool
		rate, body, early, discarded float64
		finish                       chan struct{}
	}
	var items [4 * blocks]block
	for i := range items {
		items[i].rate = .55 + .85*rng.Float64()
	}
	row := measure.Sample{"wait": 0, "fail": 0, "first": 0, "handoff": 0, "repeat": 0, "prefetch": 0, "unused": 0, "used": 0, "peak": 0, "bytes": 0, "waste": 0}
	playing := -1
	// Reconcile the same block identities on removal, handoff and seek.
	publish := func(id int, n blocksched.Need) {
		b := &items[id]
		if b.complete {
			return
		}
		if b.demand != nil {
			if !b.demand.Update(n) {
				t.Fatal("lost demand", id)
			}
			return
		}
		b.finish = make(chan struct{})
		run := func(ctx context.Context, p *blocksched.Progress) blocksched.Result {
			b.active.Store(true)
			defer b.active.Store(false)
			select {
			case <-ctx.Done():
				return blocksched.Result{Err: ctx.Err()}
			case <-b.finish:
				p.Ready()
				return blocksched.Result{}
			}
		}
		_, d, err := s.Schedule(key(int64(id)), cacheproxy.DefaultBlockSize, run, n)
		if err != nil {
			t.Fatal(err)
		}
		b.demand = d
	}
	withdraw := func(id int) {
		b := &items[id]
		if b.demand != nil && !b.complete {
			b.demand.Close()
			// Join cancellation before another withdrawal or an admission
			// at the same simulated instant can compete for this slot.
			synctest.Wait()
			b.demand = nil
			row["prefetch"] += b.early
			row["unused"] += b.early
			row["waste"] += b.body * 1024
			b.discarded += b.body
			b.body, b.early = 0, 0
		}
	}
	advance := func() {
		synctest.Wait()
		var rates [4 * blocks]float64
		active := 0
		for i := range items {
			b := &items[i]
			if b.active.Load() {
				rates[i] = min(b.rate, (1-b.body)/tick.Seconds())
				active++
			}
		}
		if active > limit+1 {
			t.Fatal("blocking reserve exceeded", active)
		}
		row["peak"] = max(row["peak"], float64(active))
		measure.ShareLink(rates[:], capacity)
		time.Sleep(tick)
		// Always process a growth timer before simultaneous body completions.
		synctest.Wait()
		for i, r := range rates {
			if r <= 0 {
				continue
			}
			b := &items[i]
			amount := r * tick.Seconds()
			b.body += amount
			row["bytes"] += amount
			if i/blocks != playing {
				b.early += amount
			}
			if b.body >= 1-1e-8 {
				b.complete = true
				close(b.finish)
				synctest.Wait()
			}
		}
		synctest.Wait()
	}
	elapse := func(d time.Duration) {
		for ; d > 0; d -= tick {
			advance()
		}
	}
	queue := []int{0, 1, 2, 3}
	start := time.Now().Add(2 * time.Second)
	// Encode ordinal priorities on the same heap. All ranks are already
	// eligible. Rank zero is playback, then the latest queue order.
	rankZero := time.Now().Add(-time.Minute)
	enqueue := func() {
		for j, song := range queue {
			if j > 0 && !deep {
				break
			}
			for i := range blocks {
				n := blocksched.Need{LeaseUntil: time.Now().Add(time.Hour)}
				if timed {
					n.ReadyBy = start.Add(time.Duration(j*blocks+i) * time.Second)
				} else if ranked {
					n.ReadyBy = rankZero.Add(time.Duration(j+1) * time.Second)
				}
				publish(song*blocks+i, n)
			}
		}
	}
	enqueue()
	elapse(1500 * time.Millisecond)
	for turn := range 3 {
		song := queue[0]
		queue = queue[1:]
		// Dequeue. Retain only existing transfers for up to two seconds.
		for i := range blocks {
			publish(song*blocks+i, blocksched.Need{LeaseUntil: time.Now().Add(2 * time.Second), WindowClosed: true})
		}
		playing = -1
		start = start.Add(blocks * time.Second)
		enqueue()
		elapse(500 * time.Millisecond)
		playing = song
		anchor := time.Now()
		if items[song*blocks].active.Load() {
			row["handoff"]++
		}
		foreground := func(from int) {
			for i := from; i < blocks; i++ {
				due := anchor
				if timed {
					due = due.Add(time.Duration(i) * time.Second)
				} else if ranked {
					due = rankZero
				}
				publish(song*blocks+i, blocksched.Need{LeaseUntil: time.Now().Add(time.Hour), ReadyBy: due})
			}
		}
		foreground(0)
		for i := 0; i < blocks; i++ {
			if turn == 0 && (scene == "delete" && i == 4 || scene == "late" && i == 11) {
				for j := range blocks {
					withdraw(queue[0]*blocks + j)
				}
				queue = queue[1:]
				enqueue()
			}
			if turn == 0 && scene == "reorder" && i == 4 {
				if !deep {
					for j := range blocks {
						withdraw(queue[0]*blocks + j)
					}
					synctest.Wait()
				}
				queue[0], queue[1] = queue[1], queue[0]
				enqueue()
			}
			if turn == 0 && scene == "seek" && i == 2 {
				for j := i; j < 8; j++ {
					withdraw(song*blocks + j)
				}
				i = 8
				anchor = time.Now().Add(-8 * time.Second)
				foreground(i)
			}
			if time.Since(anchor) >= 10*time.Second {
				start = anchor.Add(blocks * time.Second)
				enqueue()
			}
			id := song*blocks + i
			if !items[id].complete {
				end := reads.Wait(t.Context(), int64(id))
				began := time.Now()
				for !items[id].complete {
					if time.Since(began) > 30*time.Second {
						t.Fatal("reader timeout", id)
					}
					advance()
				}
				end()
				ms := time.Since(began).Seconds() * 1000
				row["wait"] += ms
				if i == 0 {
					row["first"] += ms
				}
			}
			items[id].consumed = true
			elapse(time.Second)
		}
	}
	// Departure closes the observation. Any unread prefetched data is unused
	// for this session, even if the local cache could serve it on a later visit.
	for i := range items {
		b := &items[i]
		row["repeat"] += min(b.body, b.discarded) * 1024
		row["prefetch"] += b.early
		if b.consumed {
			row["used"] += b.early
		} else {
			row["unused"] += b.early
			row["waste"] += b.body * 1024
		}
		if b.body > 1+1e-8 {
			t.Fatal("duplicate transfer", i)
		}
	}
	if diff := row["prefetch"] - row["used"] - row["unused"]; diff > 1e-6 || diff < -1e-6 {
		t.Fatal("prefetch accounting")
	}
	row["first"] /= 3
	row["waste"] /= 3
	return row
}

func TestPairedQueue(t *testing.T) {
	for _, scene := range []string{"continuous", "delete", "seek", "late", "reorder"} {
		t.Run(scene, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				for _, limit := range []int{4, cacheproxy.VideoRequestSoftLimit} {
					for _, link := range []float64{1.1, 3.5} {
						name := fmt.Sprintf("queue/%.1f-%s", link, scene)
						if limit != 4 {
							name += fmt.Sprintf("-limit%d", limit)
						}
						for seed := 5001; seed <= 5064; seed++ {
							for _, arm := range []string{"current", "simple", "head", "fixed", "paced", "paced-head", "ranked"} {
								measure.Log(t, name, arm, seed, queueTrial(t, seed, limit, link, scene, arm))
							}
						}
					}
				}
			})
		})
	}
}
