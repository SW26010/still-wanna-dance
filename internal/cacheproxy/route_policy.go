package cacheproxy

import (
	"math"
	"slices"
)

// Times are seconds, waste is MiB, and the loss is measured in equivalent
// seconds. An unmet deadline accumulates w + w²/20 up to 30 seconds; a block
// still missing then costs another 15. These are the video trial's prices.
const (
	routeWaitHorizon    = 30.
	routeWaitCurvature  = 1. / 20
	routeFailurePrice   = 15.
	routeWastePrice     = 1. // Equivalent seconds per discarded MiB.
	routeTerminalLoss   = routeWaitHorizon + routeWaitCurvature*routeWaitHorizon*routeWaitHorizon + routeFailurePrice
	routeHalfWidth      = 0.25
	routeMinService     = 0.05
	minRouteExploration = 0.01
	maxRouteExploration = 0.20
	routeDiversity      = 2. // Asymptotic preference for an idle path over a busy one.
	routeRecheckWeight  = 2. // At one effective observation, a recheck can at most double delivery weight.
	routeTemperature    = 4. // Base temperature ranges from 1/T to T.
)

type routePolicyCandidate struct {
	outcomes, recent  routeOutcomes // Predictive distribution and recent raw observations.
	observations      float64       // Effective number of this IP's own observations.
	active            int
	lastBlock         float64 // Seconds for the last valid full block, or zero.
	loss, probability float64

	service, failureTime, retryWeight float64
	delivery, exploration             float64
}

// Each occupied duration bin is uniform around its measured mean, so moving
// need-by across a bin edge changes the predicted loss and on-time chance smoothly.
type deliveryInterval struct{ lo, hi float64 }

func deliveryAround(seconds float64) deliveryInterval {
	return deliveryInterval{max(0., seconds-routeHalfWidth), seconds + routeHalfWidth}
}

func (d deliveryInterval) by(slack float64) float64 {
	return min(1., max(0., (slack-d.lo)/(d.hi-d.lo)))
}

func (d deliveryInterval) loss(slack float64) float64 {
	if d.hi <= slack {
		return 0
	}
	if d.lo >= slack+routeWaitHorizon {
		return routeTerminalLoss
	}
	left, right := max(0., d.lo-slack), min(routeWaitHorizon, d.hi-slack)
	area := (right - left) * ((left+right)/2 + routeWaitCurvature*(left*left+left*right+right*right)/3)
	undelivered := max(0., d.hi-slack-routeWaitHorizon)
	return (area + undelivered*routeTerminalLoss) / (d.hi - d.lo)
}

// Utility halves every service interval after need-by.
func (d deliveryInterval) utility(slack, service float64) float64 {
	if d.hi <= slack {
		return 1
	}
	rate := math.Ln2 / service
	start := max(d.lo, slack)
	onTime := max(0., start-d.lo)
	late := math.Exp(-rate*(start-slack)) * -math.Expm1(-rate*(d.hi-start)) / rate
	return (onTime + late) / (d.hi - d.lo)
}

func (o *routeOutcomes) singleLoss(slack float64) float64 {
	total := o.failures*routeTerminalLoss + routeWastePrice*o.wasteMiB
	for i, p := range o.success {
		if p > 0 {
			total += p * deliveryAround(o.seconds[i]/p).loss(slack)
		}
	}
	return total
}

func (o *routeOutcomes) totalUtility(slack, service float64) float64 {
	var utility float64
	for i, n := range o.success {
		if n > 0 {
			utility += n * deliveryAround(o.seconds[i]/n).utility(slack, service)
		}
	}
	return utility
}

// The prediction counts as one observation, so an idle route keeps its
// estimated utility. Recent failures add mass with zero utility.
func (c *routePolicyCandidate) confidence(slack, service float64) float64 {
	predicted := c.outcomes.totalUtility(slack, service)
	return (predicted + c.recent.totalUtility(slack, service)) / (1 + c.recent.mass())
}

// applyRoutePolicy scores eligible routes for the same complete block and sets
// their normalized selection probabilities. +Inf slack means no deadline. A
// retry models one further attempt on a different eligible route after failure.
func applyRoutePolicy(routes []routePolicyCandidate, slack float64, retry bool) (temperature, exploration float64) {
	if len(routes) == 0 {
		return 1, 0
	}
	minService, bestOnTime := math.Inf(1), 0.
	for i := range routes {
		c := &routes[i]
		o := &c.outcomes
		c.loss = o.singleLoss(slack)
		service, onTime := o.failureSeconds, 0.
		for j, p := range o.success {
			if p > 0 {
				service += o.seconds[j]
				onTime += p * deliveryAround(o.seconds[j]/p).by(slack)
			}
		}
		c.service = max(routeMinService, service)
		minService = min(minService, c.service)
		bestOnTime = max(bestOnTime, onTime)
		c.failureTime, c.retryWeight = 0, 0
		if retry && len(routes) > 1 && o.failures > 0 {
			c.failureTime = o.failureSeconds / o.failures
			c.retryWeight = o.failures * deliveryAround(c.failureTime).by(slack+routeWaitHorizon)
		}
	}
	if retry && len(routes) > 1 {
		priceRouteRetries(routes, slack)
	}
	return distributeRouteTraffic(routes, slack, minService, bestOnTime)
}

// Both distributions use the same concurrency preference. Delivery favors
// low expected loss; exploration favors inexpensive, poorly observed routes.
func distributeRouteTraffic(routes []routePolicyCandidate, slack, minService, bestOnTime float64) (temperature, exploration float64) {
	bestLoss := math.Inf(1)
	for i := range routes {
		bestLoss = min(bestLoss, routes[i].loss)
	}
	// Assess the leaders at full confidence (the minimum base temperature).
	// Distant alternatives then have little influence on how much to trust them.
	const minTemperature = 1 / routeTemperature
	var weights, confidence float64
	for i := range routes {
		c := &routes[i]
		w := math.Exp((bestLoss - c.loss) / minTemperature)
		weights += w
		confidence += w * c.confidence(max(0., slack), minService)
	}
	temperature = math.Pow(routeTemperature, 1-2*confidence/weights)
	room := 1.
	if !math.IsInf(slack, 1) {
		positive := max(0., slack)
		room = positive / (positive + minService)
	}
	// A large pool can outweigh a few fast routes by sheer number. With
	// little time left, account for each doubling beyond a two-route pool.
	extraBits := (1 - room) * (math.Log2(float64(max(2, len(routes)))) - 1)
	exploration = minRouteExploration + (maxRouteExploration-minRouteExploration)*room*(1-bestOnTime)
	// Leave time for one estimated attempt before encouraging rechecks.
	recheck := 0.
	if slack > minService {
		recheck = routeRecheckWeight * (1 - minService/slack)
	}
	var deliverySum, explorationSum float64
	for i := range routes {
		c := &routes[i]
		active := float64(c.active)
		diversity := math.Pow(routeDiversity, -active/(1+active))
		// Phase in the pool penalty over the same loss scale used to assess
		// leaders, so an idle near-peer can still beat a busy leader.
		gap := c.loss - bestLoss
		scale := 1 + extraBits*min(1, gap/minTemperature)
		c.delivery = diversity * math.Exp(-gap/temperature*scale)
		// An in-flight request already provides a chance to learn. Scale the
		// idle route's delivery weight so a poor fit stays unlikely.
		if recheck > 0 && c.active == 0 && c.lastBlock > 0 && c.lastBlock < minService && c.observations > 0 {
			lead := 1 - c.lastBlock/minService
			c.delivery *= 1 + recheck*lead/(1+c.observations)
		}
		c.exploration = diversity / (math.Sqrt(1+c.observations) * c.service)
		deliverySum += c.delivery
		explorationSum += c.exploration
	}
	for i := range routes {
		c := &routes[i]
		c.probability = (1-exploration)*c.delivery/deliverySum + exploration*c.exploration/explorationSum
	}
	return temperature, exploration
}

// Track both best candidates because a failed first choice cannot also be its own backup.
type backupQuote struct {
	route int
	loss  float64
}
type backupPair struct{ first, second backupQuote }

func bestBackups(routes []routePolicyCandidate, slack float64) backupPair {
	empty := backupQuote{-1, math.Inf(1)}
	pair := backupPair{empty, empty}
	for i := range routes {
		quote := backupQuote{i, routes[i].outcomes.singleLoss(slack)}
		if quote.loss < pair.first.loss {
			pair = backupPair{quote, pair.first}
		} else if quote.loss < pair.second.loss {
			pair.second = quote
		}
	}
	return pair
}

func (p backupPair) excluding(primary int) backupQuote {
	if p.first.route == primary {
		return p.second
	}
	return p.first
}

// Price the best backup at the first route's predicted failure time. Equal
// times share one scan. For a large heterogeneous pool, linearly interpolate
// the minimum losses at neighboring sampled times. The time grid depends only
// on observations, so need-by and ties between best backups stay continuous.
func priceRouteRetries(routes []routePolicyCandidate, slack float64) {
	const maxBackupTimes = 24
	var local [maxBackupTimes]float64
	times := local[:0]
	if math.IsInf(slack, 1) {
		times = append(times, 0) // With no deadline all backup start times have the same price.
	} else {
		priorTime := -1.
		for i := range routes {
			c := &routes[i]
			// Unobserved IPs share one host prior. Its identical failure
			// time needs just one point in the backup grid.
			if c.observations == 0 {
				if c.failureTime == priorTime {
					continue
				}
				if priorTime < 0 {
					priorTime = c.failureTime
				}
			}
			if len(times) == cap(times) {
				times = slices.Grow(times, len(routes)-len(times))
			}
			times = append(times, c.failureTime)
		}
		slices.Sort(times)
	}
	var moments [maxBackupTimes]float64
	var backups [maxBackupTimes]backupPair
	positions := min(len(times), maxBackupTimes)
	n := 0
	for i := range positions {
		// Include multiplicity when finding quantiles. Two nearby failure
		// times becoming exactly equal must not move all the other grid points.
		moment := times[i*(len(times)-1)/max(1, positions-1)]
		if n == 0 || moments[n-1] != moment {
			moments[n] = moment
			backups[n] = bestBackups(routes, slack-moment)
			n++
		}
	}
	for i := range routes {
		c := &routes[i]
		if c.retryWeight == 0 {
			continue
		}
		j, exact := 0, true
		if n > 1 {
			j, exact = slices.BinarySearch(moments[:n], c.failureTime)
		}
		backup := backups[j].excluding(i)
		cost := backup.loss
		if !exact {
			prev := backups[j-1].excluding(i)
			fraction := (c.failureTime - moments[j-1]) / (moments[j] - moments[j-1])
			cost = prev.loss + fraction*(cost-prev.loss)
		}
		c.loss += c.retryWeight * (cost - routeTerminalLoss)
	}
}

// draw is uniform in [0,1). The last outcome also covers rounding at the upper endpoint.
func routePolicyDraw(routes []routePolicyCandidate, draw float64) int {
	for i := range routes {
		draw -= routes[i].probability
		if draw < 0 {
			return i
		}
	}
	return len(routes) - 1
}
