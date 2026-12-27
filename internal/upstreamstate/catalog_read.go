package upstreamstate

import (
	"context"
	"math/rand/v2"
	"net/http"
	"time"

	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
)

// Foreground retries share one caller deadline, independent of probe budgets.
const catalogReadPaths = 3

// Closing ready publishes the first usable path and its observation to
// all cold readers. No song data is retained while slower probes finish.
type catalogRound struct {
	revision uint64
	ready    chan struct{}
	retry    bool
	done     bool
	result   upstreamcheck.Result
	path     upstreamrequest.Candidate
}

func newCatalogRound(revision uint64) *catalogRound {
	return &catalogRound{revision: revision, ready: make(chan struct{})}
}

// Called with the monitor lock held.
func (r *catalogRound) observe(result upstreamcheck.Result, path upstreamrequest.Candidate) {
	if r.done {
		return
	}
	// Keep the validation error if a later path only reports a remote failure.
	if r.result.State == "invalid" && result.State != "available" && result.State != "invalid" && !localObservation(result.State) {
		return
	}
	r.result = result
	if result.State == "available" {
		r.path = path
		r.finish(nil)
	}
}

func (r *catalogRound) finish(err error) {
	if !r.done {
		if r.result.State == "" {
			if err == nil {
				err = upstreamrequest.ErrUnavailable
			}
			r.result = upstreamcheck.CatalogFailure(err)
		}
		r.done = true
		close(r.ready)
	}
}

// CatalogPaths returns measured clients in request order. With no recent
// success, join a catalog check and share its first structural observation.
func (m *Monitor) CatalogPaths(ctx context.Context) upstreamcheck.CatalogPaths {
	failure := func(err error) upstreamcheck.CatalogPaths {
		return upstreamcheck.CatalogPaths{Check: upstreamcheck.CatalogFailure(err)}
	}
	start := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return failure(err)
		}
		m.mu.Lock()
		source := m.refreshChannelLocked()
		if m.closed || source.Candidates == nil {
			m.mu.Unlock()
			return failure(upstreamrequest.ErrUnavailable)
		}
		paths := m.requestSelectionsLocked(source, Catalog, Constraints{}, rand.Float64())
		if len(paths) > 0 {
			m.mu.Unlock()
			var clients []*http.Client
			for _, path := range paths[:min(len(paths), catalogReadPaths)] {
				clients = append(clients, requestClient(path.Channel.Transport))
			}
			return upstreamcheck.CatalogPaths{Clients: clients}
		}
		if m.active == nil && m.manual == nil {
			kind := CheckCatalog
			if m.scheduler != nil && !time.Now().Before(m.nextCheck) {
				kind = ""
			}
			m.startBatchLocked(m.ctx, source, false, kind)
		}
		round := m.catalogRound
		wait := m.active
		if m.manual != nil && (m.active == nil || !m.batchManual) {
			round = m.manual.catalog
		}
		if round != nil && round.revision == source.Revision {
			wait = round.ready
		} else {
			round = nil
			if wait == nil && m.manual != nil {
				wait = m.manual.done
			}
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return failure(ctx.Err())
		case <-m.ctx.Done():
			return failure(m.ctx.Err())
		case <-source.Changed:
			return failure(upstreamrequest.ErrRetired)
		case <-wait:
			if m.channel.Snapshot().Revision != source.Revision {
				return failure(upstreamrequest.ErrRetired)
			}
			if round != nil && !round.retry {
				if err := ctx.Err(); err != nil {
					return failure(err)
				}
				paths := upstreamcheck.CatalogPaths{Check: round.result}
				if round.result.State == "available" {
					paths.Check.Duration = time.Since(start)
					paths.Clients = []*http.Client{requestClient(round.path.Transport)}
					paths.Fallbacks = func() []*http.Client {
						return m.catalogFallbacks(round.revision, round.path.ID)
					}
				}
				return paths
			}
		}
	}
}

// Other probes may finish during the first full read. Never wait for them
// or cross into a new channel when falling back.
func (m *Monitor) catalogFallbacks(revision uint64, first string) []*http.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	source := m.refreshChannelLocked()
	if source.Revision != revision {
		return nil
	}
	var clients []*http.Client
	for _, path := range m.selectionsLocked(source, Catalog, Constraints{}, time.Now()) {
		if path.Channel.ID != first {
			clients = append(clients, requestClient(path.Channel.Transport))
			if len(clients) == catalogReadPaths-1 {
				break
			}
		}
	}
	return clients
}
