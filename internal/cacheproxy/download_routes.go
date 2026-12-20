package cacheproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/videometa"
	"still-wanna-dance/internal/workfiles"
)

const (
	routeLifetime      = 24 * time.Hour
	routeStatsLifetime = 14 * 24 * time.Hour
	routeRefresh       = 10 * time.Minute
	routeCooldown      = time.Minute
	sampleInterval     = 5 * time.Minute
	alternateIPLimit   = 30 * time.Second
)

type routeKey struct{ host, ip string }

// A successful duration describes one entire validated 1 MiB network attempt.
type RouteObservation struct {
	Host          string        `json:"host"`
	IP            string        `json:"ip,omitempty"`
	ObservedAt    time.Time     `json:"observedAt"`
	Source        string        `json:"source"`
	Failed        bool          `json:"failed,omitempty"`
	BlockDuration time.Duration `json:"blockDurationNs,omitempty"`
	BlockAt       time.Time     `json:"blockAt,omitzero"`
}

type routeEntry struct {
	RouteObservation
	policy     *routeEvidence
	retry      retryBackoff
	inFlight   int
	lastSample time.Time
	lease      time.Time
	repeated   bool
	touched    time.Time
}

// DownloadRoutes belongs to one active upstream configuration. DNS eligibility
// is supplied at selection time and never restored from observations.
type DownloadRoutes struct {
	mu               sync.Mutex
	eligible         []eligibleRoute // Scratch used only during a locked selection.
	policyCandidates []routePolicyCandidate
	policyDraw       func() float64 // nil uses rand.Float64.
	direct           bool
	proxySampleAfter time.Time
	entries          map[routeKey]*routeEntry
	policyHosts      map[string]*hostEvidence
	recovered        chan struct{} // A previously cooling route became eligible early.
	backupChanged    chan struct{} // A promoted block lacks a measured, independent backup.
	path             string
	timer            *time.Timer
	saveMu           sync.Mutex
	dirty            bool
}

func NewDownloadRoutes(direct bool, path string) *DownloadRoutes {
	h := &DownloadRoutes{direct: direct, entries: make(map[routeKey]*routeEntry)}
	if direct && path != "" {
		h.path = path
		h.restore()
	}
	return h
}

func (h *DownloadRoutes) entry(k routeKey, now time.Time) *routeEntry {
	e := h.entries[k]
	if e == nil {
		if len(h.entries) >= 1024 {
			var victim routeKey
			var oldest time.Time
			for key, v := range h.entries {
				if v.inFlight == 0 && !v.retry.until.After(now) && (oldest.IsZero() || v.touched.Before(oldest)) {
					victim, oldest = key, v.touched
				}
			}
			if !oldest.IsZero() {
				h.forgetPolicy(victim, h.entries[victim], now)
				delete(h.entries, victim)
			}
		}
		e = &routeEntry{RouteObservation: RouteObservation{Host: k.host, IP: k.ip}}
		h.entries[k] = e
	}
	e.touched = now
	return e
}

func (e *routeEntry) cooling(now time.Time) bool {
	return e.Failed && now.Sub(e.ObservedAt) < routeCooldown
}
func (e *routeEntry) measured(now time.Time) bool {
	return e.BlockDuration > 0 && now.Sub(e.BlockAt) < routeLifetime
}

func (e *routeEntry) sampleDue(now time.Time, skipInterval bool) bool {
	return e.inFlight == 0 && (skipInterval || (now.Sub(e.lastSample) >= sampleInterval && now.Sub(e.ObservedAt) >= sampleInterval))
}

func preferRoute(a, b *routeEntry, now time.Time, urgent bool) bool {
	if a.cooling(now) != b.cooling(now) {
		return !a.cooling(now)
	}
	if !urgent {
		staleA := a.inFlight == 0 && now.Sub(a.ObservedAt) >= routeRefresh
		staleB := b.inFlight == 0 && now.Sub(b.ObservedAt) >= routeRefresh
		if staleA != staleB {
			return staleA
		}
		if staleA && !a.ObservedAt.Equal(b.ObservedAt) {
			return a.ObservedAt.Before(b.ObservedAt)
		}
	}
	if a.measured(now) != b.measured(now) {
		return a.measured(now)
	}
	if urgent && a.measured(now) && a.BlockDuration != b.BlockDuration {
		return a.BlockDuration < b.BlockDuration
	}
	if urgent && !a.measured(now) && a.repeated != b.repeated {
		return a.repeated
	}
	if a.inFlight != b.inFlight {
		return a.inFlight < b.inFlight
	}
	if a.measured(now) && a.BlockDuration != b.BlockDuration {
		return a.BlockDuration < b.BlockDuration
	}
	return a.repeated && !b.repeated
}

func directCandidateIP(c upstreamrequest.Candidate, host string, now time.Time) netip.Addr {
	if c.Host != host || c.Mode != "direct" || c.Transport == nil || (!c.ValidUntil.IsZero() && !now.Before(c.ValidUntil)) {
		return netip.Addr{}
	}
	ip, _ := netip.ParseAddr(c.IP)
	return ip.Unmap()
}

type eligibleRoute struct {
	index int
	entry *routeEntry
}

func (h *DownloadRoutes) chooseForAttempt(host string, candidates []upstreamrequest.Candidate, tried map[string]bool, needBy time.Time, attempts *resourceAttempts, cursor *resourceCandidates) (upstreamrequest.Candidate, int, bool) {
	h.mu.Lock()
	now := time.Now()
	eligible, hasValid := h.eligibleRoutes(host, candidates, tried, attempts, cursor, now)
	count := len(eligible)
	if count == 0 {
		h.mu.Unlock()
		return upstreamrequest.Candidate{}, 0, hasValid
	}
	first := attempts.routing != nil && !attempts.routing.dispatched
	explain := first && slog.Default().Enabled(context.Background(), slog.LevelDebug)
	var pick int
	var decision initialRouteDecision
	if first && (count > 1 || explain) {
		pick, decision = h.chooseInitialRoute(host, eligible, needBy, now, explain)
	} else if count > 1 {
		pick = preferredEligibleRoute(eligible, needBy, now)
		if sample := attempts.sample; sample != nil && len(sample.hints) > 0 {
			pick = sample.pickUnknown(eligible, candidates, pick, now, rand.Float64())
		}
	}
	selected := candidates[eligible[pick].index]
	key := routeKey{host, selected.IP}
	entry := h.entry(key, now)
	entry.inFlight++
	if sample := attempts.sample; sample != nil {
		entry.lastSample = now
		sample.visited[key] = true
	}
	clear(eligible) // The reusable buffer must not retain evicted history entries.
	h.mu.Unlock()
	if explain {
		slog.Debug("视频块首发线路", "event_name", "block_initial_route", "host", host, "ip", selected.IP,
			"resource_key", attempts.block.key, "block", attempts.block.block, "candidates", count, "need_by", needBy,
			"probability", decision.probability, "expected_loss", decision.loss,
			"lowest_loss_ip", candidates[decision.lowestIndex].IP, "lowest_expected_loss", decision.lowestLoss,
			"exploration", decision.exploration, "temperature", decision.temperature)
	}
	return selected, count, hasValid
}

// Eligibility, path backoffs, DNS leases and reservations are shared by all selectors.
func (h *DownloadRoutes) eligibleRoutes(host string, candidates []upstreamrequest.Candidate, tried map[string]bool, attempts *resourceAttempts, cursor *resourceCandidates, now time.Time) ([]eligibleRoute, bool) {
	sample := attempts.sample
	eligible := slices.Grow(h.eligible[:0], len(candidates))
	hasValid := false
	for i, c := range candidates {
		if !directCandidateIP(c, host, now).IsValid() {
			continue
		}
		hasValid = true
		key := routeKey{host, c.IP}
		e := h.entries[key]
		if attempts.persistent && e != nil && e.retry.until.After(now) {
			attempts.retryAt = earlier(attempts.retryAt, e.retry.until)
			continue
		}
		if cursor != nil && attempts.pathCooling(cursor, c.IP) {
			continue
		}
		if tried[c.IP] || (sample != nil && sample.target.ip != "" && (host != sample.target.host || c.IP != sample.target.ip)) {
			continue
		}
		if !c.ValidUntil.IsZero() && (e == nil || c.ValidUntil.After(e.lease)) {
			e = h.entry(key, now)
			e.repeated = !e.lease.IsZero()
			e.lease = c.ValidUntil
		}
		if sample != nil && e != nil && !e.sampleDue(now, sample.manual || sample.visited[key]) {
			continue
		}
		eligible = append(eligible, eligibleRoute{i, e})
	}
	h.eligible = eligible[:0]
	return eligible, hasValid
}

type initialRouteDecision struct {
	probability, loss, temperature, exploration float64
	lowestIndex                                 int
	lowestLoss                                  float64
}

func (h *DownloadRoutes) chooseInitialRoute(host string, eligible []eligibleRoute, needBy, now time.Time, explain bool) (int, initialRouteDecision) {
	slack := math.Inf(1)
	if !needBy.IsZero() {
		// A reader whose deadline has passed still benefits from earlier delivery.
		slack = max(0, needBy.Sub(now).Seconds())
	}
	env := h.policyEnvironment(host, now)
	unmeasured := (*routeEntry)(nil).policyCandidate(env, now)
	options := slices.Grow(h.policyCandidates[:0], len(eligible))
	for _, route := range eligible {
		c := unmeasured
		if e := route.entry; e != nil {
			if e.policy != nil {
				c = e.policyCandidate(env, now)
			} else {
				c.active = e.inFlight
			}
		}
		options = append(options, c)
	}
	h.policyCandidates = options[:0]
	temperature, exploration := applyRoutePolicy(options, slack, len(options) > 1)
	pick := 0
	if len(options) > 1 {
		draw := h.policyDraw
		if draw == nil {
			draw = rand.Float64
		}
		pick = routePolicyDraw(options, draw())
	}
	decision := initialRouteDecision{probability: options[pick].probability, loss: options[pick].loss, temperature: temperature, exploration: exploration}
	if explain {
		best := 0
		for i := range options {
			if options[i].loss < options[best].loss {
				best = i
			}
		}
		decision.lowestIndex, decision.lowestLoss = eligible[best].index, options[best].loss
	}
	return pick, decision
}

// Diagnostics and retries keep their existing ordering and urgent 10% fit window.
func preferredEligibleRoute(routes []eligibleRoute, needBy, now time.Time) int {
	remaining := needBy.Sub(now)
	urgent := !needBy.IsZero() && remaining <= alternateIPLimit
	var unobserved routeEntry
	entry := func(route eligibleRoute) *routeEntry {
		if route.entry == nil {
			return &unobserved
		}
		return route.entry
	}
	pick, best := 0, entry(routes[0])
	for i := 1; i < len(routes); i++ {
		if e := entry(routes[i]); preferRoute(e, best, now, urgent) {
			pick, best = i, e
		}
	}
	if urgent && best.measured(now) && best.BlockDuration <= remaining {
		fastest := best.BlockDuration
		for i, route := range routes {
			e := entry(route)
			if !e.measured(now) || e.cooling(now) != best.cooling(now) || e.BlockDuration > remaining || e.BlockDuration-fastest > fastest/10 {
				continue
			}
			if e.inFlight < best.inFlight || (e.inFlight == best.inFlight && preferRoute(e, best, now, true)) {
				pick, best = i, e
			}
		}
	}
	return pick
}

func (h *DownloadRoutes) release(k routeKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries[k].inFlight--
}

func (h *DownloadRoutes) recoverySignal() <-chan struct{} {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.recovered == nil {
		h.recovered = make(chan struct{})
	}
	return h.recovered
}

func (h *DownloadRoutes) notifyBackupChangedLocked() {
	if h.backupChanged != nil {
		close(h.backupChanged)
		h.backupChanged = nil
	}
}

func (h *DownloadRoutes) recordAttempt(k routeKey, source string, bytes int64, failed, networkFailure bool, elapsed time.Duration) time.Time {
	if (bytes <= 0 && !failed) || (h.direct && k.ip == "") {
		return time.Time{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if !h.direct {
		h.proxySampleAfter = now.Add(sampleInterval)
	}
	e := h.entry(k, now)
	couldEnableBackup := h.backupChanged != nil && (!e.measured(now) || e.cooling(now) || e.retry.until.After(now))
	e.ObservedAt, e.Source, e.Failed = now, source, failed
	// Even an immediate rejection is evidence when the clock has not ticked.
	if h.direct && (failed || (elapsed > 0 && bytes == DefaultBlockSize)) {
		h.addPolicy(k, e, routeSample(now, elapsed, failed, bytes), now)
	}
	if networkFailure && !e.retry.until.After(now) {
		e.retry.fail(now)
	}
	if !failed && bytes > 0 {
		if e.retry.until.After(now) && h.recovered != nil {
			close(h.recovered)
			h.recovered = nil
		}
		e.retry = retryBackoff{}
		if bytes == DefaultBlockSize {
			e.BlockDuration, e.BlockAt = elapsed, now
		}
		if couldEnableBackup && e.measured(now) {
			h.notifyBackupChangedLocked()
		}
	}
	if h.path != "" {
		h.dirty = true
		if h.timer == nil {
			h.timer = time.AfterFunc(5*time.Second, h.Flush)
		}
	}
	if networkFailure {
		return e.retry.until
	}
	return time.Time{}
}

func (h *DownloadRoutes) Snapshot() []RouteObservation {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	now := time.Now()
	var rows []RouteObservation
	for _, e := range h.entries {
		if now.Sub(e.ObservedAt) >= routeLifetime {
			continue
		}
		row := e.RouteObservation
		if !e.measured(now) {
			row.BlockAt = time.Time{}
			row.BlockDuration = 0
		}
		rows = append(rows, row)
	}
	h.mu.Unlock()
	slices.SortFunc(rows, func(a, b RouteObservation) int {
		hostOrder := cmp.Compare(a.Host, b.Host)
		if !h.direct && hostOrder != 0 {
			return hostOrder
		}
		aCooling, bCooling := a.Failed && now.Sub(a.ObservedAt) < routeCooldown, b.Failed && now.Sub(b.ObservedAt) < routeCooldown
		if aCooling != bCooling {
			if aCooling {
				return 1
			}
			return -1
		}
		if (a.BlockDuration == 0) != (b.BlockDuration == 0) {
			if a.BlockDuration == 0 {
				return 1
			}
			return -1
		}
		if n := cmp.Compare(a.BlockDuration, b.BlockDuration); n != 0 {
			return n
		}
		if hostOrder != 0 {
			return hostOrder
		}
		return cmp.Compare(a.IP, b.IP)
	})
	return rows
}

type routeFile struct {
	Version   int                `json:"version"`
	Routes    []savedRoute       `json:"routes,omitempty"`
	Successes []RouteObservation `json:"successes,omitempty"` // Version 1 only.
}

// Copy by value under the route lock. Encoding and disk I/O run unlocked.
type savedRoute struct {
	RouteObservation
	Policy routeEvidence `json:"policy,omitzero"`
}

func (h *DownloadRoutes) restore() {
	b, err := os.ReadFile(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var state routeFile
	if err == nil {
		err = json.Unmarshal(b, &state)
	}
	if err != nil {
		slog.Warn("下载线路历史读取失败", "error", err)
		return
	}
	now := time.Now()
	switch state.Version {
	case 1:
		for _, r := range state.Successes {
			if !r.Failed {
				h.restoreRoute(savedRoute{RouteObservation: r}, now, true)
			}
		}
	case 2:
		for _, r := range state.Routes {
			h.restoreRoute(r, now, false)
		}
	}
}

func (h *DownloadRoutes) restoreRoute(r savedRoute, now time.Time, legacy bool) {
	if _, err := netip.ParseAddr(r.IP); err != nil || !videometa.ValidHost(r.Host) || r.ObservedAt.After(now) || (r.Source != "download" && r.Source != "sample") {
		return
	}
	key := routeKey{r.Host, r.IP}
	if h.entries[key] != nil {
		return
	}
	if r.BlockDuration <= 0 || r.BlockAt.After(r.ObservedAt) || now.Sub(r.BlockAt) >= routeLifetime {
		r.BlockDuration = 0
		r.BlockAt = time.Time{}
	}
	if legacy && r.BlockDuration > 0 {
		r.Policy = routeSample(r.BlockAt, r.BlockDuration, false, DefaultBlockSize)
	}
	if r.Policy.At.After(r.ObservedAt) || !r.Policy.fresh(now) || !r.Policy.Own.valid() || !r.Policy.Recent.valid() {
		r.Policy = routeEvidence{}
	}
	if r.Policy.At.IsZero() && now.Sub(r.ObservedAt) >= routeLifetime {
		return
	}
	e := h.entry(key, now)
	e.RouteObservation = r.RouteObservation
	e.touched = r.ObservedAt
	if !r.Policy.At.IsZero() {
		h.addPolicy(key, e, r.Policy, now)
	}
}

// Flush coalesces busy downloads and serializes atomic writes outside the selection lock.
func (h *DownloadRoutes) Flush() {
	if h == nil {
		return
	}
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	h.mu.Lock()
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	if !h.dirty {
		h.mu.Unlock()
		return
	}
	h.dirty = false
	now := time.Now()
	state := routeFile{Version: 2, Routes: make([]savedRoute, 0, len(h.entries))}
	for _, e := range h.entries {
		r := savedRoute{RouteObservation: e.RouteObservation}
		if e.policy.fresh(now) {
			r.Policy = *e.policy
		} else if now.Sub(e.ObservedAt) >= routeLifetime {
			continue
		}
		if !e.measured(now) {
			r.BlockDuration = 0
			r.BlockAt = time.Time{}
		}
		state.Routes = append(state.Routes, r)
	}
	h.mu.Unlock()
	b, err := json.Marshal(state)
	if err == nil {
		err = workfiles.Write(h.path, b)
	}
	if err != nil {
		h.mu.Lock()
		h.dirty = true
		h.mu.Unlock()
		slog.Warn("下载线路历史保存失败", "error", err)
	}
}
