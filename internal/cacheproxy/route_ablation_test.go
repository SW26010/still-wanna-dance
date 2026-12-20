//go:build swd_experiment

package cacheproxy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// See experiments/design-review. Each row is one 1 MiB block, each column
// one candidate. A negative byte count denotes a validated full response.
type routePanel struct {
	CalibrationEnd, Dispatch []float64
	Cells                    [][][2]float64
	alternateSlack           bool
}

type routeTotals struct {
	count, failures, retries int
	late, waste, early       float64
	completed                []float64
}

func (s *routeTotals) report(t *testing.T, name, arm string) {
	slices.Sort(s.completed)
	n := float64(s.count)
	if n == 0 || len(s.completed) == 0 {
		t.Fatal("empty trial")
	}
	percentile := func(p int) float64 { return s.completed[(len(s.completed)*p-1)/100] }
	t.Logf("%s %s  late=%.1fms complete_p50/p95=%.1f/%.1fms failed=%.2f%% retry=%.2f%% waste=%.1fKiB",
		name, arm, s.late*1000/n, percentile(50)*1000, percentile(95)*1000,
		100*float64(s.failures)/n, 100*float64(s.retries)/n, s.waste/n/1024)
}

// Keep the production eligibility filter and retry order. Only change the
// initial choice. Among measured paths prefer the fastest EWMA outside
// the usual cooldown. EWMA and load reserve 5% for exploration, plain and load0 do not.
func (h *DownloadRoutes) trialFirst(arm string, candidates []upstreamrequest.Candidate, attempts *resourceAttempts, means map[string]float64, draw float64) []upstreamrequest.Candidate {
	if arm == "current" {
		return candidates
	}
	now := time.Now()
	pool, _ := h.eligibleRoutes(candidates[0].Host, candidates, nil, attempts, nil, now)
	if len(pool) < 2 {
		return candidates
	}
	if arm == "uniform" {
		pick := pool[int(draw*float64(len(pool)))].index
		return candidates[pick : pick+1]
	}
	mean := func(i int) float64 { return means[candidates[i].IP] }
	best := trialEWMA(pool, mean, now, arm == "load" || arm == "load0")
	if arm == "near" {
		// Split only among measured alternatives within 10% of the best EWMA.
		near := nearEWMA(pool, mean, now, best)
		if len(near) > 0 {
			best = pool[near[int(draw*float64(len(near)))]]
		}
	} else if (arm == "EWMA" || arm == "load") && draw < .05 {
		best = pool[min(len(pool)-1, int(draw/.05*float64(len(pool))))]
	}
	return candidates[best.index : best.index+1]
}

func nearEWMA(pool []eligibleRoute, mean func(int) float64, now time.Time, best eligibleRoute) []int {
	var near []int
	for i, r := range pool {
		if x := mean(r.index); x > 0 && x <= mean(best.index)*1.1 && r.entry.cooling(now) == best.entry.cooling(now) {
			near = append(near, i)
		}
	}
	return near
}

func trialEWMA(pool []eligibleRoute, mean func(int) float64, now time.Time, load bool) eligibleRoute {
	best := pool[0]
	for _, r := range pool[1:] {
		a, b := mean(r.index), mean(best.index)
		if load {
			a *= float64(1 + r.entry.inFlight)
			b *= float64(1 + best.entry.inFlight)
		}
		if r.entry.cooling(now) != best.entry.cooling(now) {
			if !r.entry.cooling(now) {
				best = r
			}
		} else if a > 0 && (b == 0 || a < b) {
			best = r
		}
	}
	return best
}

// Hold the actual retry path fixed when removing its price from first-choice scoring.
func trialScores(routes []eligibleRoute, env routeOutcomes, at time.Time, slack float64, priceRetry bool) []routePolicyCandidate {
	options := make([]routePolicyCandidate, len(routes))
	for i, r := range routes {
		options[i] = r.entry.policyCandidate(env, at)
	}
	applyRoutePolicy(options, slack, priceRetry)
	return options
}

// Share the same first-choice ablations between serial and concurrent panels.
// The regular retry selector still sees all remaining routes.
func (h *DownloadRoutes) trialPanelFirst(t *testing.T, arm string, cs []upstreamrequest.Candidate, a *resourceAttempts, means map[string]float64, draw float64, due time.Time) []upstreamrequest.Candidate {
	if arm != "minimum" && arm != "single-price" && arm != "maximum" && arm != "no-active" {
		return h.trialFirst(arm, cs, a, means, draw)
	}
	host, now := cs[0].Host, time.Now()
	available, _ := h.eligibleRoutes(host, cs, nil, a, nil, now)
	if len(available) == 0 {
		t.Fatal("no eligible initial route")
	}
	var pick int
	if arm == "no-active" {
		// Mask occupancy in the first-choice weights only. Reservations and retries still see it.
		for i, r := range available {
			if r.entry != nil && r.entry.inFlight > 0 {
				idle := *r.entry
				idle.inFlight = 0
				available[i].entry = &idle
			}
		}
		selected, _ := h.chooseInitialRoute(host, available, due, now, false)
		pick = available[selected].index
	} else if arm == "minimum" {
		_, decision := h.chooseInitialRoute(host, available, due, now, true)
		pick = decision.lowestIndex
	} else {
		options := trialScores(available, h.policyEnvironment(host, now), now, max(0, due.Sub(now).Seconds()), arm == "maximum")
		if arm == "maximum" {
			// Keep all weight adjustments, including the preference for idle paths.
			for i, c := range options {
				if c.probability > options[pick].probability {
					pick = i
				}
			}
		} else {
			pick = routePolicyDraw(options, draw)
		}
		pick = available[pick].index
	}
	return cs[pick : pick+1]
}

func (p routePanel) run(t *testing.T, seed uint64, arm string, totals *routeTotals) []string {
	const host = "blocks.example"
	h := NewDownloadRoutes(true, "")
	rng := rand.New(rand.NewPCG(seed, 71))
	means := map[string]float64{}
	column := map[string]int{}
	var cs []upstreamrequest.Candidate
	for i := range p.CalibrationEnd {
		ip := fmt.Sprintf("192.0.2.%d", i+1)
		column[ip] = i
		cs = append(cs, upstreamrequest.Candidate{
			Host: host, IP: ip, Mode: "direct",
			Transport: resourceTransportFunc(func(*http.Request) (*http.Response, error) { panic("unexpected network") }),
		})
	}
	start := time.Now()
	advance := func(seconds float64) {
		time.Sleep(start.Add(time.Duration(seconds * 1e9)).Sub(time.Now()))
	}
	record := func(ip string, cell [2]float64) {
		size := int64(cell[1])
		failed := size >= 0
		if !failed {
			size = DefaultBlockSize
			if prev := means[ip]; prev > 0 {
				means[ip] = (prev + cell[0]) / 2
			} else {
				means[ip] = cell[0]
			}
		}
		h.record(routeKey{host, ip}, "download", size, failed, time.Duration(cell[0]*1e9))
	}
	order := slices.Clone(cs)
	slices.SortStableFunc(order, func(a, b upstreamrequest.Candidate) int {
		return cmp.Compare(p.CalibrationEnd[column[a.IP]], p.CalibrationEnd[column[b.IP]])
	})
	for _, c := range order {
		advance(p.CalibrationEnd[column[c.IP]])
		record(c.IP, p.Cells[0][column[c.IP]])
	}
	var picks []string
	for i, at := range p.Dispatch {
		advance(at)
		rng.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
		draw := rng.Float64()
		h.policyDraw = func() float64 { return draw }
		slack := 2 * time.Second
		if p.alternateSlack && i%2 == 0 {
			slack = 0
		}
		due := time.Now().Add(slack)
		a := &resourceAttempts{persistent: true, routing: &blockRouting{}}
		tried := map[string]bool{}
		pool := h.trialPanelFirst(t, arm, cs, a, means, draw, due)
		elapsed := 0.
		success := false
		var first string
		for attempt := 0; attempt < 2; attempt++ {
			c, n, _ := h.chooseForAttempt(host, pool, tried, due, a, nil)
			if n == 0 {
				break
			}
			if tried[c.IP] {
				t.Fatal("retry reused a failed path")
			}
			if attempt == 0 {
				first = c.IP
			} else {
				totals.retries++
			}
			tried[c.IP] = true
			a.routing.dispatched = true
			pool = cs
			cell := p.Cells[i+1][column[c.IP]]
			elapsed += cell[0]
			time.Sleep(time.Duration(cell[0] * 1e9))
			h.release(routeKey{host, c.IP})
			record(c.IP, cell)
			if cell[1] < 0 {
				success = true
				break
			}
			totals.waste += cell[1]
		}
		picks = append(picks, first)
		totals.count++
		wait := 30.
		if success {
			totals.completed = append(totals.completed, elapsed)
			wait = min(30, max(0, elapsed-slack.Seconds()))
		} else {
			totals.failures++
		}
		totals.late += wait
		if i >= 8 && i < 12 {
			totals.early += wait
		}
	}
	return picks
}

// Consume a full row of identical random inputs even during forced outages.
func syntheticRoutes(seed uint64, slowBlocks int, outage bool) routePanel {
	rng := rand.New(rand.NewPCG(seed, 19))
	p := routePanel{CalibrationEnd: make([]float64, 8), alternateSlack: true}
	for i := -1; i < 32; i++ {
		row := make([][2]float64, 8)
		for j := range row {
			secs := (.45 + .3*float64(j)) * (.75 + .5*rng.Float64())
			if j == 0 && i >= 8 && i < 8+slowBlocks {
				secs *= 10
			}
			row[j] = [2]float64{secs, -1}
			if rng.Float64() < .03 && i >= 0 && !(outage && i >= 8 && i < 11) {
				row[j] = [2]float64{10, 256 * 1024}
			}
		}
		p.Cells = append(p.Cells, row)
		if i >= 0 {
			p.Dispatch = append(p.Dispatch, float64(i*24))
		}
	}
	return p
}

// Hold six paths down for three requests. During the outage the remaining
// two succeed, so both arms and both scenarios face the same failure count.
func outageRoutes(seed uint64, fastest bool) routePanel {
	p := syntheticRoutes(seed, 0, true)
	order := rand.New(rand.NewPCG(seed, 37)).Perm(8)
	if fastest {
		slices.SortFunc(order, func(i, j int) int {
			return cmp.Compare(p.Cells[0][i][0], p.Cells[0][j][0])
		})
	}
	for _, row := range p.Cells[9:12] {
		for _, j := range order[:6] {
			row[j] = [2]float64{10, 256 * 1024}
		}
	}
	return p
}

func TestRouteAblation(t *testing.T) {
	b, err := os.ReadFile("../../docs/evidence/design-review-20261220/panels.json")
	if err != nil {
		t.Fatal(err)
	}
	var panels map[string]routePanel
	if err = json.Unmarshal(b, &panels); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		compare := func(name string, runs uint64, input func(uint64) routePanel, synthetic bool) {
			var current, simple, uniform, greedy, near, minimum, single routeTotals
			var changed int
			var sum, squares float64
			for seed := uint64(1); seed <= runs; seed++ {
				p := input(seed)
				before := simple.late - current.late
				x := p.run(t, seed, "current", &current)
				y := p.run(t, seed, "EWMA", &simple)
				p.run(t, seed, "uniform", &uniform)
				if !synthetic {
					p.run(t, seed, "load0", &greedy)
					p.run(t, seed, "near", &near)
					p.run(t, seed, "minimum", &minimum)
					p.run(t, seed, "single-price", &single)
				}
				diff := 1000 * (simple.late - current.late - before) / float64(len(x))
				sum += diff
				squares += diff * diff
				for i := range x {
					if x[i] != y[i] {
						changed++
					}
				}
			}
			if current.count != simple.count || changed == 0 {
				t.Fatal("ineffective comparison", name)
			}
			t.Logf("%s differing first choices %d/%d", name, changed, current.count)
			current.report(t, name, "current")
			simple.report(t, name, "EWMA")
			uniform.report(t, name, "uniform")
			if !synthetic {
				greedy.report(t, name, "pure-EWMA")
				near.report(t, name, "near-EWMA")
				minimum.report(t, name, "minimum")
				single.report(t, name, "single-price")
			}
			// Repeated draws from fixed network observations are not independent sessions.
			if synthetic {
				n := float64(runs)
				margin := 1.96 * math.Sqrt((squares-sum*sum/n)/(n*(n-1)))
				t.Logf("%s EWMA-current mean late ms %.1f [%.1f,%.1f], blocks 9-12 cumulative late ms current/EWMA/uniform %.1f/%.1f/%.1f",
					name, sum/n, sum/n-margin, sum/n+margin, current.early*1000/n, simple.early*1000/n, uniform.early*1000/n)
			}
		}
		for _, name := range []string{"http-samples", "http-followup", "http-grid-winners"} {
			compare(name, 256, func(uint64) routePanel { return panels[name] }, false)
		}
		for _, slow := range []int{0, 3, 24} {
			compare(fmt.Sprintf("slow-%d", slow), 128, func(seed uint64) routePanel { return syntheticRoutes(seed, slow, false) }, true)
		}
		compare("outage-fast", 128, func(seed uint64) routePanel { return outageRoutes(seed, true) }, true)
		compare("outage-random", 128, func(seed uint64) routePanel { return outageRoutes(seed, false) }, true)
	})
}
