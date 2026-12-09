package cacheproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

func TestVideoBlockFirstRouteAfterColdDiscovery(t *testing.T) {
	const host = "play.udon.dance"
	for _, tc := range []struct {
		draw float64
		want string
	}{{.25, "192.0.2.2"}, {.75, "192.0.2.3"}} {
		t.Run(tc.want, func(t *testing.T) {
			history := NewDownloadRoutes(true, "")
			var draws, discoveries atomic.Int32
			history.policyDraw = func() float64 { draws.Add(1); return tc.draw }
			var paths routeFixture
			var calls []string
			for i := range 5 {
				ip := fmt.Sprintf("192.0.2.%d", i+1)
				paths = append(paths, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct",
					Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						calls = append(calls, ip)
						return fixtureRangeResponse(r, payload), nil
					})})
			}
			paths[3].ValidUntil = time.Now().Add(-time.Second)
			paths[4].Host = "another.example"
			s, _ := setup(t, nil, func(c *Config) {
				c.DownloadRoutes = history
				c.DirectCandidates = coldRouteFixture{discover: func(context.Context) ([]upstreamrequest.Candidate, error) {
					discoveries.Add(1)
					return paths, nil
				}}
			})
			// The first pinned path is under a real retry backoff. Two equally
			// unknown, eligible candidates remain at initial dispatch.
			history.record(routeKey{host, paths[0].IP}, "download", 0, true, time.Second)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result := requestContext(ctx, s, http.MethodGet, videoURL(payload), nil)
			assertResponse(t, result, http.StatusOK, payload)
			if !slices.Equal(calls, []string{tc.want}) || draws.Load() != 1 || discoveries.Load() != 1 {
				t.Fatalf("calls=%v after %d discoveries and %d first-route draws", calls, discoveries.Load(), draws.Load())
			}
		})
	}
}

func TestRedirectFromOrdinaryDialDoesNotRedrawFirstRoute(t *testing.T) {
	const host = "play.udon.dance"
	origin := videoURL(payload)
	redirect := origin + "&target=renewed"
	history := NewDownloadRoutes(true, "")
	var draws, discoveries atomic.Int32
	history.policyDraw = func() float64 { draws.Add(1); return .99 }
	var paths routeFixture
	var calls []string
	for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
		paths = append(paths, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct",
			Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, ip)
				return fixtureRangeResponse(r, payload), nil
			})})
	}
	s, _ := setup(t, nil, func(c *Config) {
		c.DownloadRoutes = history
		c.DirectCandidates = coldRouteFixture{discover: func(context.Context) ([]upstreamrequest.Candidate, error) {
			if discoveries.Add(1) == 1 {
				return nil, nil // The origin falls back to the ordinary transport.
			}
			return paths, nil
		}}
	})
	s.client.Transport = resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, "ordinary")
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {redirect}}, Body: http.NoBody, Request: r}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := s.Prefetch(ctx, origin); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"ordinary", paths[0].IP}) || discoveries.Load() != 2 || draws.Load() != 0 {
		t.Fatalf("calls=%v discoveries=%d draws=%d", calls, discoveries.Load(), draws.Load())
	}
}

func TestConcurrentVideoBlocksDrawFirstRoutesIndependently(t *testing.T) {
	const host = "play.udon.dance"
	const blockSize = 1024
	body := strings.Repeat("p", 2*blockSize)
	type attempt struct{ ip, span string }
	started := make(chan attempt, 4)
	finish := make(chan struct{})
	var draws atomic.Int32
	history := NewDownloadRoutes(true, "")
	history.policyDraw = func() float64 {
		if draws.Add(1) == 1 {
			return 0
		}
		return .999999
	}
	var paths routeFixture
	for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
		paths = append(paths, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct",
			Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
				started <- attempt{ip, r.Header.Get("Range")}
				select {
				case <-finish:
					return fixtureRangeResponse(r, body), nil
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			})})
	}
	s, _ := setup(t, nil, func(c *Config) {
		c.DownloadRoutes, c.DirectCandidates = history, paths
		c.BlockSize, c.DownloadConcurrencySoftLimit, c.DownloadGrowInterval = blockSize, 2, 0
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.Prefetch(ctx, videoURL(body)); done <- err }()
	a, b := receiveDemandEvent(t, started), receiveDemandEvent(t, started)
	if a.ip == b.ip || a.span == b.span {
		t.Fatalf("expected two blocks on separately drawn routes, got %+v, %+v", a, b)
	}
	close(finish)
	if err := receiveDemandEvent(t, done); err != nil || draws.Load() != 2 || len(started) != 0 {
		t.Fatalf("prefetch err=%v after %d draws and %d extra transports", err, draws.Load(), len(started))
	}
}

// Just as with the production pool, a completed discovery also makes its
// candidates visible to the watcher of an in-flight request.
type pendingRouteDiscovery struct {
	routeFixture
	started, ready chan struct{}
}

func (f pendingRouteDiscovery) Current(string) []upstreamrequest.Candidate {
	select {
	case <-f.ready:
		return f.routeFixture
	default:
		return nil
	}
}

func (f pendingRouteDiscovery) Candidates(ctx context.Context, _ string) ([]upstreamrequest.Candidate, error) {
	close(f.started)
	select {
	case <-f.ready:
		return f.routeFixture, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestFirstRouteUsesReadThatArrivedDuringDiscovery(t *testing.T) {
	const host, slow, fast = "play.udon.dance", "192.0.2.1", "192.0.2.2"
	for _, tc := range []struct {
		name, want string
		reader     bool
	}{{"prefetch", slow, false}, {"reader-joins", fast, true}} {
		t.Run(tc.name, func(t *testing.T) {
			history := NewDownloadRoutes(true, "")
			history.policyDraw = func() float64 { return .33 }
			var paths routeFixture
			calls := make(chan string, 3)
			headers := make(chan struct{})
			for _, ip := range []string{slow, fast} {
				paths = append(paths, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct",
					Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						calls <- ip
						select {
						case <-headers:
							return fixtureRangeResponse(r, payload), nil
						case <-r.Context().Done():
							return nil, r.Context().Err()
						}
					})})
			}
			dns := pendingRouteDiscovery{paths, make(chan struct{}), make(chan struct{})}
			s, _ := setup(t, nil, func(c *Config) {
				c.DownloadRoutes = history
				c.DirectCandidates = dns
			})
			for range 32 {
				history.record(routeKey{host, slow}, "download", DefaultBlockSize, false, 8*time.Second)
				history.record(routeKey{host, fast}, "download", DefaultBlockSize, false, 100*time.Millisecond)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			wake := make(chan struct{}, 1)
			stop := s.scheduler.WatchChanges(wake)
			defer stop()
			target := videoURL(payload)
			prepared := make(chan error, 1)
			go func() { _, err := s.Prefetch(ctx, target); prepared <- err }()
			receiveDemandEvent(t, dns.started)
			read := make(chan string, 1)
			key := downloadTaskKey(videoKey(payload), int64(len(payload)), 0)
			if tc.reader {
				// Use the same missing-block reader as playback without adding a
				// GET source. This isolates the real wait from any planned need-by.
				s.mu.Lock()
				reader := s.flights[videoKey(payload)].spool.reader(ctx, int64(len(payload)))
				s.mu.Unlock()
				defer reader.Close()
				go func() {
					body, err := io.ReadAll(reader)
					if err != nil {
						read <- err.Error()
						return
					}
					read <- string(body)
				}()
				for s.scheduler.Observation().Tasks[key].Readers == 0 {
					select {
					case <-wake:
					case <-ctx.Done():
						t.Fatal("missing-block reader did not join prefetch during DNS discovery")
					}
				}
			}
			// No media duration supplies a deadline. Only the presence of the
			// waiting reader changes the two dispatches, at the same random draw.
			if need := s.scheduler.TaskNeedBy(key); !need.IsZero() {
				t.Fatal("unexpected source deadline", need)
			}
			close(dns.ready)
			if got := receiveDemandEvent(t, calls); got != tc.want {
				t.Fatalf("first route %s, expected %s", got, tc.want)
			}
			if tc.reader {
				// Both IPs are now available to the watcher. Keep the primary
				// pending to expose a duplicate race for the already-served wait.
				select {
				case extra := <-calls:
					t.Fatalf("started a backup on %s for a wait included in first dispatch", extra)
				case <-time.After(50 * time.Millisecond):
				}
			}
			close(headers)
			if err := receiveDemandEvent(t, prepared); err != nil {
				t.Fatal(err)
			}
			if tc.reader && receiveDemandEvent(t, read) != payload {
				t.Fatal("waiting reader did not receive the valid block")
			}
			if len(calls) != 0 {
				t.Fatalf("extra requests after initial selection: %d", len(calls))
			}
		})
	}
}
