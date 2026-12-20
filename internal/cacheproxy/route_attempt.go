package cacheproxy

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/upstreamrequest"
)

type networkAttempt struct {
	requestTrace         upstreamrequest.RequestTrace
	mode                 string
	history              *DownloadRoutes
	parent               context.Context
	key                  routeKey
	peer                 string // ordinary direct connection; guarded by history.mu
	peerReleased         bool   // ignore late trace callbacks after release
	reserved             bool
	started              time.Time
	source               string
	sharedSampleDeadline bool            // Earlier DNS discovery or redirects used part of the sample window.
	nextOnBlock          *networkAttempt // guarded by Server.mu
	once                 sync.Once
}

func (a *networkAttempt) trace(ctx context.Context, changed func()) context.Context {
	if a.reserved || !a.history.direct {
		return a.requestTrace.Watch(ctx, nil)
	}
	setPeer := func(ip string) {
		h := a.history
		h.mu.Lock()
		if a.peerReleased || a.peer == ip {
			h.mu.Unlock()
			return
		}
		if a.peer != "" {
			h.entries[routeKey{a.key.host, a.peer}].inFlight--
		}
		if ip != "" {
			h.entry(routeKey{a.key.host, ip}, time.Now()).inFlight++
			h.notifyBackupChangedLocked() // The ordinary connection now has an identifiable peer.
		}
		a.peer = ip
		h.mu.Unlock()
		changed()
	}
	return a.requestTrace.Watch(ctx, setPeer)
}

func (a *networkAttempt) currentIP() string {
	if a.reserved || !a.history.direct {
		return a.key.ip
	}
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	return a.peer
}

// Keep active attempts available to subscribers that open details mid-download.
func (s *Server) trackBlockRoute(id useBlockID, a *networkAttempt, release func()) func() {
	s.mu.Lock()
	if s.blockRoutes == nil {
		s.blockRoutes = make(map[useBlockID]*networkAttempt)
	}
	if head := s.blockRoutes[id]; head == nil {
		s.blockRoutes[id] = a
	} else {
		for head.nextOnBlock != nil {
			head = head.nextOnBlock
		}
		head.nextOnBlock = a
	}
	s.mu.Unlock()
	s.notifyBlockObservation()
	return func() {
		s.mu.Lock()
		if s.blockRoutes[id] == a {
			if a.nextOnBlock == nil {
				delete(s.blockRoutes, id)
			} else {
				s.blockRoutes[id] = a.nextOnBlock
			}
		} else {
			for p := s.blockRoutes[id]; p != nil; p = p.nextOnBlock {
				if p.nextOnBlock == a {
					p.nextOnBlock = a.nextOnBlock
					break
				}
			}
		}
		a.nextOnBlock = nil
		s.mu.Unlock()
		s.notifyBlockObservation()
		release()
	}
}

func (a *networkAttempt) finish(bytes int64, err error) time.Time {
	return a.finishResult(bytes, err, 0)
}

// A rejected HTTP response counts against delivery, but keeps URL-specific retry scope.
func (a *networkAttempt) finishResult(bytes int64, err error, status int) time.Time {
	if a == nil {
		return time.Time{}
	}
	var sharedUntil time.Time
	a.once.Do(func() {
		key := a.key
		key.ip = a.currentIP()
		failed := err != nil &&
			!errors.Is(err, upstreamrequest.ErrHeaderBudget) && !errors.Is(err, context.Canceled) &&
			!errors.Is(err, upstreamrequest.ErrCapacity) && !errors.Is(err, upstreamrequest.ErrUnavailable) &&
			!errors.Is(err, upstreamrequest.ErrRetired)
		received := bytes
		if errors.Is(context.Cause(a.parent), errSampleTimeout) {
			bytes = 0
			if errors.Is(err, errSampleTimeout) {
				failed = !a.sharedSampleDeadline
			}
		} else if a.parent.Err() != nil {
			bytes, failed = 0, false
		}
		elapsed := time.Since(a.started)
		var discarded int64
		if err != nil {
			bytes = 0
			if failed && a.history.direct {
				discarded = received
			}
		}
		networkFailure := failed && status == 0 && !applog.InvalidLocation(err)
		until := a.history.recordAttempt(key, a.source, bytes+discarded, failed, networkFailure, elapsed)
		var httpStatus slog.Attr
		if status != 0 {
			httpStatus = slog.Int("status", status)
		}
		if a.reserved || !a.history.direct {
			sharedUntil = until
		}
		slog.Debug("资源线路尝试结束", "event_name", "resource_route_attempt", "host", key.host, "ip", key.ip, "source", a.source, "bytes", bytes, "discarded_bytes", discarded, "network_failure", networkFailure, "delivery_failure", failed, "duration", elapsed,
			upstreamrequest.FailureFields(a.mode, err), httpStatus)
	})
	return sharedUntil
}

// Called once by the owner after closing the response (or a failed dial).
func (a *networkAttempt) release() {
	if a == nil {
		return
	}
	a.finish(0, nil)
	if a.reserved {
		a.history.release(a.key)
	} else if a.history.direct {
		h := a.history
		h.mu.Lock()
		a.peerReleased = true
		if a.peer != "" {
			h.entries[routeKey{a.key.host, a.peer}].inFlight--
		}
		// Keep the last peer for the block's retry cursor.
		h.mu.Unlock()
	}
}

func (p *routeProgress) triedIPs() map[string]bool {
	if p.tried == nil {
		p.tried = make(map[string]bool)
	}
	if p.ordinary != nil {
		if ip := p.ordinary.currentIP(); ip != "" {
			p.tried[ip] = true
			if p.used == 1 {
				p.soleIP = ip
			}
		}
	}
	return p.tried
}

func (p *routeProgress) takeIP(ip string, remaining int) {
	p.tried[ip] = true
	if p.used == 0 && remaining == 1 {
		p.soleIP = ip
	}
	p.used++
	p.more = remaining > 1
}

func (s *Server) nextResourceAttempt(r *http.Request, attempts *resourceAttempts, c *resourceCandidates) (transport http.RoundTripper, remaining int, observation *networkAttempt, ok bool) {
	race := attempts.activeRace()
	if race != nil {
		race.mu.Lock()
		defer race.mu.Unlock()
	}
	defer func() { c.more = ok && remaining > 1 }()
	h := s.cfg.DownloadRoutes
	if h == nil {
		for {
			index, ok := c.attempts.Next()
			if !ok {
				return nil, 0, nil, false
			}
			c.path = strconv.Itoa(index)
			if attempts.pathCooling(c, c.path) {
				continue
			}
			return c.transports[index], len(c.transports) - index, nil, true
		}
	}
	limit := upstreamrequest.MaxOperationCandidates
	source := "download"
	if attempts.sample != nil {
		limit = 1
		source = "sample"
	}
	if !attempts.persistent && c.used >= limit {
		return nil, 0, nil, false
	}
	a := &networkAttempt{history: h, parent: r.Context(), key: routeKey{host: r.URL.Hostname()}, source: source, sharedSampleDeadline: attempts.redirects != nil && attempts.redirects.Load() > 0}
	if h.direct && s.cfg.DirectCandidates != nil {
		selectionNeedBy := func() time.Time {
			if b := attempts.routing; b != nil && !b.dispatched {
				return b.firstNeedBy()
			}
			if attempts.needBy != nil {
				return attempts.needBy()
			}
			return time.Time{}
		}
		current := s.cfg.DirectCandidates.Current(r.URL.String())
		tried := c.triedIPs()

		if c.used == 1 && c.attempts.RetrySingle && len(current) == 1 && current[0].IP == c.soleIP {
			tried = nil // The sole pinned path gets the existing single body retry.
		}
		selected, count, valid := h.chooseForAttempt(a.key.host, current, tried, selectionNeedBy(), attempts, c)
		if !valid && c.used == 0 {
			discovery, cancel := context.WithTimeout(r.Context(), discoveryBudget(r.Context(), s.cfg.DownloadTimeout, attempts.fallbackDeadline))
			if race != nil {
				race.mu.Unlock()
			}
			current, _ = s.cfg.DirectCandidates.Candidates(discovery, r.URL.String())
			cancel()
			if race != nil {
				race.mu.Lock()
				tried = c.triedIPs()
			}
			a.sharedSampleDeadline = true
			selected, count, valid = h.chooseForAttempt(a.key.host, current, tried, selectionNeedBy(), attempts, c)
		}
		if count > 0 {
			remaining := count
			if !attempts.persistent {
				remaining = min(count, limit-c.used)
			}
			c.takeIP(selected.IP, remaining)
			a.key.ip, a.reserved, a.started = selected.IP, true, time.Now()
			c.path = selected.IP
			return selected.Transport, remaining, a, true
		}
		if valid && attempts.sample == nil { // All valid candidates for this download were tried.
			return nil, 0, nil, false
		}
	}
	if h.direct && attempts.sample != nil {
		c.err = ErrNoSampleDue
		return nil, 0, nil, false
	}
	if attempts.persistent && !h.direct {
		h.mu.Lock()
		until := h.entry(a.key, time.Now()).retry.until
		h.mu.Unlock()
		if until.After(time.Now()) {
			attempts.retryAt = earlier(attempts.retryAt, until)
			return nil, 0, nil, false
		}
	}
	retryOrdinaryBody := c.used == 1 && c.attempts.RetrySingle && c.ordinary != nil
	if c.ordinary != nil && !retryOrdinaryBody {
		return nil, 0, nil, false
	}
	c.path = ""
	if attempts.pathCooling(c, c.path) {
		return nil, 0, nil, false
	}
	c.used++
	c.ordinary = a
	a.started = time.Now()
	return s.client.Transport, 1, a, true
}

// Limit cold discovery to one second and leave at least half of the available
// time for the resource request if discovery cannot supply a fixed address.
func discoveryBudget(ctx context.Context, timeout time.Duration, fallbackDeadline func() time.Time) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline))
	}
	if fallbackDeadline != nil {
		if left := time.Until(fallbackDeadline()); left > 0 {
			timeout = min(timeout, left)
		}
	}
	return min(time.Second, timeout/2)
}
