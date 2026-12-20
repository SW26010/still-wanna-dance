"""Frozen December trial, specialized to serial requests and distinct IPv4 prefixes."""
from bisect import bisect_left
from math import exp, expm1, log, sqrt
from random import Random


EDGES = (1, 2, 4, 6, 10, 20, 30)
N = len(EDGES) + 1
WIDTH = 2*N + 3  # counts and total durations of successes, then failures, failure seconds, discarded MiB
ZERO = (0.,) * WIDTH
H, FAIL, BYTE = 30., 15., 1.


def event(seconds, ok, body_bytes):
    x = list(ZERO)
    if ok:
        k = bisect_left(EDGES, seconds)
        x[k], x[N+k] = 1., seconds
    else:
        x[-3:] = [1., seconds, body_bytes / 1048576.]
    return x


COLD = tuple((a+b)/2 for a,b in zip(event(2,True,1048576),event(10,False,524288)))


class Ledger:
    def __init__(self, half):
        self.half, self.data = half, {}

    def get(self, key, now):
        item = self.data.get(key)
        if item is None:
            return ZERO
        stamp, values = item
        factor = 2. ** (-max(0., now-stamp) / self.half)
        return [v*factor for v in values]

    def add(self, key, now, outcome):
        self.data[key] = (now, [a+b for a,b in zip(self.get(key,now), outcome)])


def mass(x):
    return sum(x[:N]) + x[-3]


def posterior(samples, prior, strength):
    n = mass(samples)
    return [(s + strength*p)/(n + strength) for s,p in zip(samples,prior)]


def other(total, own):
    return [max(0.,a-b) for a,b in zip(total,own)]


def phi(w):
    w = max(0.,min(H,w))
    return w + w*w/20


HALF_WIDTH = 0.25
TERMINAL = phi(H) + FAIL


def support(center):
    return max(0.0, center - HALF_WIDTH), center + HALF_WIDTH


def cdf(lo, hi, at):
    if at <= lo:
        return 0.0
    if at >= hi:
        return 1.0
    return (at - lo) / (hi - lo)


def integrated_cost(lo, hi, slack):
    """E[phi((t-slack)+) for t <= slack+H, else terminal] on [lo, hi]."""
    # Quick paths preserve precision for unbounded and very distant deadlines.
    if hi <= slack:
        return 0.0
    if lo >= slack + H:
        return TERMINAL
    left = max(0.0, lo - slack)
    right = min(H, hi - slack)
    # Integral of x + x²/20 on [left, right], factored to avoid cancellation.
    integral = (right-left) * ((left+right)/2 + (left*left+left*right+right*right)/60)
    late = max(0.0, hi - (slack + H))
    return (integral + late * TERMINAL) / (hi - lo)


class Estimate:
    def __init__(self, x, observations):
        n = N
        self.successes = [(*support(x[n+k] / x[k]), x[k]) for k in range(n) if x[k] > 0.]
        self.fail = x[-3]
        self.fail_time = x[-2] / self.fail if self.fail else 0.0
        self.waste = x[-1]
        self.service = sum(x[n:2*n]) + x[-2]
        self.n = observations

    def success_cdf(self, slack):
        return sum(weight * cdf(lo,hi,slack) for lo,hi,weight in self.successes)

    def success_cost(self, slack, elapsed=0.):
        return sum(weight * integrated_cost(lo,hi,slack-elapsed)
                   for lo,hi,weight in self.successes)

    def one(self, slack, elapsed=0.):
        return self.success_cost(slack, elapsed) + self.fail*TERMINAL + BYTE*self.waste


LOG_TWO = log(2.0)
LOG_FOUR = log(4.0)


def timeliness(lo, hi, slack, service):
    """Average 2**(-max(0,t-slack)/service) for t uniform on [lo,hi]."""
    if hi <= slack:
        return 1.0
    rate = LOG_TWO / service
    start = max(lo, slack)
    on_time = max(0., min(hi, slack) - lo)
    late = exp(-rate*(start-slack)) * (-expm1(-rate*(hi-start))) / rate
    return (on_time + late) / (hi-lo)


def recent_confidence(observations, slack, service):
    usable = 0.0
    for index, count in enumerate(observations[:N]):
        if count > 0.:
            center = observations[N+index] / count
            usable += count * timeliness(*support(center), slack, service)
    # One neutral prior observation. Failed attempts contribute mass and zero utility.
    return (.5 + usable) / (1. + mass(observations))


class Router:
    def __init__(self, variant, seed):
        self.variant = variant
        self.random = Random(seed)
        self.env, self.recent, self.own = Ledger(120), Ledger(120), Ledger(86400)
        self.speed, self.failure, self.delay, self.until = {}, {}, {}, {}

    def observe(self, route, end, seconds, waste):
        if waste < 0:
            self.speed[route] = seconds
            self.delay[route] = 0
            self.failure.pop(route, None)
        else:
            self.failure[route] = end
            self.delay[route] = min(60, max(1, 2 * self.delay.get(route, 0)))
        self.until[route] = end + self.delay[route]
        x = event(seconds, waste < 0, waste)
        self.env.add(0, end, x)
        self.recent.add(route, end, x)
        self.own.add(route, end, x)

    def estimate(self, route, now, env):
        prior = posterior(other(env, self.recent.get(route, now)), COLD, 4)
        own = self.own.get(route, now)
        return Estimate(posterior(own, prior, 4), mass(own))

    def choose(self, routes, now, slack, retry):
        if self.variant == "baseline":
            # Always urgent, no parallel transfers, all measurements < 24 h old.
            def rank(i):
                cooling = i in self.failure and now - self.failure[i] < 60
                return cooling, self.speed.get(i, float("inf"))
            return min(routes, key=rank)

        env = self.env.get(0, now)
        estimates = [self.estimate(i, now, env) for i in routes]
        scores = []
        for e in estimates:
            fallback = TERMINAL
            if retry and len(routes) > 1:
                backup = min(b.one(slack, e.fail_time) for b in estimates if b is not e)
                fallback += cdf(*support(e.fail_time), slack + H) * (backup - TERMINAL)
            scores.append(e.success_cost(slack) + BYTE * e.waste + e.fail * fallback)

        service = max(.05, min(e.service for e in estimates))
        room = max(0, slack) / (max(0, slack) + service)
        on_time = max(e.success_cdf(slack) for e in estimates)
        explore = 0 if self.variant == "no-exploration" else .01 + .19 * room * (1 - on_time)
        best = min(scores)
        temperature = .25 if self.variant == "temperature025" else 1.
        if self.variant == "adaptive":
            weights = [exp(best - score) for score in scores]
            confidence = [recent_confidence(self.recent.get(i, now), max(0, slack), service)
                          for i in routes]
            trust = sum(w * c for w, c in zip(weights, confidence)) / sum(weights)
            temperature = exp(LOG_FOUR * (1 - 2 * trust))
        delivery = [exp((best - score) / temperature) for score in scores]
        discovery = [1 / (sqrt(1 + e.n) * max(.05, e.service)) for e in estimates]
        sd, sx = sum(delivery), sum(discovery)
        u = self.random.random()
        for i, d, x in zip(routes, delivery, discovery):
            u -= (1 - explore) * d / sd + explore * x / sx
            if u <= 0:
                return i
        return routes[-1]
