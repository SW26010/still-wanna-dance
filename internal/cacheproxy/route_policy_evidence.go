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
	Success        [8]float64 `json:"success"`
	Seconds        [8]float64 `json:"seconds"`
	Failures       float64    `json:"failures"`
	FailureSeconds float64    `json:"failureSeconds"`
	WasteMiB       float64    `json:"wasteMiB"`
}

var successLimits = [...]time.Duration{
	time.Second, 2 * time.Second, 4 * time.Second, 6 * time.Second,
	10 * time.Second, 20 * time.Second, 30 * time.Second,
}

var coldRoute = routeOutcomes{
	Success: [8]float64{1: .5}, Seconds: [8]float64{1: 1},
	Failures: .5, FailureSeconds: 5, WasteMiB: .25,
}

const (
	environmentHalfLife    = 2 * time.Minute
	individualHalfLife     = 24 * time.Hour
	environmentPriorWeight = 4.
	individualPriorWeight  = 4.
)

func (v *routeOutcomes) mass() float64 {
	n := v.Failures
	for _, count := range v.Success {
		n += count
	}
	return n
}

func (v *routeOutcomes) scale(weight float64) {
	for i := range v.Success {
		v.Success[i] *= weight
		v.Seconds[i] *= weight
	}
	v.Failures *= weight
	v.FailureSeconds *= weight
	v.WasteMiB *= weight
}

func (v *routeOutcomes) add(other *routeOutcomes, weight float64) {
	for i := range v.Success {
		v.Success[i] += weight * other.Success[i]
		v.Seconds[i] += weight * other.Seconds[i]
	}
	v.Failures += weight * other.Failures
	v.FailureSeconds += weight * other.FailureSeconds
	v.WasteMiB += weight * other.WasteMiB
}

// The environment prior uses only other IPs at the same host. Independent
// decay and subtraction can differ by a few floating-point ulps.
func (v routeOutcomes) without(other *routeOutcomes) routeOutcomes {
	for i := range v.Success {
		v.Success[i] = max(0, v.Success[i]-other.Success[i])
		v.Seconds[i] = max(0, v.Seconds[i]-other.Seconds[i])
	}
	v.Failures = max(0, v.Failures-other.Failures)
	v.FailureSeconds = max(0, v.FailureSeconds-other.FailureSeconds)
	v.WasteMiB = max(0, v.WasteMiB-other.WasteMiB)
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
	At     time.Time     `json:"at"`
	Recent routeOutcomes `json:"recent"`
	Own    routeOutcomes `json:"own"`
}

func (p *routeEvidence) fresh(now time.Time) bool {
	return p != nil && now.Sub(p.At) < routeStatsLifetime
}

// A stored distribution is anchored at its last sample. Reject invalid
// weights before they can propagate into the shared host estimate.
func (v *routeOutcomes) valid() bool {
	if v.Failures < 0 || v.FailureSeconds < 0 || v.WasteMiB < 0 || v.mass() < 1 {
		return false
	}
	for i, count := range v.Success {
		if count < 0 || v.Seconds[i] < 0 {
			return false
		}
	}
	return true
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
		if p := e.policy; p.fresh(now) {
			age := now.Sub(p.At)
			c.recent = p.Recent
			c.recent.scale(evidenceWeight(age, environmentHalfLife))
			env = env.without(&c.recent)
			own = p.Own
			own.scale(evidenceWeight(age, individualHalfLife))
		}
	}
	prior := env.withPrior(&coldRoute, environmentPriorWeight)
	c.observations = own.mass()
	c.outcomes = own.withPrior(&prior, individualPriorWeight)
	return c
}

func routeSample(at time.Time, elapsed time.Duration, failed bool, bodyBytes int64) routeEvidence {
	var sample routeOutcomes
	if failed {
		sample.Failures, sample.FailureSeconds = 1, elapsed.Seconds()
		sample.WasteMiB = float64(bodyBytes) / (1 << 20)
	} else {
		bin, _ := slices.BinarySearch(successLimits[:], elapsed)
		sample.Success[bin], sample.Seconds[bin] = 1, elapsed.Seconds()
	}
	return routeEvidence{At: at, Recent: sample, Own: sample}
}

// New samples arrive in order for each IP. A restored IP keeps its original
// clock, while all contributions to the host are aligned to the same instant.
func (h *DownloadRoutes) addPolicy(k routeKey, e *routeEntry, add routeEvidence, now time.Time) {
	if h.policyHosts == nil {
		h.policyHosts = make(map[string]*hostEvidence)
	}
	env := h.policyHosts[k.host]
	if env == nil {
		env = &hostEvidence{at: now}
		h.policyHosts[k.host] = env
	}
	env.recent.scale(evidenceWeight(now.Sub(env.at), environmentHalfLife))
	env.recent.add(&add.Recent, evidenceWeight(now.Sub(add.At), environmentHalfLife))
	env.at = now
	if e.policy == nil {
		e.policy = new(add)
		env.routes++
		return
	}
	p := e.policy
	if !p.fresh(add.At) {
		*p = add
		return
	}
	age := add.At.Sub(p.At)
	p.Own.scale(evidenceWeight(age, individualHalfLife))
	p.Recent.scale(evidenceWeight(age, environmentHalfLife))
	p.Own.add(&add.Own, 1)
	p.Recent.add(&add.Recent, 1)
	p.At = add.At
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
	removed := p.Recent
	removed.scale(evidenceWeight(now.Sub(p.At), environmentHalfLife))
	env.recent = h.policyEnvironment(k.host, now).without(&removed)
	env.at = now
}
