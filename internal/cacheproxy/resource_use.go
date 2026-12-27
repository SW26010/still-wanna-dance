package cacheproxy

import (
	"errors"
	"time"

	"still-wanna-dance/internal/applog"
)

// Keep only execution metadata, not a source, storage reference or download
// slot. Availability and the current source-free usage projection decide when
// another shared flight is needed after preparation has completed.
type resourceUse struct {
	video   video
	refetch bool // The last flight permits another attempt; terminal failures do not.
}

func (s *Server) continueResourceUseLocked(v video, f *flight) {
	refetch := f.err == nil || errors.Is(f.err, ErrNotRetained) || errors.Is(f.err, errPreempted)
	if use := s.resourceUses[v.key]; use != nil {
		use.refetch = refetch
		return
	}
	if !refetch || f.err != nil && !errors.Is(f.err, ErrNotRetained) {
		return
	}
	s.startResourceUseLocked(v)
}

// Local hits and completed flights retain the same coordination, without
// extending the source or keeping a file pinned. Caller holds mu.
func (s *Server) startResourceUseLocked(v video) {
	if s.closed || s.resourceUses[v.key] != nil {
		return
	}
	if s.resourceUses == nil {
		s.resourceUses = make(map[string]*resourceUse)
	}
	u := &resourceUse{video: resourceVideo(v), refetch: true}
	u.video.songID, u.video.localOnly = v.songID, v.localOnly
	s.resourceUses[v.key] = u
	s.wg.Add(1)
	go s.coordinateResourceUse(u)
}

// Range downloads call this after a successful complete block write.
func (s *Server) notifyBlockStored(key string) {
	s.notifyBlockObservation()
	s.requestBlockReclamation(key)
}

// Availability changes only wake affected resources, without changing usage
// or protection. Call after releasing retentionMu to preserve lock ordering.
func (s *Server) notifyResourceAvailability(keys ...string) {
	s.notifyBlockObservation()
	s.mu.Lock()
	for _, key := range keys {
		s.notifyResourceChangedLocked(key)
	}
	s.mu.Unlock()
}

func (s *Server) coordinateResourceUse(u *resourceUse) {
	defer s.wg.Done()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	s.mu.Lock()
	changes := s.watchResourceLocked(u.video.key)
	defer func() {
		s.unwatchResourceLocked(u.video.key)
		delete(s.resourceUses, u.video.key)
		s.mu.Unlock()
	}()
	for !s.closed && s.storageFailure == nil && s.Store.Error() == nil {
		now := time.Now()
		s.refreshUseSourcesLocked(now)
		f := s.flights[u.video.key]
		if f == nil && !u.refetch {
			return // A terminal failure has exhausted normal retry/fallback.
		}
		next, active := s.nextResourceRefetchLocked(u.video, f, now)
		if !active {
			return
		}
		if !next.IsZero() && !next.After(now) {
			log := s.cfg.Logger.With("trace_id", applog.TraceID(applog.WithTrace(s.ctx)), "resource_key", u.video.key, "background", true)
			var err error
			f, err = s.startFlightLocked(u.video, true, log)
			if err != nil {
				log.Error("资源准备任务失败", "event_name", "cache_task_failed", "error", applog.SafeError(err))
				return
			}
			next = time.Time{}
		}
		var done <-chan struct{}
		if f != nil {
			done = f.done
		}
		changed := changes.changed
		timer.Stop()
		var entered <-chan time.Time
		if !next.IsZero() {
			timer.Reset(max(0, time.Until(next)))
			entered = timer.C
		}
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
		case <-s.Store.failureDone():
		case <-changed:
		case <-done:
		case <-entered:
		}
		s.mu.Lock()
	}
}

// Report when a missing block enters its protection window and whether any
// source still owns the resource, even a queue member with an empty span.
// Caller holds mu.
func (s *Server) nextResourceRefetchLocked(v video, f *flight, now time.Time) (time.Time, bool) {
	if f != nil || s.hasPublishedVideo(v) {
		return time.Time{}, s.visitUseLocked(allUseBlocks(v.key), now, nil)
	}
	plan, active := s.collectUsePlanLocked(v.key, now)
	if len(plan) == 0 {
		return time.Time{}, active
	}
	s.retentionMu.Lock()
	defer s.retentionMu.Unlock()
	// Publication can finish while the plan is being collected.
	if _, retained := s.retained[v.key]; retained {
		return time.Time{}, active
	}
	local := s.localResources[v.key]
	var next time.Time
	for b, use := range plan {
		if b < 0 || b >= blockCount(v.size, s.cfg.BlockSize) || local != nil && local.has(b) {
			continue
		}
		next = earlier(next, use.refetchAt())
	}
	return next, active
}
