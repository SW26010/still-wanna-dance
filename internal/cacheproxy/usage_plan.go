package cacheproxy

import (
	"math"
	"time"

	"still-wanna-dance/internal/blocksched"
)

func allUseBlocks(key string) useSpan {
	return useSpan{key, 0, math.MaxInt64}
}

// visitUseLocked owns the complete source calculation, including locally
// readable/completed blocks. A nil visitor only checks for a matching source.
// Called with Server.mu; handoff identity/expiry belongs here, never to a task.
func (s *Server) visitUseLocked(scope useSpan, now time.Time, visit func(useBlockID, blockSource, plannedNeed)) bool {
	active := false
	ahead := s.cfg.prepareAhead()
	add := func(span useSpan, source blockSource, clock *playbackClock, until time.Time, closed bool, rollingBase time.Time, order uint64) {
		if scope.key != "" && span.key != scope.key {
			return
		}
		active = true
		if visit == nil {
			return
		}
		for block := max(span.first, scope.first); block < min(span.last, scope.last); block++ {
			id := useBlockID{span.key, block}
			ready := time.Time{}
			if clock != nil {
				ready = clock.ready(block * s.cfg.BlockSize)
			}
			expires := until
			if source.kind == "formal" {
				expires = ready.Add(time.Nanosecond)
			} else if source.kind == "queue" && rollingBase.IsZero() {
				expires = sourceDeadline(ready)
			}
			p := plannedNeed{need: blocksched.Need{
				ReadyBy: ready, LeaseUntil: expires, WindowClosed: closed,
				Opportunistic: clock == nil && !closed, OpportunisticOrder: order,
			}}
			if !rollingBase.IsZero() {
				offset := ready.Sub(rollingBase)
				p.need.ReadyBy = time.Time{}
				p.need.Rolling = blocksched.RollingDeadline{Base: rollingBase, Offset: offset}
				p.need.WindowClosed = closed || p.need.Rolling.WindowAt(ahead).IsZero()
			}
			visit(id, source, p)
		}
	}
	for d := range s.demands {
		if d.queue || (scope.key != "" && d.key != scope.key) {
			continue // Queue ownership outlives its preparation waiter.
		}
		if visit == nil {
			return true // Source presence does not depend on the GET's missing prefix.
		}
		kind := "batch"
		var until time.Time
		if d.playback {
			kind = "get"
			// Until attachment, an expired missing prefix disqualifies this
			// GET's whole span from downloads, while local delivery stays live.
			if d.flight == nil && d.clock != nil && sourceExpired(d.clock.ready(d.firstBlock*s.cfg.BlockSize), now) {
				if at := s.missingDeadline(d.useSpan(), *d.clock, s.firstMissingLocal); !at.IsZero() && !at.After(now) {
					until = at
				}
			}
		}
		add(d.useSpan(), blockSource{kind, d}, d.clock, until, false, time.Time{}, d.preparationOrder)
	}
	if p := s.formal; p != nil && p.use.first < p.use.last {
		add(p.use, blockSource{"formal", p}, &p.clock, time.Time{}, false, time.Time{}, 0)
	}
	rollingBase := s.queueStart
	if s.queueSchedule == queueFixed {
		rollingBase = time.Time{}
	}
	for _, q := range s.prefetchSources {
		if q.use.key == "" {
			continue
		}
		clock := q.clock()
		add(q.use, blockSource{"queue", q}, &clock, time.Time{}, now.Before(s.queueWaitUntil), rollingBase, 0)
	}
	for _, h := range s.useHandoffs {
		add(h.span, blockSource{"handoff", h}, &h.clock, h.until, true, time.Time{}, 0)
	}
	return active
}

// Read snapshots first bring delayed exits up to date. Mutations recompute
// protection from the same projection without recursively delivering exits.
func (s *Server) refreshUseSourcesLocked(now time.Time) {
	if keys := s.expireUseLocked(now); len(keys) > 0 {
		s.publishUseChangedLocked(keys...)
	}
	s.removeExitedDemandsLocked()
}

func (s *Server) removeExitedDemandsLocked() {
	for d := range s.demands {
		if !d.exit.active(d.ctx) {
			s.removeDemandLocked(d)
		}
	}
}

func (s *Server) collectUsePlanLocked(key string, now time.Time) (map[int64]blockUse, bool) {
	plan := make(map[int64]blockUse)
	ahead := s.cfg.prepareAhead()
	active := s.visitUseLocked(allUseBlocks(key), now, func(id useBlockID, _ blockSource, p plannedNeed) {
		plan[id.block] = mergeUse(plan[id.block], p.use(now, ahead))
	})
	return plan, active
}
