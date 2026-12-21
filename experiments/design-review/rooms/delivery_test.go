//go:build swd_experiment

package main

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/blocksched"
)

// Assign the same measured service time to each block in every arm. Only
// the real scheduler determines when a transfer starts. Once a reader has
// the contiguous prefix, it immediately waits at the next missing block.
type delivery struct {
	ms    [32]int
	gates [32]chan struct{}
	ready readyTimes
}

func (d *delivery) drain(t *testing.T, reads *blocksched.ReadRequests, stop [2]func(), seen [32]bool, starts <-chan int) {
	t.Helper()
	var due [32]int
	for i, active := range seen {
		if d.ms[i] <= 0 {
			t.Fatal("invalid block service time")
		}
		if active {
			due[i] = d.ms[i]
		}
	}
	var pos [2]int
	now := 0
	for range 32 {
		// A stable block ID breaks simultaneous completion ties.
		id := -1
		for i, at := range due {
			if at > 0 && (id < 0 || at < due[id]) {
				id = i
			}
		}
		if id < 0 || due[id] < now {
			t.Fatal("lost transfer")
		}
		time.Sleep(time.Duration(due[id]-now) * time.Millisecond)
		now, due[id] = due[id], 0
		close(d.gates[id])
		synctest.Wait()
		d.ready[id] = now
		r := id / 16
		if pos[r] == id%16 {
			stop[r]()
			for pos[r] < 16 && d.ready[r*16+pos[r]] != 0 {
				d.ready[r*16+pos[r]] = now
				pos[r]++
			}
			if pos[r] < 16 {
				stop[r] = reads.Wait(t.Context(), int64(16*r+pos[r]))
			}
			synctest.Wait()
		}
		for len(starts) != 0 {
			next := <-starts
			if seen[next] {
				t.Fatal("repeated task")
			}
			seen[next] = true
			due[next] = now + d.ms[next]
		}
	}
	if pos != [2]int{16, 16} {
		t.Fatal("incomplete response")
	}
}

// All policies use the same missing-read exception. FIFO gives the
// foreground tier one priority. A block's midpoint ranks the proportional
// arm so that the first 16 slots round to the nearest bitrate split.
type ordering struct {
	r       rates
	lead    time.Duration
	reverse bool
}

func schedules(r rates, have int) [6]ordering {
	equal := rates{time.Second, time.Second}
	return [6]ordering{
		{},
		{reverse: true},
		{r: equal},
		{r: equal, lead: time.Duration(have) * time.Second},
		{r: r, lead: (r.a - r.b) / 2},
		{r: r, lead: time.Duration(have) * r.a},
	}
}

var policies = [6]string{"ranked", "previewFirst", "equal", "equalPrefix", "proportional", "swd"}

type readyTimes [32]int

func (a readyTimes) by(targetA, targetB int) [3]int {
	var left int
	if targetA > 0 {
		left = a[targetA-1]
	}
	right := a[16+targetB-1]
	return [3]int{left, right, max(left, right)}
}

// Milliseconds for A, B and both. Each row also records earlier / same /
// later joint readiness with SWD on exactly the same block durations.
type timesSummary struct {
	a, b, both []int
	win, lose  int
}

func (s *timesSummary) add(v [3]int, timed int) {
	s.a = append(s.a, v[0])
	s.b = append(s.b, v[1])
	s.both = append(s.both, v[2])
	if timed < v[2] {
		s.win++
	}
	if timed > v[2] {
		s.lose++
	}
}

func median(x []int) int {
	slices.Sort(x)
	return (x[(len(x)-1)/2] + x[len(x)/2] + 1) / 2
}

func (s *timesSummary) stats(have, target int) [9]int {
	n := len(s.both)
	var sum int64
	for _, x := range s.both {
		sum += int64(x)
	}
	return [9]int{have, target, median(s.a), median(s.b), median(s.both), int(math.Round(float64(sum) / float64(n))), s.win, n - s.win - s.lose, s.lose}
}

type pairedStats struct {
	all     [3][3][6]timesSummary
	under30 [6]timesSummary
}

// Every row of the timing matrix runs twice, exchanging the two readers'
// assignments. Reuse identical schedules across media pairs: the MP4
// thresholds only score the result and never reach the scheduler.
func (s *pairedStats) replay(t *testing.T, input [32]int, pairs [][9]int) {
	cache := map[ordering]readyTimes{}
	under30 := slices.Max(input[:]) < 30000
	for _, pair := range pairs {
		r := rates{time.Duration(pair[0]) * time.Second / 10, time.Duration(pair[1]) * time.Second / 10}
		for j, have := range []int{0, 2, 4} {
			var results [6]readyTimes
			for k, o := range schedules(r, have) {
				if _, ok := cache[o]; !ok {
					d := delivery{ms: input}
					n := runPair(t, o.r.offsets(o.lead), o.reverse, &d)
					if k == 4 && n != proportional(r) {
						t.Fatal("proportional split mismatch")
					}
					if d.ready[0] != input[0] || d.ready[16] != input[16] {
						t.Fatal("first missing read delayed")
					}
					cache[o] = d.ready
				}
				results[k] = cache[o]
			}
			for i := range 3 {
				a, b := pair[2+2*i]-have, pair[3+2*i]
				timed := results[5].by(a, b)
				// Check both readers per replay, not just the medians.
				if have == 4 && i == 1 && (timed[0] != results[0].by(a, b)[0] || timed[1] != results[1].by(a, b)[1]) {
					t.Fatal("20-second readiness differs from individual priority")
				}
				for k, c := range results {
					v := c.by(a, b)
					for range pair[8] {
						s.all[j][i][k].add(v, timed[2])
						if have == 4 && i == 1 && under30 {
							s.under30[k].add(v, timed[2])
						}
					}
				}
			}
		}
	}
}

type deliveryData struct {
	SamplesMs       [][32]int
	Delivery        map[string][][9]int
	Under30         map[string][9]int
	IndexComparison struct {
		All      [][11]int
		Under30  [][11]int
		Before30 [][4]int
	}
}

func readDelivery(t *testing.T) deliveryData {
	t.Helper()
	raw, err := os.ReadFile("../../../docs/evidence/design-review-20261220/reader-times.json")
	if err != nil {
		t.Fatal(err)
	}
	var data deliveryData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.SamplesMs) != 116 || len(data.Delivery) != len(policies) {
		t.Fatal("incomplete paired data")
	}
	return data
}

func (data deliveryData) assignments() [][32]int {
	var inputs [][32]int
	for _, row := range data.SamplesMs {
		for swap := range 2 {
			var input [32]int
			for i := range 16 {
				input[i] = row[2*i+swap]
				input[16+i] = row[2*i+1-swap]
			}
			inputs = append(inputs, input)
		}
	}
	return inputs
}

func TestReaderDelivery(t *testing.T) {
	media := readMedia(t)
	data := readDelivery(t)
	var count int
	for _, pair := range media.Pairs {
		if pair[8] < 1 || pair[0] <= 0 || pair[1] <= 0 || slices.Min(pair[2:8]) < 1 || slices.Max(pair[2:8]) > 16 {
			t.Fatal("invalid MP4 row")
		}
		count += pair[8]
	}
	if count != 184 {
		t.Fatal("incomplete paired data")
	}
	var sums pairedStats
	var lateFirst int
	synctest.Test(t, func(t *testing.T) {
		for _, input := range data.assignments() {
			// B starts at zero in every arm. Its first block is
			// dispatched immediately and is due at the start.
			if input[16] > 30000 {
				lateFirst += count
			}
			sums.replay(t, input, media.Pairs)
		}
	})
	if lateFirst != 4416 {
		t.Fatalf("preview first blocks beyond 30 s: %d", lateFirst)
	}
	var latest int
	for k, name := range policies {
		var rows [][9]int
		for j := range 3 {
			for i := range 3 {
				rows = append(rows, sums.all[j][i][k].stats(2*j, 10*(i+1)))
			}
		}
		t.Logf("%s, A has 4 blocks, both ready at 10/20/30 s (median ms): %d/%d/%d", name, rows[6][4], rows[7][4], rows[8][4])
		if !slices.Equal(rows, data.Delivery[name]) {
			t.Errorf("%s delivery changed: %v", name, rows)
		}
		if len(sums.under30[k].both) != 68*2*count || sums.under30[k].stats(4, 20) != data.Under30[name] {
			t.Errorf("%s delivery changed for profiles with all blocks under 30 seconds", name)
		}
		latest = max(latest, slices.Max(sums.under30[k].both))
	}
	// Short service times alone do not bound queued waits. Check the
	// actual time both prefixes were ready against the earliest GET cutoff.
	if latest >= 30000 {
		t.Fatalf("20-second prefixes reached the GET cutoff at %d ms", latest)
	}
	t.Logf("preview first block beyond 30 s: %d per starting state. Latest joint readiness for 20 s in the 68-profile subset: %d ms", lateFirst, latest)
}
