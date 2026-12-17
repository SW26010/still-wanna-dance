package cacheproxy

import (
	"math"
	"testing"
	"time"
)

func TestRouteRecheckUsesOnlySurplusTime(t *testing.T) {
	// Equal estimates, one promising observation. One attempt costs two seconds.
	share := func(slack, seconds, n float64, busy int) float64 {
		t.Helper()
		c := routePolicyCandidate{observations: n, active: busy,
			outcomes: routeOutcomes{success: [8]float64{1: 1}, seconds: [8]float64{1: 2}}}
		routes := []routePolicyCandidate{c, c}
		routes[0].lastBlock = seconds
		applyRoutePolicy(routes, slack, true)
		if sum := routes[0].probability + routes[1].probability; math.Abs(sum-1) > 1e-12 || math.IsNaN(sum) {
			t.Fatalf("probabilities sum to %g", sum)
		}
		return routes[0].probability
	}
	for _, tc := range []struct {
		slack, seconds, observations float64
		active                       int
	}{
		{0, 1, 1, 0}, {1, 1, 1, 0}, {2, 1, 1, 0}, // No surplus time.
		{4, 1, 1, 1},               // Busy.
		{4, 2, 1, 0}, {4, 3, 1, 0}, // No lead.
		{4, 0, 1, 0}, {4, 1, 0, 0}, // Missing block or evidence.
	} {
		if p := share(tc.slack, tc.seconds, tc.observations, tc.active); p != .5 {
			t.Fatalf("%+v: got %g, want equal shares", tc, p)
		}
	}
	// Half the time is spare. A block twice as fast with one observation
	// multiplies delivery by 5/4, so the first IP gets 5/9 of delivery.
	p := share(4, 1, 1, 0)
	if want := .99*5/9 + .01/2; math.Abs(p-want) > 1e-12 {
		t.Fatalf("share %g, want %g", p, want)
	}
	moreEvidence, slower, unbounded := share(4, 1, 5, 0), share(4, 1.5, 1, 0), share(math.Inf(1), 1, 1, 0)
	if moreEvidence >= p || slower >= p || unbounded <= p {
		t.Fatalf("share %g, more evidence %g, slower %g, no deadline %g", p, moreEvidence, slower, unbounded)
	}
}

func TestRouteRecheckBusyNearPeer(t *testing.T) {
	host := routeOutcomes{success: [8]float64{1: 1}, seconds: [8]float64{1: 1.0025}}
	a := make([]routePolicyCandidate, 1000)
	for i := range a {
		own := host
		d := 1.0025
		if i < 2 {
			d = .995
			if i == 0 {
				d = .99
			}
			own = routeOutcomes{success: [8]float64{0: 1}, seconds: [8]float64{0: d}}
		}
		a[i] = routePolicyCandidate{outcomes: own.withPrior(&host, individualPriorWeight), lastBlock: d, observations: 1}
	}
	a[0].active = 1
	applyRoutePolicy(a, 100, true)
	// All routes meet the deadline, so an idle route starts at weight 1.
	if a[1].delivery <= 1 {
		t.Fatalf("idle peer delivery weight %g, want a recheck bonus above 1", a[1].delivery)
	}
	if a[0].probability >= a[1].probability {
		t.Fatalf("busy %g, idle %g", a[0].probability, a[1].probability)
	}
}

func TestRouteRecheckFullBlockValidity(t *testing.T) {
	h := NewDownloadRoutes(true, "")
	key := routeKey{"media.example", "192.0.2.1"}
	h.record(key, "download", DefaultBlockSize, false, time.Second)
	e := h.entries[key]
	now := e.BlockAt
	h.record(key, "download", DefaultBlockSize/2, false, time.Millisecond)
	if d := e.policyCandidate(routeOutcomes{}, e.ObservedAt).lastBlock; d != 1 {
		t.Fatalf("last full block after short tail: %gs, want 1s", d)
	}
	if d := e.policyCandidate(routeOutcomes{}, now.Add(routeLifetime)).lastBlock; d != 0 {
		t.Fatalf("expired block still eligible: %gs", d)
	}
	h.record(key, "download", 0, true, time.Second)
	if d := e.policyCandidate(routeOutcomes{}, e.ObservedAt).lastBlock; d != 0 {
		t.Fatalf("failed route still eligible: %gs", d)
	}
}

func TestRouteRecheckRespectsDeliveryWeight(t *testing.T) {
	// Even if every other IP was once fast, a small delivery probability
	// stays small. Here, half the time is spare and there is one observation.
	weight := func(last float64) float64 {
		a := make([]routePolicyCandidate, 1000)
		for i := range a {
			c := &a[i]
			c.observations = 1
			c.outcomes = routeOutcomes{success: [8]float64{2: 1}, seconds: [8]float64{2: 3}}
			c.lastBlock = last
		}
		a[0] = routePolicyCandidate{observations: 1, outcomes: routeOutcomes{success: [8]float64{0: 1}, seconds: [8]float64{0: 1}}}
		applyRoutePolicy(a, 2, true)
		return a[1].probability
	}
	before, after := weight(0), weight(.1)
	if after <= before || after > 1.5*before {
		t.Fatalf("before %g, after %g", before, after)
	}
}
