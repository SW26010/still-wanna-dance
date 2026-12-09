package cacheproxy

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// The same block execution owns both transports and the single write. The
// primary works synchronously; only a real promotion can start a second fetch.
type rangeRace struct {
	transfer            *rangeTransfer
	ctx                 context.Context
	cancel              context.CancelFunc
	backup              *resourceAttempts
	done                chan rangeAttemptResult
	started, timeNeeded time.Time
	mu                  sync.Mutex        // Orders route grants, rejections and shared progress.
	primary             *resourceAttempts // Owns this pass's rejected URLs.
	progress            map[string]*routeProgress
	peerDone            bool
	targets             [2]raceTarget
	moved               chan struct{}
}

func (t *rangeTransfer) newRace(parent context.Context, primary *resourceAttempts) (context.Context, *rangeRace) {
	ctx, cancel := context.WithCancel(parent)
	t.cancel = cancel
	return ctx, &rangeRace{transfer: t, ctx: ctx, cancel: cancel, primary: primary}
}

// Between dispatches the previous request has joined its promotion watcher.
func (a *resourceAttempts) activeRace() *rangeRace {
	if race := a.race; race != nil && race.backup != nil {
		return race
	}
	return nil
}

func (race *rangeRace) progressFor(target string) *routeProgress {
	race.mu.Lock()
	defer race.mu.Unlock()
	if race.progress[target] == nil {
		race.progress[target] = new(routeProgress)
	}
	return race.progress[target]
}

// The watcher may promote the current request. Closing the response joins it
// before the primary follows a redirect or continues the pass.
func (race *rangeRace) watch(req *http.Request, old *networkAttempt, cursor *resourceCandidates) func() {
	attempts := race.primary
	done, stopped := make(chan struct{}), make(chan struct{})
	worker := func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-req.Context().Done():
				return
			default:
			}
			since, changed := attempts.routing.progress.BlockingPromotion()
			var dns, eligible <-chan struct{}
			var cooldown <-chan time.Time
			if !since.IsZero() {
				pool := race.transfer.s.cfg.DirectCandidates
				dns = pool.Changed()
				selected, wake, retryAt := old.reserveBlockBackup(pool.Current(req.URL.String()), cursor, attempts)
				if selected.Transport != nil && race.launch(req, old, cursor, since, done, selected) {
					return
				}
				eligible = wake
				if !retryAt.IsZero() {
					cooldown = time.After(time.Until(retryAt))
				}
			}
			select {
			case <-done:
				return
			case <-req.Context().Done():
				return
			case <-changed.Done():
			case <-dns:
			case <-eligible:
			case <-cooldown:
			}
		}
	}
	since, changed := attempts.routing.progress.BlockingPromotion()
	if !since.IsZero() {
		go worker()
		return func() { close(done); <-stopped }
	}
	// Most ordinary blocks finish without ever promoting. Register a callback
	// on the scheduler's transition instead of keeping a goroutine per request.
	stop := context.AfterFunc(changed, worker)
	return func() {
		if !stop() {
			close(done)
			<-stopped
		}
	}
}

// The watcher owns the primary cursor until it returns. Reserve the fastest
// measured eligible alternative, or wait for a change that could enable one.
func (old *networkAttempt) reserveBlockBackup(candidates []upstreamrequest.Candidate, cursor *resourceCandidates, attempts *resourceAttempts) (reservedRoute, <-chan struct{}, time.Time) {
	var best reservedRoute
	var bestEntry *routeEntry
	var retryAt time.Time
	if len(candidates) == 0 {
		return best, nil, retryAt
	}
	h := old.history
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	original := old.key.ip
	if !old.reserved {
		original = old.peer
	}
	if ip, err := netip.ParseAddr(original); err == nil {
		for _, c := range candidates {
			alt := directCandidateIP(c, old.key.host, now)
			if !alt.IsValid() || alt == ip.Unmap() || cursor.tried[c.IP] {
				continue
			}
			e := h.entries[routeKey{c.Host, c.IP}]
			until := attempts.paths[methodKey{cursor.target, c.IP}].until
			if e != nil {
				until = maxTime(until, e.retry.until)
			}
			if !until.After(now) {
				// An unmeasured path can still serve a later serial retry.
				best.remaining++
			}
			if e == nil || !e.measured(now) {
				continue
			}
			if e.Failed {
				until = maxTime(until, e.ObservedAt.Add(routeCooldown))
			}
			if until.After(now) {
				retryAt = earlier(retryAt, until)
				continue
			}
			if bestEntry == nil || preferRoute(e, bestEntry, now, true) {
				best.Candidate, bestEntry = c, e
			}
		}
	}
	if bestEntry != nil {
		bestEntry.inFlight++
		bestEntry.touched = now
		return best, nil, time.Time{}
	}
	if h.backupChanged == nil {
		h.backupChanged = make(chan struct{})
	}
	return best, h.backupChanged, retryAt
}

func (race *rangeRace) launch(req *http.Request, old *networkAttempt, cursor *resourceCandidates, since time.Time, done <-chan struct{}, selected reservedRoute) bool {
	t := race.transfer
	s := t.s
	attempts := race.primary
	target, err := s.parse(req)
	// Recheck demand after reserving the alternate IP. The reservation still
	// belongs to us until handed over to the new attempt.
	current, _ := attempts.routing.progress.BlockingPromotion()
	select {
	case <-done:
		s.cfg.DownloadRoutes.release(routeKey{selected.Host, selected.IP})
		return false
	default:
	}
	race.mu.Lock()
	if err != nil || req.Context().Err() != nil || !current.Equal(since) || slices.Contains(attempts.rejectedURLs, cursor.target) {
		race.mu.Unlock()
		s.cfg.DownloadRoutes.release(routeKey{selected.Host, selected.IP})
		return false
	}
	cursor.takeIP(selected.IP, selected.remaining)
	race.progress = make(map[string]*routeProgress, len(attempts.targets))
	for url, c := range attempts.targets {
		race.progress[url] = c.routeProgress
	}
	attempts.routing.raced = true
	b := &resourceAttempts{block: attempts.block, persistent: true, single: true, reserved: &selected, race: race,
		paths: attempts.paths, needBy: attempts.needBy, fallbackDeadline: attempts.fallbackDeadline,
		redirects: attempts.redirectCount(), urlRetryAt: attempts.urlRetryAt}
	race.backup = b
	race.done = make(chan rangeAttemptResult, 1)
	race.started, race.timeNeeded = time.Now(), since
	race.targets = [2]raceTarget{{old.key.host, old.currentIP()}, {selected.Host, selected.IP}}
	race.mu.Unlock()
	t.f.log.Debug("阻塞块在备选线路竞速", "event_name", "block_race_started", "block", t.block, "upstream_host", target.host, "old_ip", old.currentIP(), "new_ip", selected.IP)
	go func() {
		var buf []byte
		r := t.fetch(race.ctx, target, &buf, b)
		s.releaseRangeBuffer(buf)
		race.leaveTarget(1, true)
		race.done <- r
	}()
	return true
}

// Requests can redirect independently, including to different signed URLs at the
// same host. Reserve distinct eligible IPs before either redirect is sent.
type raceTarget struct{ host, ip string }

func (race *rangeRace) followRedirect(req *http.Request, a *resourceAttempts) error {
	s := race.transfer.s
	i := 0
	if a.single {
		i = 1
	}
	race.leaveTarget(i, false)
	cursor := s.candidates(req, a)
	host := req.URL.Hostname()
	pool := s.cfg.DirectCandidates
	routes := s.cfg.DownloadRoutes
	for {
		if req.Context().Err() != nil {
			return context.Cause(req.Context())
		}
		dns := pool.Changed()
		recovered := routes.recoverySignal()
		paths := pool.Current(req.URL.String())
		need := a.needBy()
		race.mu.Lock()
		if slices.Contains(race.primary.rejectedURLs, cursor.target) {
			race.mu.Unlock()
			return errors.New("redirect target is in backoff")
		}
		if race.peerDone {
			race.mu.Unlock()
			return nil
		}
		peer := race.targets[1-i]
		tried := cursor.triedIPs()
		collides := false
		peerIP, _ := netip.ParseAddr(peer.ip)
		if peerIP.IsValid() {
			tried = maps.Clone(tried)
			for _, c := range paths {
				ip, _ := netip.ParseAddr(c.IP)
				if ip.Unmap() == peerIP.Unmap() {
					tried[c.IP] = true
					collides = true
				}
			}
		}
		var cooldown <-chan time.Time
		if host != peer.host || peerIP.IsValid() {
			// Wake on this selection's cooldowns. The block may also remember
			// earlier retry times from other redirect hops.
			selection := *a
			selection.retryAt = time.Time{}
			selected, count, _ := routes.chooseForAttempt(host, paths, tried, need, &selection, cursor)
			a.retryAt = earlier(a.retryAt, selection.retryAt)
			if count > 0 {
				cursor.takeIP(selected.IP, count)
				a.reserved = &reservedRoute{Candidate: selected, remaining: count}
				race.setTargetLocked(i, raceTarget{host, selected.IP})
				race.mu.Unlock()
				return nil
			}
			if peer.host != host && !collides {
				// No pinned route here; preserve ordinary discovery/fallback.
				race.setTargetLocked(i, raceTarget{host: host})
				race.mu.Unlock()
				return nil
			}
			if !selection.retryAt.IsZero() {
				cooldown = time.After(time.Until(selection.retryAt))
			}
		}
		if race.moved == nil {
			race.moved = make(chan struct{})
		}
		moved := race.moved
		race.mu.Unlock()
		select {
		case <-req.Context().Done():
			return context.Cause(req.Context())
		case <-moved:
		case <-dns:
		case <-recovered:
		case <-cooldown:
		}
	}
}

func (race *rangeRace) identified(a *networkAttempt, backup bool) {
	if a == nil || !a.reserved {
		return
	}
	i := 0
	if backup {
		i = 1
	}
	race.mu.Lock()
	race.setTargetLocked(i, raceTarget{a.key.host, a.key.ip})
	race.mu.Unlock()
}

func (race *rangeRace) leaveTarget(i int, completed bool) {
	race.mu.Lock()
	defer race.mu.Unlock()
	if completed {
		race.peerDone = true
	}
	race.targets[i] = raceTarget{}
	race.notifyRedirectLocked()
}

func (race *rangeRace) setTargetLocked(i int, target raceTarget) {
	if race.targets[i] == target {
		return
	}
	race.targets[i] = target
	race.notifyRedirectLocked()
}

func (race *rangeRace) notifyRedirectLocked() {
	if race.moved != nil {
		close(race.moved)
		race.moved = nil
	}
}

func (race *rangeRace) wait(primary rangeAttemptResult) (video, error) {
	if race.backup == nil {
		return video{}, primary.err
	}
	race.leaveTarget(0, true)
	alternate := <-race.done
	t := race.transfer
	winner := "none"
	waste := primary.bodyBytes + alternate.bodyBytes
	var wait time.Duration
	if !t.delivered.IsZero() {
		winner = "primary"
		if primary.err != nil {
			winner = "backup"
		}
		waste -= t.size
		wait = t.delivered.Sub(race.timeNeeded)
	}
	t.f.log.Debug("阻塞块竞速结束", "event_name", "block_race_finished", "block", t.block, "winner", winner,
		"waste_bytes", waste, "overlap", earlier(primary.ended, alternate.ended).Sub(race.started), "blocking_to_ready", wait)
	if t.finished {
		return video{}, nil
	}
	a, b := race.primary, race.backup
	a.retryAt = earlier(a.retryAt, b.retryAt)
	// Keep the response cursor for a target reached only by the backup.
	// Routes tried on a shared target already belong to the same URL pass.
	for url, other := range b.targets {
		if a.targets[url] == nil {
			a.targets[url] = other
		}
	}
	err := errors.Join(primary.err, alternate.err)
	if alternate.source.host != "" && (primary.source.host == "" || alternate.source.requestURL() != primary.source.requestURL()) {
		return alternate.source, err
	}
	return video{}, err
}
