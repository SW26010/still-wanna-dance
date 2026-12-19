package cacheproxy

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// Independent reference values with no exploration floor. The 1.2s case
// puts the runner-up within the leader scale.
func TestRoutePolicyMatchesReferenceDistribution(t *testing.T) {
	routes := []routePolicyCandidate{
		{outcomes: routeOutcomes{Success: [8]float64{0: .85, 4: .05}, Seconds: [8]float64{0: .85 * .7, 4: .05 * 7},
			Failures: .1, FailureSeconds: 1.2, WasteMiB: .03},
			recent: routeOutcomes{Success: [8]float64{0: 1}, Seconds: [8]float64{0: .8}}, observations: 4, active: 2},
		{outcomes: routeOutcomes{Success: [8]float64{2: .66, 4: .3}, Seconds: [8]float64{2: .66 * 2.2, 4: .3 * 7},
			Failures: .04, FailureSeconds: .08, WasteMiB: .01},
			recent: routeOutcomes{Success: [8]float64{0: 1}, Seconds: [8]float64{0: .7}, Failures: 1}, observations: 8},
		{outcomes: routeOutcomes{Success: [8]float64{3: .27, 5: .03}, Seconds: [8]float64{3: .27 * 4.1, 5: .03 * 16},
			Failures: .70, FailureSeconds: 5.6, WasteMiB: .25}, active: 3},
	}
	for _, tc := range []struct {
		slack float64
		retry bool
		temp  float64
		p     [3]float64
	}{
		{0, true, .5548637841563719, [3]float64{.8447378678023902, .1552621321976098, 7.42308747155459e-17}},
		{1.2, true, .4388968370161842, [3]float64{.5279687218961783, .46912005147209485, .002911226631726889}},
		{2, true, .7558140908895642, [3]float64{.20837448946202153, .7877099272035637, .003915583334414723}},
		{8, false, .6536846233945061, [3]float64{.002765325588531613, .9955282087268945, .0017064656845739228}},
		{8, true, .6462500381126808, [3]float64{.09206923322342374, .906203854677538, .001726912099038485}},
		{math.Inf(1), true, .4403996639304722, [3]float64{.37572594015308425, .6205509521543677, .003723107692547977}},
	} {
		temp, _ := applyRoutePolicy(routes, tc.slack, tc.retry)
		if math.Abs(temp-tc.temp) > 1e-12 {
			t.Fatalf("slack %v retry %v: temperature %.16g, want %.16g", tc.slack, tc.retry, temp, tc.temp)
		}
		for i := range routes {
			if math.Abs(routes[i].probability-tc.p[i]) > 1e-12 {
				t.Fatalf("slack %v retry %v: route %d probability %.16g, want %.16g", tc.slack, tc.retry, i, routes[i].probability, tc.p[i])
			}
		}
	}
}

func TestRoutePolicyColdAndConcurrentDraws(t *testing.T) {
	routes := make([]routePolicyCandidate, 1000)
	for i := range routes {
		routes[i].outcomes = coldRoute
	}
	_, explore := applyRoutePolicy(routes, 0, true)
	if explore != 0 {
		t.Fatalf("blocking exploration %g", explore)
	}
	for i := range routes {
		if math.Abs(routes[i].probability-.001) > 1e-14 || routePolicyDraw(routes, (float64(i)+.5)/1000) != i {
			t.Fatalf("cold route %d, p=%g", i, routes[i].probability)
		}
	}
	// The cold prior needs six seconds on average and cannot meet a 1 ms deadline.
	if _, tiny := applyRoutePolicy(routes, .001, true); math.Abs(tiny-.20/6001) > 1e-12 {
		t.Fatalf("exploration with 1 ms of slack: %g", tiny)
	}
	routes[0].active = 10
	_, explore = applyRoutePolicy(routes, math.Inf(1), true)
	if routes[0].probability >= routes[1].probability || explore <= 0 {
		t.Fatalf("busy p=%g idle p=%g unbounded exploration=%g", routes[0].probability, routes[1].probability, explore)
	}
}

func TestRoutePolicyUrgentDeliveryInLargePool(t *testing.T) {
	// Each IP has one full-block success against the same host history.
	// A small group took one second, the rest took three.
	const leaders = 16
	host := routeOutcomes{Success: [8]float64{2: 1}, Seconds: [8]float64{2: 3}}
	routes := make([]routePolicyCandidate, 1000)
	for i := range routes {
		own := host
		if i < leaders {
			own = routeOutcomes{Success: [8]float64{0: 1}, Seconds: [8]float64{0: 1}}
		}
		routes[i] = routePolicyCandidate{outcomes: own.withPrior(&host, individualPriorWeight), observations: 1}
	}
	share := func(slack float64) float64 {
		applyRoutePolicy(routes, slack, true)
		var p float64
		for _, c := range routes[:leaders] {
			p += c.probability
		}
		return p
	}
	urgent, waiting, unbounded := share(0), share(1), share(math.Inf(1))
	if urgent <= .5 || urgent <= waiting || waiting <= unbounded {
		t.Fatalf("fast group probability at zero, one second, no deadline: %g, %g, %g", urgent, waiting, unbounded)
	}

	// A slight edge should win when idle and yield to a close peer when busy.
	fast := routeOutcomes{Success: [8]float64{0: 1}, Seconds: [8]float64{0: .8}}
	routes[0].outcomes = fast.withPrior(&host, individualPriorWeight)
	applyRoutePolicy(routes, 0, true)
	if routes[0].probability <= routes[1].probability {
		t.Fatalf("idle leader p=%g, runner-up p=%g", routes[0].probability, routes[1].probability)
	}
	routes[0].active = 1
	applyRoutePolicy(routes, 0, true)
	if routes[0].probability >= routes[1].probability {
		t.Fatalf("busy leader p=%g, idle runner-up p=%g", routes[0].probability, routes[1].probability)
	}
}

func TestRoutePolicyStaysContinuousAtBackupCrossings(t *testing.T) {
	// Route A is reliable but slow. Route B is quicker when successful. Their
	// backup losses tie and exchange ranks as more time to deliver is available.
	routes := make([]routePolicyCandidate, 73)
	routes[0].outcomes = routeOutcomes{Success: [8]float64{5: 1}, Seconds: [8]float64{5: 15}}
	routes[1].outcomes = routeOutcomes{Success: [8]float64{0: .85}, Seconds: [8]float64{0: .85 * .25}, Failures: .15, FailureSeconds: .15 * .5}
	for i := 2; i < len(routes); i++ {
		routes[i].outcomes = routeOutcomes{Failures: 1, FailureSeconds: float64(i) / 2}
	}
	lo, hi := 0., 15.
	for range 50 {
		mid := (lo + hi) / 2
		if routes[0].outcomes.singleLoss(mid) > routes[1].outcomes.singleLoss(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	const epsilon = 1e-9
	compare := func(left, right []routePolicyCandidate, leftSlack, rightSlack float64) {
		t.Helper()
		applyRoutePolicy(left, leftSlack, true)
		applyRoutePolicy(right, rightSlack, true)
		for i := range left {
			if math.Abs(left[i].loss-right[i].loss) > 1e-6 || math.Abs(left[i].probability-right[i].probability) > 1e-6 {
				t.Fatalf("route %d jumped at slack %.12g: losses %.12g/%.12g probabilities %.12g/%.12g",
					i, leftSlack, left[i].loss, right[i].loss, left[i].probability, right[i].probability)
			}
		}
	}
	// Cross both a rank reversal at a quantile and a first failure moving
	// just inside the 30-second retry horizon.
	for _, slack := range []float64{hi + 9*0.5, 35 - routeWaitHorizon - routeHalfWidth} {
		compare(slices.Clone(routes), slices.Clone(routes), slack-epsilon, slack+epsilon)
	}
	// Splitting two tied failure-time observations keeps all quantiles stable.
	routes[31].outcomes.FailureSeconds = routes[32].outcomes.FailureSeconds
	split := slices.Clone(routes)
	split[31].outcomes.FailureSeconds += epsilon
	compare(routes, split, 14, 14)
}

func TestRoutePolicyExplorationWhenAnObservedRouteMeetsNeed(t *testing.T) {
	routes := make([]routePolicyCandidate, 1000)
	for i := range routes {
		routes[i].outcomes = coldRoute
	}
	_, cold := applyRoutePolicy(routes, 5, true)
	routes[0].outcomes = routeOutcomes{Success: [8]float64{0: 1}, Seconds: [8]float64{0: .7}}
	_, sparse := applyRoutePolicy(routes[:2], 5, true)
	_, large := applyRoutePolicy(routes, 5, true)
	if cold <= large || large != 0 || sparse != large {
		t.Fatalf("exploration all cold=%g, observed healthy with one unknown=%g, with 999 unknown=%g", cold, sparse, large)
	}
}

func variedPolicyRoutes(n int, seed uint64) []routePolicyCandidate {
	rng := rand.New(rand.NewPCG(seed, 19))
	routes := make([]routePolicyCandidate, n)
	bands := [...]float64{.65, 1.5, 3., 5., 8., 15., 25., 36.}
	for i := range routes {
		c := &routes[i]
		c.active = rng.IntN(5)
		c.observations = 10 * rng.Float64()
		o := &c.outcomes
		o.Failures = .01 + .89*rng.Float64()
		o.FailureSeconds = o.Failures * (.1 + 40*rng.Float64())
		o.WasteMiB = o.Failures * rng.Float64()
		var mass float64
		for j := range o.Success {
			o.Success[j] = rng.Float64()
			mass += o.Success[j]
		}
		for j := range o.Success {
			o.Success[j] *= (1 - o.Failures) / mass
			o.Seconds[j] = o.Success[j] * (bands[j] + rng.Float64()*.5 - .25)
		}
	}
	return routes
}

// Compare the bounded search with independently pricing every ordered pair.
// The first three pools give every route its own failure time and eight
// occupied success bands. The last pool has only eight measured routes.
func TestRoutePolicyLargePoolBackupError(t *testing.T) {
	var maxLossError, maxProbabilityDistance float64
	for _, seed := range []uint64{13, 31, 164, 914} {
		routes := variedPolicyRoutes(250, seed)
		if seed == 914 {
			for i := 8; i < len(routes); i++ {
				routes[i] = routePolicyCandidate{outcomes: coldRoute}
			}
		}
		for _, slack := range []float64{0, 2, 8, 20, 45, math.Inf(1)} {
			applyRoutePolicy(routes, slack, true)
			exact := slices.Clone(routes)
			minService, bestOnTime := math.Inf(1), 0.
			for i := range exact {
				c := &exact[i]
				loss := c.outcomes.singleLoss(slack)
				if c.retryWeight > 0 {
					best := math.Inf(1)
					for j := range exact {
						if i != j {
							best = min(best, exact[j].outcomes.singleLoss(slack-c.failureTime))
						}
					}
					loss += c.retryWeight * (best - routeTerminalLoss)
				}
				lossError := math.Abs(c.loss - loss)
				if seed == 914 && lossError > 1e-10 {
					t.Fatalf("eight measured routes and one shared cold prior must be exact; route %d error %g", i, lossError)
				}
				maxLossError = max(maxLossError, lossError)
				c.loss = loss
				minService = min(minService, c.service)
				var onTime float64
				for j, p := range c.outcomes.Success {
					if p > 0 {
						onTime += p * deliveryAround(c.outcomes.Seconds[j]/p).by(slack)
					}
				}
				bestOnTime = max(bestOnTime, onTime)
			}
			distributeRouteTraffic(exact, slack, minService, bestOnTime)
			var sum, distance float64
			for i := range exact {
				distance += math.Abs(routes[i].probability - exact[i].probability)
				sum += routes[i].probability
			}
			if math.Abs(sum-1) > 1e-12 {
				t.Fatalf("selection probability sums to %g", sum)
			}
			maxProbabilityDistance = max(maxProbabilityDistance, distance/2)
		}
	}
	t.Logf("250 routes, 24 dispatch states: max absolute loss error %.6g seconds, max total variation %.6g", maxLossError, maxProbabilityDistance)
	if maxProbabilityDistance > .01 {
		t.Fatal("backup approximation moved more than 1% of delivery probability")
	}
}

func BenchmarkVideoRoutePolicy(b *testing.B) {
	for _, tc := range []struct {
		name string
		n    int
		cold bool
	}{
		{"measured8", 8, false}, {"cold1000", 1000, true}, {"measured1000", 1000, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			routes := variedPolicyRoutes(tc.n, 913)
			if tc.cold {
				for i := range routes {
					routes[i] = routePolicyCandidate{outcomes: coldRoute}
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				applyRoutePolicy(routes, 2, true)
			}
		})
	}
}
