package cacheproxy

import (
	"math"
	"slices"
	"time"
)

// Successful 1 MiB transfers retain their count and elapsed seconds within
// fixed time bands. Failed transfers retain count, elapsed seconds and the
// actual body bytes discarded, in MiB. Each component is an additive weight.
type routeOutcomes struct {
	success, seconds                   [8]float64
	failures, failureSeconds, wasteMiB float64
}

var successLimits = [...]time.Duration{
	time.Second, 2 * time.Second, 4 * time.Second, 6 * time.Second,
	10 * time.Second, 20 * time.Second, 30 * time.Second,
}

var coldRoute = routeOutcomes{
	success: [8]float64{1: .5}, seconds: [8]float64{1: 1},
	failures: .5, failureSeconds: 5, wasteMiB: .25,
}

const (
	environmentHalfLife    = 2 * time.Minute
	individualHalfLife     = 24 * time.Hour
	environmentPriorWeight = 4.
	individualPriorWeight  = 4.
)

func (v *routeOutcomes) mass() float64 {
	n := v.failures
	for _, count := range v.success {
		n += count
	}
	return n
}

func (v *routeOutcomes) scale(weight float64) {
	for i := range v.success {
		v.success[i] *= weight
		v.seconds[i] *= weight
	}
	v.failures *= weight
	v.failureSeconds *= weight
	v.wasteMiB *= weight
}

func (v *routeOutcomes) add(other *routeOutcomes, weight float64) {
	for i := range v.success {
		v.success[i] += weight * other.success[i]
		v.seconds[i] += weight * other.seconds[i]
	}
	v.failures += weight * other.failures
	v.failureSeconds += weight * other.failureSeconds
	v.wasteMiB += weight * other.wasteMiB
}

// The environment prior uses only other IPs at the same host. Independent
// decay and subtraction can differ by a few floating-point ulps.
func (v routeOutcomes) without(other *routeOutcomes) routeOutcomes {
	for i := range v.success {
		v.success[i] = max(0, v.success[i]-other.success[i])
		v.seconds[i] = max(0, v.seconds[i]-other.seconds[i])
	}
	v.failures = max(0, v.failures-other.failures)
	v.failureSeconds = max(0, v.failureSeconds-other.failureSeconds)
	v.wasteMiB = max(0, v.wasteMiB-other.wasteMiB)
	return v
}

func (v routeOutcomes) withPrior(prior *routeOutcomes, strength float64) routeOutcomes {
	weight := 1 / (v.mass() + strength)
	v.add(prior, strength)
	v.scale(weight)
	return v
}

func evidenceWeight(age, halfLife time.Duration) float64 {
	if age <= 0 {
		return 1
	}
	return math.Exp2(-float64(age) / float64(halfLife))
}

type routeEvidence struct {
	at          time.Time
	recent, own routeOutcomes
}

// The aggregate makes each host snapshot O(1). Its contributing routes are
// exactly the entries with evidence in the existing bounded route history.
type hostEvidence struct {
	at     time.Time
	recent routeOutcomes
	routes int
}

func (h *DownloadRoutes) policyEnvironment(host string, now time.Time) routeOutcomes {
	var env routeOutcomes
	if item := h.policyHosts[host]; item != nil {
		env = item.recent
		env.scale(evidenceWeight(now.Sub(item.at), environmentHalfLife))
	}
	return env
}

// The caller holds DownloadRoutes.mu, including when reserving the eventual
// selection. Unknown candidates can share the same estimate.
func (e *routeEntry) policyCandidate(env routeOutcomes, now time.Time) routePolicyCandidate {
	var c routePolicyCandidate
	var own routeOutcomes
	if e != nil {
		c.active = e.inFlight
		if !e.Failed && e.measured(now) {
			c.lastBlock = e.BlockDuration.Seconds()
		}
		if p := e.policy; p != nil {
			age := now.Sub(p.at)
			c.recent = p.recent
			c.recent.scale(evidenceWeight(age, environmentHalfLife))
			env = env.without(&c.recent)
			own = p.own
			own.scale(evidenceWeight(age, individualHalfLife))
		}
	}
	prior := env.withPrior(&coldRoute, environmentPriorWeight)
	c.observations = own.mass()
	c.outcomes = own.withPrior(&prior, individualPriorWeight)
	return c
}

// All additions are anchored at now. On startup a persisted success keeps its
// original BlockAt, even if the saved rows were written in arbitrary order.
func (h *DownloadRoutes) observePolicy(k routeKey, e *routeEntry, at, now time.Time, elapsed time.Duration, failed bool, bodyBytes int64) {
	var sample routeOutcomes
	if failed {
		sample.failures, sample.failureSeconds = 1, elapsed.Seconds()
		sample.wasteMiB = float64(bodyBytes) / (1 << 20)
	} else {
		bin, _ := slices.BinarySearch(successLimits[:], elapsed)
		sample.success[bin], sample.seconds[bin] = 1, elapsed.Seconds()
	}
	if h.policyHosts == nil {
		h.policyHosts = make(map[string]*hostEvidence)
	}
	env := h.policyHosts[k.host]
	if env == nil {
		env = &hostEvidence{at: now}
		h.policyHosts[k.host] = env
	}
	if e.policy == nil {
		e.policy = &routeEvidence{at: now}
		env.routes++
	}
	p := e.policy
	ownWeight := evidenceWeight(now.Sub(at), individualHalfLife)
	shortWeight := evidenceWeight(now.Sub(at), environmentHalfLife)
	p.own.scale(evidenceWeight(now.Sub(p.at), individualHalfLife))
	p.recent.scale(evidenceWeight(now.Sub(p.at), environmentHalfLife))
	env.recent.scale(evidenceWeight(now.Sub(env.at), environmentHalfLife))
	p.own.add(&sample, ownWeight)
	p.recent.add(&sample, shortWeight)
	env.recent.add(&sample, shortWeight)
	p.at, env.at = now, now
}

func (h *DownloadRoutes) forgetPolicy(k routeKey, e *routeEntry, now time.Time) {
	p := e.policy
	if p == nil {
		return
	}
	// Renewing DNS leases during eligibility selection can evict an entry
	// already seen in that pass. Its own evidence must leave with the host's.
	e.policy = nil
	env := h.policyHosts[k.host]
	env.routes--
	if env.routes == 0 {
		delete(h.policyHosts, k.host)
		return
	}
	removed := p.recent
	removed.scale(evidenceWeight(now.Sub(p.at), environmentHalfLife))
	env.recent = h.policyEnvironment(k.host, now).without(&removed)
	env.at = now
}
