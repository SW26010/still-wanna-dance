//go:build swd_experiment

package upstreamstate

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/experiments/design-review/measure"
	"still-wanna-dance/internal/upstreamrequest"
)

// Use the monitor's actual exponential draw, exploration timeout, admission
// and completion rules. Only the independent validation outcome is scripted.
func TestPairedProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		op := Catalog
		route := routeIDs(op)[0]
		pool := samplingTestPool{}
		var cs []upstreamrequest.Candidate
		for i := range 1020 {
			ip := fmt.Sprintf("192.0.%d.%d", i/250, 1+i%250)
			cs = append(cs, upstreamrequest.Candidate{ID: ip, IP: ip, Mode: "direct", Transport: transportFunc(fixture)})
		}
		pool[entry(op, route)] = cs
		channel := upstreamrequest.NewChannel()
		channel.Publish(pool)
		var hints upstreamrequest.ProbeSpeeds
		m, err := NewMonitor(Options{Channel: channel, VideoProbeSpeeds: func() upstreamrequest.ProbeSpeeds { return hints }})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		limit := m.policy.RequestTimeout
		horizon := limit + min(limit, probeExploreTimeout)
		for _, kind := range []string{"aligned", "sparse", "independent", "reversed", "scarce", "none"} {
			changes := 0
			for seed := 2001; seed <= 2256; seed++ {
				r := rand.New(rand.NewPCG(uint64(seed), 81))
				valid := make([]bool, len(cs))
				cost := make([]time.Duration, len(cs))
				video := upstreamrequest.ProbeSpeeds{}
				for i, c := range cs {
					rank, other, visible := r.Float64(), r.Float64(), r.Float64()
					threshold := .65
					if kind == "scarce" {
						threshold = .08
					}
					valid[i] = rank < threshold
					seconds := .25 + 2.5*rank
					if !valid[i] {
						seconds = 1 + 10*rank
					}
					cost[i] = time.Duration(seconds * 1e9)
					if kind == "independent" {
						rank = other
					}
					if kind == "reversed" {
						rank = 1 - rank
					}
					if kind == "none" || (kind == "sparse" && visible > .05) {
						continue
					}
					video[c.IP] = 1 / (.25 + 2.5*rank)
				}
				var firstPlan []int
				for _, arm := range []string{"current", "uniform"} {
					hints = video
					if arm == "uniform" {
						hints = nil
					}
					draw := rand.New(rand.NewPCG(uint64(seed), 82))
					plan := m.probePlan(op, route, cs, limit, draw.ExpFloat64)
					order := make([]int, len(plan))
					for i, p := range plan {
						order[i] = p.index
					}
					if arm == "current" {
						firstPlan = order
					} else if !slices.Equal(firstPlan, order) {
						changes++
					}
					var mu sync.Mutex
					start := time.Now()
					ctx, cancel := context.WithTimeout(context.Background(), horizon)
					first := horizon
					attempts, success, active, peak := 0, 0, 0, 0
					runProbeSample(ctx, plan, probeParallel, probeSuccesses, func(ctx context.Context, p probeChoice) bool {
						mu.Lock()
						attempts++
						active++
						peak = max(active, peak)
						mu.Unlock()
						select {
						case <-ctx.Done():
						case <-time.After(min(cost[p.index], p.timeout)):
						}
						mu.Lock()
						defer mu.Unlock()
						active--
						if ctx.Err() != nil || cost[p.index] > p.timeout || !valid[p.index] {
							return false
						}
						success++
						first = min(first, time.Since(start))
						return true
					})
					cancel()
					if peak > probeParallel || attempts > probeAttempts || active != 0 {
						t.Fatal("probe budget")
					}
					row := measure.Sample{"wait": first.Seconds() * 1000, "drain": time.Since(start).Seconds() * 1000, "attempts": float64(attempts), "fail": 0, "short": 0, "matched": float64(len(video))}
					if success == 0 {
						row["fail"] = 100
					}
					if success < probeSuccesses {
						row["short"] = 100
					}
					measure.Log(t, "probe/"+kind, arm, seed, row)
				}
			}
			if (changes == 0) != (kind == "none") {
				t.Fatalf("%s: %d changed plans", kind, changes)
			}
		}
	})
}
