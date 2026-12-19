package upstreamstate

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

type samplingTestPool map[string][]upstreamrequest.Candidate

type countingPool struct {
	samplingTestPool
	reads map[string]int
}

func (p countingPool) Current(target string) []upstreamrequest.Candidate {
	p.reads[target]++
	return p.samplingTestPool.Current(target)
}

func TestLargePoolReadsEachEndpointOnce(t *testing.T) {
	catalog, playback := entry(Catalog, "api"), entry(PlaybackURL, "cf")
	p := countingPool{samplingTestPool: make(samplingTestPool), reads: make(map[string]int)}
	for i := range 1000 {
		path := upstreamrequest.Candidate{ID: strconv.Itoa(i), Mode: "direct", Transport: transportFunc(fixture)}
		for _, target := range []string{catalog, playback} {
			p.samplingTestPool[target] = append(p.samplingTestPool[target], path)
		}
	}
	ch := upstreamrequest.NewChannel()
	ch.Publish(p)
	m, err := NewMonitor(Options{Channel: ch})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, path := range p.samplingTestPool[playback][:3] {
		m.record(observation{op: PlaybackURL, route: "cf", channel: path.ID, state: "available", at: time.Now(), latency: time.Millisecond,
			resourceSource: upstreamrequest.ResourceSource{API: playback, ResourceURL: videoFixture}})
	}
	results := m.Snapshot().Results
	if len(results) != 2000 || len(results[0].Sources) != 0 || len(results[1999].Sources) != 3 || p.reads[catalog] != 1 || p.reads[playback] != 1 {
		t.Fatalf("snapshot rows=%d, endpoint reads=%v", len(results), p.reads)
	}
	clear(p.reads)
	paths := m.Selections(PlaybackURL, Constraints{})
	if len(paths) != 3 || p.reads[playback] != 1 {
		t.Fatalf("selections=%d, endpoint reads=%v", len(paths), p.reads)
	}
}

func (p samplingTestPool) Changed() <-chan struct{} { return nil }
func (p samplingTestPool) Current(target string) []upstreamrequest.Candidate {
	return p[target]
}
func (p samplingTestPool) Candidates(_ context.Context, target string) ([]upstreamrequest.Candidate, error) {
	return p.Current(target), nil
}

func TestProbePlanBorrowsOnlyForUnknownIPs(t *testing.T) {
	for _, op := range []Operation{Catalog, PlaybackURL} {
		t.Run(string(op), func(t *testing.T) {
			other := PlaybackURL
			if op == PlaybackURL {
				other = Catalog
			}
			pool := samplingTestPool{}
			for _, source := range []Operation{op, other} {
				target := entry(source, routeIDs(source)[0])
				for i := range 7 {
					ip := "192.0.2." + strconv.Itoa(i+1)
					pool[target] = append(pool[target], upstreamrequest.Candidate{
						ID: string(source) + ip, IP: ip, Mode: "direct", Transport: transportFunc(fixture),
					})
				}
			}
			ch := upstreamrequest.NewChannel()
			ch.Publish(pool)
			route := routeIDs(op)[0]
			cs := pool[entry(op, route)]
			video := make(upstreamrequest.ProbeSpeeds)
			for _, c := range cs[:5] {
				video[c.IP] = 1
			}
			m, err := NewMonitor(Options{Channel: ch, VideoProbeSpeeds: func() upstreamrequest.ProbeSpeeds { return video }})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			now := time.Now()
			record := func(source Operation, i int, state string, age time.Duration) {
				m.record(observation{op: source, route: routeIDs(source)[0], channel: string(source) + cs[i].IP,
					at: now.Add(-age), state: state, duration: time.Second})
			}
			record(op, 0, "available", 0)
			record(op, 1, "timeout", 0)
			// The failure has expired, but the preceding success is still live.
			record(op, 2, "available", 2*time.Minute)
			record(op, 2, "timeout", time.Minute)
			record(op, 4, "available", m.policy.Lifetime)
			record(op, 5, "timeout", m.policy.FailureLifetime)
			for _, i := range []int{0, 1, 2, 3, 5} {
				record(other, i, "available", 0)
			}
			record(other, 6, "available", m.policy.Lifetime)

			// A unit exponential draw exposes each weight as 1/priority.
			plan := m.probePlan(op, route, cs, m.policy.RequestTimeout, func() float64 { return 1 })
			want := []float64{8, 1, 1, 1.5, 1, 1, .5}
			for _, c := range plan {
				if c.priority != 1/want[c.index] {
					t.Errorf("path %d: weight %g, want %g", c.index, 1/c.priority, want[c.index])
				}
			}
			if paths := m.RequestSelections(op, Constraints{}); len(paths) != 1 || paths[0].Channel.IP != cs[0].IP {
				t.Fatal("probe hints changed the validated business paths")
			}
		})
	}
}

func sampledMonitor(t *testing.T, request func(int, *http.Request) (*http.Response, error), extraTargets ...string) *Monitor {
	t.Helper()
	var paths []upstreamrequest.Candidate
	for i := range 100 {
		paths = append(paths, upstreamrequest.Candidate{ID: strconv.Itoa(i), Mode: "direct", Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			return request(i, r)
		})})
	}
	channel := upstreamrequest.NewChannel()
	pool := samplingTestPool{entry(Catalog, "api"): paths}
	for _, target := range extraTargets {
		pool[target] = paths
	}
	channel.Publish(pool)
	m, err := NewMonitor(Options{Channel: channel})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func TestCatalogSamplingPublishesEarlyAndRenewsWinner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		seen := make(map[int]bool)
		running, peak := 0, 0
		m := sampledMonitor(t, func(i int, r *http.Request) (*http.Response, error) {
			mu.Lock()
			if seen[i] {
				t.Errorf("repeated candidate %d in one round", i)
			}
			seen[i] = true
			running++
			peak = max(peak, running)
			mu.Unlock()
			time.Sleep(2 * time.Second)
			mu.Lock()
			running--
			mu.Unlock()
			return fixture(r)
		})
		for round := range 2 {
			previous, warm := m.Recommended(Catalog)
			started := time.Now()
			done := make(chan error, 1)
			go func() { done <- m.CheckSelected(t.Context(), CheckCatalog) }()
			synctest.Wait()
			if warm {
				id, _ := strconv.Atoi(previous.Channel.ID)
				mu.Lock()
				startedWinner := seen[id]
				mu.Unlock()
				if !startedWinner {
					t.Fatalf("winner %d missing from first wave", id)
				}
			}
			time.Sleep(2 * time.Second)
			synctest.Wait()
			if _, ok := m.Recommended(Catalog); !ok {
				t.Fatal("no recommendation after first complete reads")
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if len(seen) < probeSuccesses || len(seen) > probeSuccesses+probeParallel-1 || peak != probeParallel || running != 0 {
				t.Fatalf("round %d probed %d, peak %d, running %d", round, len(seen), peak, running)
			}
			if time.Since(started) > 4*time.Second {
				t.Fatal("healthy sample did not converge in two waves")
			}
			clear(seen)
		}
	})
}

func TestCatalogSamplingBoundsUnusablePool(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		t.Run(strconv.FormatBool(stalled), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := sampledMonitor(t, func(_ int, r *http.Request) (*http.Response, error) {
					if stalled {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					return response(503, ""), nil
				})
				start := time.Now()
				if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
					t.Fatal(err)
				}
				failures := 0
				for _, r := range m.Results(Catalog) {
					switch r.State {
					case "unavailable", "stale": // Early timeouts can reach FailureLifetime during the round.
						failures++
					case "unknown":
					default:
						t.Fatalf("unexpected state %q", r.State)
					}
				}
				if failures == 0 || failures > probeAttempts || (!stalled && failures != probeAttempts) {
					t.Fatalf("unexpected number of failed candidates %d", failures)
				}
				if elapsed := time.Since(start); elapsed > 37500*time.Millisecond {
					t.Fatalf("stalled round took %s", elapsed)
				}
			})
		})
	}
}

func TestCatalogSamplingFindsSlowFallbackWhenWinnerFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := sampledMonitor(t, func(i int, r *http.Request) (*http.Response, error) {
			if i == 0 {
				return response(http.StatusServiceUnavailable, ""), nil
			}
			select {
			case <-time.After(9 * time.Second):
				return fixture(r)
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		m.mu.Lock()
		m.record(observation{op: Catalog, route: "api", channel: "0", state: "available", duration: time.Second, at: time.Now()})
		m.preferences = map[Operation]*preference{Catalog: {current: "api/0"}}
		m.mu.Unlock()
		if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
			t.Fatal(err)
		}
		if s, ok := m.Recommended(Catalog); !ok || s.Channel.ID == "0" {
			t.Fatalf("no measured fallback after winner failed: %+v", s)
		}
	})
}

func TestCatalogSamplingPreservesObservationsUntilFullTimeout(t *testing.T) {
	for _, tc := range []struct {
		name         string
		priorRead    time.Duration
		fullTimeouts int
	}{
		{"round deadline", 16 * time.Second, probeParallel},
		{"exploration deadline", time.Second, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := atomic.Int32{}
				m := sampledMonitor(t, func(_ int, r *http.Request) (*http.Response, error) {
					attempts.Add(1)
					<-r.Context().Done()
					return nil, r.Context().Err()
				})
				previous := time.Now().Add(-time.Minute)
				m.mu.Lock()
				for i := range 100 {
					m.record(observation{op: Catalog, route: "api", channel: strconv.Itoa(i), state: "available", duration: tc.priorRead, at: previous})
				}
				m.mu.Unlock()
				if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
					t.Fatal(err)
				}
				failures := 0
				for _, r := range m.Results(Catalog) {
					if r.State == "unavailable" && r.Reason == "timeout" {
						failures++
					} else if r.State != "available" || r.ObservedAt != previous || r.ValidUntil != previous.Add(m.policy.Lifetime) {
						t.Fatalf("unfinished observation changed: %+v", r)
					}
				}
				if failures != tc.fullTimeouts || int(attempts.Load()) <= failures {
					t.Fatalf("got %d timeouts from %d attempts, want %d full timeouts", failures, attempts.Load(), tc.fullTimeouts)
				}
			})
		})
	}
}

func TestCatalogSamplingSchedulesRenewalForWinner(t *testing.T) {
	m := sampledMonitor(t, nil)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, at := range map[string]time.Time{"0": now, "1": now.Add(-m.policy.Lifetime + time.Second)} {
		m.record(observation{op: Catalog, route: "api", channel: id, state: "available", duration: time.Second, at: at})
	}
	m.preferences = map[Operation]*preference{Catalog: {current: "api/0"}}
	m.nextCheck = now.Add(m.policy.Interval)
	m.scheduleCandidatesLocked(m.channel.Snapshot().Candidates)
	if m.nextCheck.Before(now.Add(4 * time.Minute)) {
		t.Fatalf("unselected alternative triggered premature renewal at %v", m.nextCheck)
	}
}

func TestPlaybackCheckRenewsCurrentCatalogRecommendation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		m := sampledMonitor(t, func(_ int, r *http.Request) (*http.Response, error) {
			probes.Add(1)
			return fixture(r)
		})
		now := time.Now()
		// The DNS winner has left the pool since the last catalog check.
		// Two presets remain healthy; path 1 is faster.
		m.preferences = map[Operation]*preference{Catalog: {current: "api/expired-dns"}}
		m.record(observation{op: Catalog, route: "api", channel: "1", state: "available", duration: time.Second, at: now.Add(-4 * time.Minute)})
		m.record(observation{op: Catalog, route: "api", channel: "2", state: "available", duration: 2 * time.Second, at: now.Add(-5 * time.Minute)})
		m.songID, m.songAt = 42, now
		m.nextCheck = now.Add(m.policy.Interval)
		if err := m.Start(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // The automatic scheduler is waiting on its previous timer.
		if err := m.CheckSelected(t.Context(), CheckPlayback); err != nil {
			t.Fatal(err)
		}
		winner, ok := m.Recommended(Catalog)
		if !ok || winner.Channel.ID != "1" {
			t.Fatalf("wrong recommendation: %+v", winner)
		}
		margin := min(m.policy.Lifetime/3, 2*m.policy.RequestTimeout+m.policy.ResourceTimeout)
		due := winner.Result.ObservedAt.Add(m.policy.Lifetime - margin)
		if got := m.Snapshot().NextCheck; !got.Equal(due) {
			t.Fatalf("scheduled %v, want %v", got, due)
		}
		time.Sleep(time.Until(due))
		synctest.Wait()
		if probes.Load() == 0 {
			t.Fatal("scheduler slept past the current recommendation's renewal")
		}
	})
}

func TestPlaybackSamplingUsesItsOwnObservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		m := sampledMonitor(t, func(i int, r *http.Request) (*http.Response, error) {
			probes.Add(1)
			if r.URL.Scheme != "http" || r.URL.Query().Get("id") != "42" {
				t.Errorf("wrong playback target %v", r.URL)
			}
			// The old playback leader now returns no usable URL.
			if i == 1 {
				return response(302, ""), nil
			}
			time.Sleep(time.Second)
			return fixture(r)
		}, entry(PlaybackURL, "cf"))
		m.mu.Lock()
		now := time.Now()
		m.songID, m.songAt = 42, now
		m.record(observation{op: Catalog, route: "api", channel: "1", state: "available", duration: time.Second, at: now})
		m.record(observation{op: PlaybackURL, route: "cf", channel: "1", songID: 42, state: "available", duration: time.Second, at: now})
		m.preferences = map[Operation]*preference{PlaybackURL: {current: "cf/1"}}
		m.mu.Unlock()
		if err := m.CheckSelected(t.Context(), CheckPlayback); err != nil {
			t.Fatal(err)
		}
		winner, ok := m.Recommended(PlaybackURL)
		if !ok || winner.Channel.ID == "1" || winner.Result.SampleSongID != 42 || winner.Result.Scheme != "http" {
			t.Fatalf("wrong playback selection: %+v", winner)
		}
		if n := probes.Load(); n < probeSuccesses || n > probeSuccesses+probeParallel {
			t.Fatalf("probed %d of 100", n)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if got := m.resultKeyLocked(PlaybackURL, "cf", string(PlaybackURL)+"/cf/1", time.Now()); got.State != "unavailable" {
			t.Errorf("invalid playback response: %+v", got)
		}
		if got := m.resultKeyLocked(Catalog, "api", string(Catalog)+"/api/1", time.Now()); got.State != "available" {
			t.Errorf("playback changed catalog observation: %+v", got)
		}
	})
}
