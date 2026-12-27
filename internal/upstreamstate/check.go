package upstreamstate

import (
	"context"
	"net/http"
	"sync"
	"time"

	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
)

// checkRoutes owns candidate discovery and the catalog -> playback -> resource
// flow. Separate monitors own separate configuration and observation state.
func (m *Monitor) checkRoutes(ctx context.Context, p Policy, source upstreamrequest.Snapshot, record func(observation), checkCatalog bool) {
	kind := m.batchKind
	started := time.Now()
	provider := source.Candidates
	publish := func(o observation, c upstreamrequest.Candidate) {
		o.channel = c.ID
		m.mu.Lock()
		defer m.mu.Unlock()
		record(o)
	}
	var preparedMu sync.Mutex
	prepared := make(map[string]bool)
	prepare := func(target string) []upstreamrequest.Candidate {
		qctx, cancel := context.WithTimeout(ctx, p.RequestTimeout)
		defer cancel()
		cs, err := provider.Candidates(qctx, target)
		ready := err == nil && qctx.Err() == nil
		preparedMu.Lock()
		prepared[target] = ready
		preparedMu.Unlock()
		return cs
	}

	if checkCatalog && ctx.Err() == nil {
		cs := prepare(catalogmeta.UdonURL)
		m.sampleRoutes(ctx, Catalog, catalogmeta.UdonRoute, cs, p.RequestTimeout, func(probeCtx context.Context, i int) bool {
			c := cs[i]
			clients := []*http.Client{requestClient(c.Transport)}
			var r upstreamcheck.Result
			var sampleID int64
			if m.experimentNeedsSong() {
				paths := upstreamcheck.CatalogPaths{Clients: clients}
				r, sampleID, _ = paths.ReadValidated(probeCtx, probePolicy(p), catalogmeta.UdonURL)
			} else {
				r, _ = upstreamcheck.ProbeCatalog(probeCtx, clients, probePolicy(p), catalogmeta.UdonURL)
			}
			if probeCtx.Err() != nil {
				return false
			}
			o := observed(r)
			o.channel = c.ID
			m.mu.Lock()
			record(o)
			if round := m.catalogRound; round != nil {
				round.observe(r, c)
			}
			if sampleID > 0 && m.revision == source.Revision {
				m.songID, m.songAt = sampleID, time.Now()
			}
			m.mu.Unlock()
			return r.State == "available"
		})
	}

	m.mu.Lock()
	if round := m.catalogRound; round != nil {
		round.finish(ctx.Err())
	}
	if m.refreshChannelLocked().Revision != source.Revision {
		m.mu.Unlock()
		return
	}
	id := m.songID
	if m.experimentNeedsSong() && !time.Now().Before(m.songAt.Add(p.SampleLifetime)) {
		id = 0
	}
	m.mu.Unlock()
	if m.playbackSong != nil && ctx.Err() == nil && kind != CheckCatalog {
		id = m.playbackSong(ctx, id)
		m.mu.Lock()
		if m.revision == source.Revision && ctx.Err() == nil {
			m.songID = id
		}
		m.mu.Unlock()
	}
	if id > 0 && kind != CheckCatalog && ctx.Err() == nil {
		m.publishProgress(ctx, PlaybackURL)
		playback := func(samples chan<- videoSample) {
			var routes sync.WaitGroup
			for _, r := range playbackRoutes {
				routes.Add(1)
				go func(r route) {
					defer routes.Done()
					cs := prepare(entry(PlaybackURL, r.ID))
					m.sampleRoutes(ctx, PlaybackURL, r.ID, cs, p.RequestTimeout, func(probeCtx context.Context, i int) bool {
						c := cs[i]
						o, sample, response := probePlaybackResponse(probeCtx, requestClient(c.Transport), p, id, r)
						if probeCtx.Err() != nil {
							return false
						}
						publish(o, c)
						m.deliverPlaybackURL(ctx, source.Revision, response)
						if samples != nil && sample != nil {
							select {
							case samples <- *sample:
							case <-ctx.Done():
							}
						}
						return o.state == "available"
					})
				}(r)
			}
			routes.Wait()
		}
		if m.experimentProbe != nil && m.batchManual && kind.includes(Resource) {
			m.experimentProbe(ctx, p, id, kind, playback, prepare, publish)
		} else {
			playback(nil)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refreshChannelLocked().Revision == source.Revision {
		m.updatePreferencesLocked(provider, started, kind)
		valid := make(map[string]bool)
		for _, op := range operations {
			for _, route := range m.routeIDsLocked(op) {
				for _, c := range provider.Current(entry(op, route)) {
					valid[string(op)+"/"+route+"/"+c.ID] = true
				}
			}
		}
		for key := range m.history {
			if !valid[key] {
				delete(m.history, key)
			}
		}
		for key := range m.diagnostics {
			if !valid[key] {
				delete(m.diagnostics, key)
			}
		}
		for key := range m.resourceSources {
			if !valid[key] {
				m.removeResourceSourceLocked(key)
			}
		}
		// Restored samples need not have any entry in history. Only prune
		// confirmed candidate sets. Failed discovery and unqueried routes wait.
		if ctx.Err() == nil {
			m.pruneThroughputLocked(valid, prepared)
		}
	}
}
