package upstreamrequest

import (
	"math"
	"strconv"
	"testing"
)

func TestProbeWeightsCombineRelativeSpeeds(t *testing.T) {
	ips := []string{"a", "b", "c", "d"}
	if got := ProbeWeights(ips, nil, ProbeSpeeds{"outside": 100}); got != nil {
		t.Fatalf("unmatched hints changed exploration: %v", got)
	}
	// a gets 1.5 votes for the first operation and 1 for the second.
	// The two sets of speeds use different units.
	got := ProbeWeights(ips, ProbeSpeeds{"a": 3, "b": 1, "outside": 100}, ProbeSpeeds{"a": .01, "c": .01})
	for ip, want := range map[string]float64{"a": 1.75, "b": .75, "c": 1, "d": .5} {
		if got[ip] != want {
			t.Fatalf("weight for %s = %g, want %g", ip, got[ip], want)
		}
	}
}

func TestSparseProbeHintsPreserveExploration(t *testing.T) {
	ips := make([]string, 1000)
	for i := range ips {
		ips[i] = strconv.Itoa(i)
	}
	weights := ProbeWeights(ips, ProbeSpeeds{"0": 10})
	var total float64
	for _, w := range weights {
		total += w
	}
	if math.Abs(total-1000) > 1e-9 || weights["0"] != 2*weights["1"] {
		t.Fatalf("total %g, suggested %g, unobserved %g", total, weights["0"], weights["1"])
	}
}
