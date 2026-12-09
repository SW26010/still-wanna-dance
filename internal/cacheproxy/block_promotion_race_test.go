package cacheproxy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// The fixture gates each response at its first body read, after real Range
// validation and route selection. A false answer produces a truncated body.
type promotionRaceBody struct {
	ctx      context.Context
	data     string
	ip       string
	span     string
	entered  chan<- *promotionRaceBody
	finish   chan bool
	closed   chan struct{}
	closing  <-chan struct{}
	closeOne sync.Once
	reader   *strings.Reader
}

func TestBlockingPromotionDuringTCPHeaderWait(t *testing.T) {
	for _, invalidRedirect := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed_entity_redirect_%t", invalidRedirect), func(t *testing.T) {
			const host = "play.udon.dance"
			data := strings.Repeat("b", int(DefaultBlockSize))
			target := videoURL(data)
			span := fmt.Sprintf("bytes=0-%d", len(data)-1)
			oldStarted, newStarted := make(chan struct{}, 1), make(chan struct{}, 1)
			oldCanceled, serveOld := make(chan struct{}, 1), make(chan struct{})
			released := make(chan struct{}, 3)
			var calls atomic.Int32
			upstream := func(old bool) *http.Transport {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if got := r.Header.Get("Range"); got != span || r.Host != host {
						t.Errorf("upstream received Range %q Host %q", got, r.Host)
					}
					if old {
						oldStarted <- struct{}{}
						// Holding the response headers keeps http.Transport inside RoundTrip.
						select {
						case <-r.Context().Done():
							oldCanceled <- struct{}{}
							return
						case <-serveOld:
						case <-t.Context().Done():
							return
						}
					} else {
						newStarted <- struct{}{}
						if invalidRedirect {
							http.Redirect(w, r, videoURL("different entity"), http.StatusFound)
							return
						}
					}
					serveFixtureContent(w, r, data)
				}))
				t.Cleanup(server.Close)
				tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
				}}
				t.Cleanup(tr.CloseIdleConnections)
				return tr
			}
			history := NewDownloadRoutes(true, "")
			history.policyDraw = func() float64 { return 0 } // Start on the deliberately stalled transport.
			routes := routeFixture{
				{Host: host, Mode: "direct", IP: "192.0.2.1", Transport: upstream(true)},
				{Host: host, Mode: "direct", IP: "198.51.100.2", Transport: upstream(false)},
			}
			s, _ := setup(t, nil, func(c *Config) {
				c.DownloadConcurrencySoftLimit = 1
				c.DownloadRoutes, c.DirectCandidates = history, routes
				c.BeginResourceLoad = func() func() { return func() { released <- struct{}{} } }
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			await := func(signal <-chan struct{}, description string) {
				t.Helper()
				select {
				case <-signal:
				case <-ctx.Done():
					t.Fatalf("timed out waiting for %s", description)
				}
			}
			prepared := make(chan error, 1)
			go func() { _, err := s.Prefetch(ctx, target); prepared <- err }()
			await(oldStarted, "original TCP request")
			history.record(routeKey{host, routes[0].IP}, "download", DefaultBlockSize, false, 12*time.Second)
			history.record(routeKey{host, routes[1].IP}, "download", DefaultBlockSize, false, 200*time.Millisecond)
			done := make(chan *responseRecorder, 1)
			go func() { done <- requestContext(ctx, s, http.MethodGet, target, map[string]string{"Range": span}) }()
			await(newStarted, "alternate TCP request")
			if invalidRedirect {
				await(released, "alternate redirect response to close")
				close(serveOld)
			} else {
				await(oldCanceled, "remote observation of original HTTP request cancellation")
			}
			response := <-done
			if response.aborted || response.Code != http.StatusPartialContent || response.Body.String() != data {
				t.Fatalf("GET received %d bytes with status %d", response.Body.Len(), response.Code)
			}
			if err := <-prepared; err != nil || calls.Load() != 2 {
				t.Fatalf("prefetch err=%v, total upstream TCP requests=%d", err, calls.Load())
			}
			for _, row := range history.Snapshot() {
				if row.IP == routes[0].IP && row.Failed {
					t.Fatalf("healthy original IP penalized: %+v", row)
				}
			}
		})
	}
}

func (b *promotionRaceBody) Read(p []byte) (int, error) {
	if b.reader == nil {
		b.entered <- b
		select {
		case valid := <-b.finish:
			data := b.data
			if !valid {
				// Failed transfers need a positive measured duration to enter route history.
				time.Sleep(time.Millisecond)
				data = "truncated"
			}
			b.reader = strings.NewReader(data)
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
	}
	return b.reader.Read(p)
}

func (b *promotionRaceBody) Close() error {
	b.closeOne.Do(func() {
		close(b.closed)
		if b.closing != nil {
			<-b.closing
		}
	})
	return nil
}

func checkRaceAttemptTimeout(t *testing.T, ctx context.Context, beforeStart time.Time, want time.Duration) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok || deadline.Before(beforeStart.Add(want)) || deadline.After(time.Now().Add(want)) {
		t.Errorf("HTTP deadline %v, want a %s attempt started after %v", deadline, want, beforeStart)
	}
}

func TestBlockRaceWaitsForAnEligibleIndependentMeasuredRoute(t *testing.T) {
	const host = "example.test"
	h := NewDownloadRoutes(true, "")
	old := &networkAttempt{history: h, key: routeKey{host, "2001:db8::1"}, reserved: true}
	candidate := func(ip string) upstreamrequest.Candidate {
		return upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip, Transport: http.DefaultTransport}
	}
	alias, cooling, tried, expired := candidate("2001:0db8::1"), candidate("192.0.2.1"), candidate("192.0.2.2"), candidate("192.0.2.3")
	expired.ValidUntil = time.Now().Add(-time.Minute)
	waiting, fresh := candidate("192.0.2.4"), candidate("192.0.2.5")
	for _, c := range []upstreamrequest.Candidate{alias, cooling, tried, expired, waiting} {
		h.record(routeKey{host, c.IP}, "download", DefaultBlockSize, false, 100*time.Millisecond)
	}
	h.record(routeKey{host, cooling.IP}, "download", 0, true, time.Second)
	until := time.Now().Add(2 * time.Second)
	cursor := &resourceCandidates{target: "target", routeProgress: &routeProgress{tried: map[string]bool{tried.IP: true}}}
	attempts := &resourceAttempts{paths: map[methodKey]retryBackoff{{cursor.target, waiting.IP}: {until: until}}}
	candidates := []upstreamrequest.Candidate{alias, cooling, tried, expired, waiting, fresh}
	selected, wake, retry := old.reserveBlockBackup(candidates, cursor, attempts)
	if selected.Transport != nil || wake == nil || !retry.Equal(until) {
		t.Fatalf("eligible backup %v, change signal %v, next eligibility %v", selected.IP, wake, retry)
	}
	h.record(routeKey{host, fresh.IP}, "download", DefaultBlockSize, false, time.Second)
	select {
	case <-wake:
	default:
		t.Fatal("first full observation did not wake a promoted block")
	}
	selected, _, _ = old.reserveBlockBackup(candidates, cursor, attempts)
	if selected.IP != fresh.IP || selected.remaining != 1 || h.entries[routeKey{host, fresh.IP}].inFlight != 1 {
		t.Fatalf("reserved %s with %d paths, want the newly measured IP as the sole path", selected.IP, selected.remaining)
	}
	h.release(routeKey{host, fresh.IP})
	candidates = append(candidates, candidate("192.0.2.6"))
	selected, _, _ = old.reserveBlockBackup(candidates, cursor, attempts)
	if selected.IP != fresh.IP || selected.remaining != 2 {
		t.Fatalf("reserved %s with %d paths, want the measured IP and an untried serial fallback", selected.IP, selected.remaining)
	}
	h.release(routeKey{host, fresh.IP})
}

func TestPromotedRaceKeepsBothAttemptsWhenReaderLeavesPrefetch(t *testing.T) {
	const host = "play.udon.dance"
	data := strings.Repeat("p", int(DefaultBlockSize))
	target := videoURL(data)
	entered := make(chan *promotionRaceBody, 4)
	var calls atomic.Int32
	var routes routeFixture
	for _, ip := range []string{"192.0.2.1", "198.51.100.2"} {
		routes = append(routes, upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip,
			Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				resp := fixtureRangeResponse(r, data)
				resp.Body = &promotionRaceBody{ctx: r.Context(), data: data, ip: ip, entered: entered,
					finish: make(chan bool, 1), closed: make(chan struct{})}
				return resp, nil
			}),
		})
	}
	history, logs := NewDownloadRoutes(true, ""), new(logCapture)
	history.policyDraw = func() float64 { return 0 }
	s, _ := setup(t, nil, func(c *Config) {
		c.DownloadConcurrencySoftLimit = 1
		c.DownloadRoutes, c.DirectCandidates = history, routes
		c.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	prepared := make(chan error, 1)
	go func() { _, err := s.Prefetch(ctx, target); prepared <- err }()
	old := receiveDemandEvent(t, entered)
	history.record(routeKey{host, old.ip}, "download", DefaultBlockSize, false, 12*time.Second)
	history.record(routeKey{host, routes[1].IP}, "download", DefaultBlockSize, false, 200*time.Millisecond)
	readerCtx, cancelReader := context.WithCancel(ctx)
	defer cancelReader()
	readerDone := make(chan *responseRecorder, 1)
	beforeBackup := time.Now()
	go func() { readerDone <- requestContext(readerCtx, s, http.MethodGet, target, nil) }()
	backup := receiveDemandEvent(t, entered)
	checkRaceAttemptTimeout(t, backup.ctx, beforeBackup, s.cfg.DownloadTimeout)
	cancelReader()
	if r := receiveDemandEvent(t, readerDone); r.Body.String() == data {
		t.Fatal("canceled reader received a still gated block")
	}
	key := downloadTaskKey(videoKey(data), int64(len(data)), 0)
	obs := s.scheduler.Observation()
	if obs.Active != 1 || !obs.Tasks[key].Running || obs.Tasks[key].Readers != 0 || old.ctx.Err() != nil || backup.ctx.Err() != nil {
		t.Fatalf("reader release retired a needed transfer: %+v old=%v backup=%v", obs, old.ctx.Err(), backup.ctx.Err())
	}
	// Both responses are now allowed to complete. Only the winner may publish.
	old.finish <- true
	backup.finish <- true
	if err := receiveDemandEvent(t, prepared); err != nil {
		t.Fatal(err)
	}
	got := requestContext(ctx, s, http.MethodGet, target, nil)
	if got.Code != http.StatusOK || got.Body.String() != data || calls.Load() != 2 {
		t.Fatalf("cached GET returned status %d, size %d after %d upstream calls", got.Code, got.Body.Len(), calls.Load())
	}
	events := map[string]int{}
	for _, r := range logs.records(t) {
		if name, ok := r["event_name"].(string); ok {
			events[name]++
		}
	}
	for _, name := range []string{"block_race_finished", "download_published", "prefetch_finished"} {
		if events[name] != 1 {
			t.Errorf("%s recorded %d times, want one", name, events[name])
		}
	}
}

func TestBlockingPromotionRacesWithinExistingDownload(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first      int
		failsFirst bool
		bothFail   bool
	}{
		{"original-wins", 0, false, false},
		{name: "one-byte-left"},
		{"alternate-wins", 1, false, false},
		{"original-fails", 0, true, false},
		{"alternate-fails", 1, true, false},
		{"both-fail-block-retries", 0, true, true},
		{name: "server-stop"},
		{name: "serve-before-loser-cleanup", first: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const host = "play.udon.dance"
			ips := []string{"192.0.2.1", "198.51.100.2", "203.0.113.3"}
			data := strings.Repeat("a", int(DefaultBlockSize))
			target := videoURL(data)
			span := fmt.Sprintf("bytes=0-%d", len(data)-1)
			entered := make(chan *promotionRaceBody, 8)
			cleanupGate := make(chan struct{})
			finishCleanup := sync.OnceFunc(func() { close(cleanupGate) })
			defer finishCleanup()
			history := NewDownloadRoutes(true, "")
			history.policyDraw = func() float64 { return 0 }
			var calls atomic.Int32
			var routes routeFixture
			for _, ip := range ips {
				routes = append(routes, upstreamrequest.Candidate{
					Host: host, Mode: "direct", IP: ip,
					Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						calls.Add(1)
						resp := fixtureRangeResponse(r, data)
						body := &promotionRaceBody{ctx: r.Context(), data: data, ip: ip,
							span: r.Header.Get("Range"), entered: entered,
							finish: make(chan bool, 1), closed: make(chan struct{})}
						if tc.name == "serve-before-loser-cleanup" && ip == ips[0] {
							body.closing = cleanupGate
						}
						resp.Body = body
						if tc.name == "one-byte-left" && ip == ips[0] {
							tail := len(data) - 1
							body.data = data[tail:]
							resp.Body = struct {
								io.Reader
								io.Closer
							}{io.MultiReader(strings.NewReader(data[:tail]), body), body}
						}
						return resp, nil
					}),
				})
			}
			s, _ := setup(t, nil, func(c *Config) {
				c.DownloadConcurrencySoftLimit = 1
				c.DownloadRoutes = history
				c.DirectCandidates = routes
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			wake := make(chan struct{}, 1)
			stop := s.scheduler.WatchChanges(wake)
			defer stop()
			next := func(want string) *promotionRaceBody {
				t.Helper()
				select {
				case b := <-entered:
					if b.ip != want || b.span != span {
						t.Fatalf("upstream got %s %s, want %s %s", b.ip, b.span, want, span)
					}
					return b
				case <-ctx.Done():
					t.Fatalf("waiting for upstream %s: %v", want, ctx.Err())
					return nil
				}
			}
			waitClosed := func(b *promotionRaceBody) {
				t.Helper()
				select {
				case <-b.closed:
				case <-ctx.Done():
					t.Fatalf("upstream body %s still open", b.ip)
				}
			}
			prefetchDone := make(chan error, 1)
			go func() { _, err := s.Prefetch(ctx, target); prefetchDone <- err }()
			original := next(ips[0])
			// Completed transfers concurrent with this prefetch established a
			// fast second route and a slower spare for ordinary retry.
			for i, duration := range []time.Duration{12 * time.Second, 200 * time.Millisecond, 8 * time.Second} {
				if tc.name == "one-byte-left" && i == 0 {
					duration = 100 * time.Millisecond
				}
				history.record(routeKey{host, ips[i]}, "download", DefaultBlockSize, false, duration)
			}
			taskKey := downloadTaskKey(videoKey(data), int64(len(data)), 0)
			if obs := s.scheduler.Observation(); obs.Active != 1 || obs.Tasks[taskKey].Readers != 0 {
				t.Fatal("prefetch did not start as one ordinary block", obs)
			}
			readers := make(chan *responseRecorder, 2)
			read := func() { readers <- requestContext(ctx, s, http.MethodGet, target, map[string]string{"Range": span}) }
			beforeBackup := time.Now()
			go read()
			alternate := next(ips[1])
			go read()
			for {
				obs := s.scheduler.Observation()
				if obs.Active != 1 || obs.Open != 1 || len(obs.Tasks) != 1 {
					t.Fatal("block-internal race changed global budget", obs)
				}
				if obs.Tasks[taskKey].Readers == 2 {
					break
				}
				select {
				case <-wake:
				case <-ctx.Done():
					t.Fatal("two GETs did not join the same blocked read", obs)
				}
			}
			s.requests.mu.Lock()
			activeHTTP := s.requests.active
			s.requests.mu.Unlock()
			if activeHTTP != 2 {
				t.Fatalf("two gated HTTP attempts within one scheduled block, got %d", activeHTTP)
			}

			legs := []*promotionRaceBody{original, alternate}
			if tc.name == "server-stop" {
				s.cancel()
				waitClosed(original)
				waitClosed(alternate)
				if err := <-prefetchDone; err == nil {
					t.Fatal("stopped prefetch reported successful publication")
				}
				for range 2 {
					select {
					case r := <-readers:
						if r.Body.String() == data {
							t.Fatal("stopped race delivered an unvalidated block")
						}
					case <-ctx.Done():
						t.Fatal("stopped reads did not return")
					}
				}
				if calls.Load() != 2 {
					t.Fatalf("server stop started a replacement: %d requests", calls.Load())
				}
				for _, row := range history.Snapshot() {
					if row.Failed {
						t.Fatalf("server stop penalized %s", row.IP)
					}
				}
				return
			}
			first, other := legs[tc.first], legs[1-tc.first]
			first.finish <- !tc.failsFirst
			waitClosed(first)
			wantCalls := int32(2)
			if tc.failsFirst {
				if err := other.ctx.Err(); err != nil {
					t.Fatal("the failed leg canceled the surviving request", err)
				}
				if tc.first == 0 {
					// The third IP is still available even though this branch
					// must finish before the block retries.
					checkRaceAttemptTimeout(t, other.ctx, beforeBackup, alternateIPLimit)
				}
				other.finish <- !tc.bothFail
				if tc.bothFail {
					waitClosed(other)
					next(ips[2]).finish <- true
					wantCalls++
				}
			}
			waitClosed(other)
			for range 2 {
				select {
				case r := <-readers:
					if r.aborted || r.Code != http.StatusPartialContent || r.Body.String() != data {
						t.Fatalf("reader got status %d, %d bytes, aborted=%v", r.Code, r.Body.Len(), r.aborted)
					}
				case <-ctx.Done():
					t.Fatal("valid block did not wake both readers")
				}
			}
			if tc.name == "serve-before-loser-cleanup" {
				if got := s.scheduler.Observation().Active; got != 1 {
					t.Fatalf("released the block before the losing body had closed, active=%d", got)
				}
				finishCleanup()
			}
			if err := <-prefetchDone; err != nil {
				t.Fatal(err)
			}
			if calls.Load() != wantCalls {
				t.Fatalf("got %d requests, want %d", calls.Load(), wantCalls)
			}
			var failed []string
			for _, row := range history.Snapshot() {
				if row.Failed {
					failed = append(failed, row.IP)
				}
			}
			slices.Sort(failed)
			var wantFailed []string
			if tc.bothFail {
				wantFailed = ips[:2]
			} else if tc.failsFirst {
				wantFailed = []string{first.ip}
			}
			if !slices.Equal(failed, wantFailed) {
				t.Fatalf("network failures %v, want %v", failed, wantFailed)
			}
			history.mu.Lock()
			defer history.mu.Unlock()
			for _, ip := range failed {
				if outcome := history.entries[routeKey{host, ip}].policy.own; outcome.wasteMiB <= 0 {
					t.Errorf("truncated block on %s has no discarded bytes: %+v", ip, outcome)
				}
			}
		})
	}
}
