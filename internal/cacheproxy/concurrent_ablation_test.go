//go:build swd_experiment

package cacheproxy

import (
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/experiments/design-review/measure"
	"still-wanna-dance/internal/upstreamrequest"
)

func TestLinkAllocation(t *testing.T) {
	rates := []float64{0, .25, 4, 1, 3}
	measure.ShareLink(rates, 4.25)
	if !slices.Equal(rates, []float64{0, .25, 1.5, 1, 1.5}) {
		t.Fatal(rates)
	}
}

// Concurrent bursts. Keep reservations live across all overlapping
// attempts. Release, learn and retry in completion order on the virtual clock.
func concurrentTrial(t *testing.T, p routePanel, arm string, seed int, scene string, sharing, capacity float64) (measure.Sample, []float64) {
	const host = "trial.example"
	h := NewDownloadRoutes(true, "")
	paths := make([]upstreamrequest.Candidate, len(p.CalibrationEnd))
	columns := map[string]int{}
	means := map[string]float64{}
	for i := range paths {
		ip := fmt.Sprintf("192.0.%d.%d", i/250, 1+i%250)
		paths[i] = upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: http.DefaultTransport}
		columns[ip] = i
		means[ip] = p.Cells[0][i][0]
		h.record(routeKey{host, ip}, "sample", DefaultBlockSize, false, time.Duration(means[ip]*1e9))
	}
	rng := rand.New(rand.NewPCG(uint64(seed), 191))
	row := measure.Sample{"wait": 0, "fail": 0, "waste": 0, "same": 0, "retry": 0, "shock": 0, "urgent": 0, "ahead": 0}
	var completed []float64
	width := 8
	if scene == "sixteen" {
		width = 16
	}
	for start := 0; start < 32; start += width {
		type request struct {
			state      resourceAttempts
			tried      map[string]bool
			ip         string
			since, due time.Time
			left, rate float64
			failed     bool
			paths      []upstreamrequest.Candidate
		}
		active := make([]request, width)
		launch := func(i int) {
			a := &active[i]
			first := !a.state.routing.dispatched
			pool := a.paths
			if first {
				draw := rng.Float64()
				h.policyDraw = func() float64 { return draw }
				pool = h.trialPanelFirst(t, arm, pool, &a.state, means, draw, a.due)
			} else {
				row["retry"]++
			}
			c, n, _ := h.chooseForAttempt(host, pool, a.tried, a.due, &a.state, nil)
			if n == 0 || a.tried[c.IP] {
				t.Fatal("no distinct route available")
			}
			if first && h.entries[routeKey{host, c.IP}].inFlight > 1 {
				row["same"]++
			}
			a.state.routing.dispatched = true
			a.tried[c.IP] = true
			a.ip = c.IP
			a.since = time.Now()
			cell := p.Cells[1+start+i][columns[c.IP]]
			a.failed = cell[1] >= 0
			a.left = 1
			if a.failed {
				a.left = cell[1] / (1 << 20)
			}
			a.rate = a.left / cell[0]
		}
		begin := time.Now()
		for i := range active {
			due := begin.Add(time.Duration(i%2) * 2 * time.Second)
			cs := slices.Clone(paths)
			rng.Shuffle(len(cs), func(x, y int) { cs[x], cs[y] = cs[y], cs[x] })
			active[i] = request{paths: cs, due: due, state: resourceAttempts{persistent: true, routing: &blockRouting{}}, tried: map[string]bool{}}
			launch(i)
		}
		for done := 0; done < width; {
			rates := make([]float64, width)
			for i, a := range active {
				if a.ip == "" {
					continue
				}
				rates[i] = a.rate
				peers := h.entries[routeKey{host, a.ip}].inFlight - 1
				rates[i] /= 1 + sharing*float64(peers)
			}
			if capacity > 0 {
				measure.ShareLink(rates, capacity)
			}
			// Advance to the next transfer result without a per-attempt timeout.
			// The 30 s cap below applies only to the block's lateness score.
			step := math.Inf(1)
			for i, r := range rates {
				if r > 0 {
					step = min(step, active[i].left/r)
				}
			}
			if math.IsInf(step, 1) || step < 0 {
				t.Fatal("no progress")
			}
			time.Sleep(time.Duration(math.Round(step * 1e9)))
			// Simultaneous results are handled in request order.
			for i, r := range rates {
				a := &active[i]
				a.left -= step * r
				if a.ip == "" || a.left > 1e-9 {
					continue
				}
				key := routeKey{host, a.ip}
				h.release(key)
				elapsed := time.Since(a.since)
				size := DefaultBlockSize
				if a.failed {
					size /= 4
					row["waste"] += 256
				} else {
					means[a.ip] = (means[a.ip] + elapsed.Seconds()) / 2
				}
				h.record(key, "download", int64(size), a.failed, elapsed)
				if a.failed && len(a.tried) < 2 {
					launch(i)
					continue
				}
				a.ip = ""
				done++
				wait := 30000.
				if a.failed {
					row["fail"]++
				} else {
					completed = append(completed, time.Since(begin).Seconds()*1000)
					wait = min(30000, max(0, time.Since(a.due).Seconds()*1000))
				}
				if start+i >= 8 && start+i < 16 {
					row["shock"] += wait
				}
				if i%2 == 0 {
					row["urgent"] += wait
				} else {
					row["ahead"] += wait
				}
				row["wait"] += wait
			}
		}
	}
	for _, e := range h.entries {
		if e.inFlight != 0 {
			t.Fatal("leaked reservation")
		}
	}
	for _, key := range []string{"same", "retry", "fail"} {
		row[key] *= 100. / 32
	}
	row["wait"] /= 32
	row["waste"] /= 32
	row["shock"] /= 8
	row["urgent"] /= 16
	row["ahead"] /= 16
	return row, completed
}

// Approximate the quantiles of the local full-block snapshot, with fresh
// independent jitter. No addresses or identities are imported.
func largePanel(seed int, stale bool) routePanel {
	r := rand.New(rand.NewPCG(uint64(seed), 209))
	p := routePanel{CalibrationEnd: make([]float64, 1020)}
	base := make([]float64, 1020)
	for i := range base {
		base[i] = min(15, max(.15, 3.65*math.Exp(.43*r.NormFloat64())))
	}
	for i := range 33 {
		if stale && i == 1 {
			r.Shuffle(len(base), func(a, b int) { base[a], base[b] = base[b], base[a] })
		}
		row := make([][2]float64, len(base))
		for j, b := range base {
			row[j] = [2]float64{b * (.75 + .5*r.Float64()), -1}
			if r.Float64() < .03 && i > 0 {
				row[j] = [2]float64{10, 256 * 1024}
			}
		}
		p.Cells = append(p.Cells, row)
	}
	return p
}

func TestPairedRoutes(t *testing.T) {
	runRouteScenes(t, "route", "current", "EWMA", "load")
}

// Reuse the original seeds without changing the archived TestPaired results.
func TestScoreAblation(t *testing.T) {
	runRouteScenes(t, "route", "current", "minimum", "maximum", "single-price", "load0")
}

func TestInitialOccupancyControls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const host = "trial.example"
		h := NewDownloadRoutes(true, "")
		var paths []upstreamrequest.Candidate
		means := map[string]float64{}
		for i, seconds := range []float64{1.5, 1} {
			ip := fmt.Sprintf("192.0.2.%d", i+1)
			paths = append(paths, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: http.DefaultTransport})
			h.record(routeKey{host, ip}, "download", DefaultBlockSize, false, time.Duration(seconds*1e9))
			means[ip] = seconds
		}
		busy := h.entries[routeKey{host, paths[1].IP}]
		busy.inFlight = 1
		const draw = .01
		h.policyDraw = func() float64 { return draw }
		a := &resourceAttempts{persistent: true, routing: &blockRouting{}}
		// With no forced exploration the multiplier alone changes the winner.
		for _, check := range []struct {
			arm  string
			want int
		}{{"plain", 1}, {"load0", 0}, {"EWMA", 0}, {"near", 1}} {
			got := h.trialFirst(check.arm, paths, a, means, draw)
			if len(got) != 1 || got[0].IP != paths[check.want].IP {
				t.Fatalf("%s chose %+v", check.arm, got)
			}
		}
		for _, u := range []float64{.05, .3, .5, .7, .95} {
			h.policyDraw = func() float64 { return u }
			now := time.Now()
			got := h.trialPanelFirst(t, "no-active", paths, a, means, u, now)
			if busy.inFlight != 1 {
				t.Fatal("masking first-choice occupancy changed a real reservation")
			}
			busy.inFlight = 0
			pool, _ := h.eligibleRoutes(host, paths, nil, a, nil, now)
			want, _ := h.chooseInitialRoute(host, pool, now, now, false)
			busy.inFlight = 1
			if len(got) != 1 || got[0].IP != paths[pool[want].index].IP {
				t.Fatalf("masked choice at %v differs from idle reference", u)
			}
		}
	})
}

func TestIndependentRoutes(t *testing.T) {
	for _, mode := range []string{"independent", "uncapped"} {
		runRouteScenes(t, mode, "current", "load0", "plain", "EWMA", "load", "near", "single-price", "maximum", "no-active")
	}
}

func runRouteScenes(t *testing.T, mode string, arms ...string) {
	synctest.Test(t, func(t *testing.T) {
		for _, scene := range []string{"stable", "short", "sustained", "fast-loss", "random-loss", "independent", "large", "stale", "tight", "sixteen", "large-independent", "stale-independent"} {
			sharing, capacity := 1., 4.
			if scene == "tight" {
				capacity = 1
			}
			if scene == "independent" || scene == "large-independent" || scene == "stale-independent" {
				if mode != "route" {
					continue // The three original controls duplicate stable, large and stale here.
				}
				sharing = 0
			}
			if mode != "route" {
				sharing = 0
				if mode == "uncapped" {
					if scene == "tight" {
						continue // Same inputs as stable once the downstream limit is removed.
					}
					capacity = 0
				}
			}
			n := 64
			if scene == "large" || scene == "stale" || scene == "large-independent" || scene == "stale-independent" {
				n = 32
			}
			for seed := 3001; seed <= 3000+n; seed++ {
				var p routePanel
				switch scene {
				case "large", "stale", "large-independent", "stale-independent":
					p = largePanel(seed, scene == "stale" || scene == "stale-independent")
				case "fast-loss", "random-loss":
					p = outageRoutes(uint64(seed), scene == "fast-loss")
				default:
					p = syntheticRoutes(uint64(seed), map[string]int{"short": 3, "sustained": 24}[scene], false)
				}
				for _, arm := range arms {
					row, complete := concurrentTrial(t, p, arm, seed, scene, sharing, capacity)
					measure.Log(t, mode+"/"+scene, arm, seed, row, complete...)
				}
			}
		}
	})
}

// Only the assignment of old observations changes. Keep all future cells,
// draw order, and failure locations identical across the entire grid.
func TestPairedSharing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for seed := 7001; seed <= 7064; seed++ {
			p := largePanel(seed, false)
			history := slices.Clone(p.Cells[0])
			order := rand.New(rand.NewPCG(uint64(seed), 811)).Perm(len(history))
			for _, moved := range []int{0, 50, 100} {
				n := len(history) * moved / 100
				for i, slot := range order[:n] {
					p.Cells[0][slot] = history[order[(i+1)%n]]
				}
				for _, sharing := range []int{0, 25, 50, 75, 100} {
					name := fmt.Sprintf("route/grid-%d-%d", moved, sharing)
					for _, arm := range []string{"current", "load", "EWMA", "load0"} {
						row, complete := concurrentTrial(t, p, arm, seed, "grid", float64(sharing)/100, 4)
						measure.Log(t, name, arm, seed, row, complete...)
					}
				}
			}
		}
	})
}
