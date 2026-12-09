package cacheproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// Keep all transports in-process so the clock can advance when both branches block.
func redirectRaceServer(t *testing.T, routes routeFixture, history *DownloadRoutes) *Server {
	t.Helper()
	c := fixtureConfig()
	prepareFixtureResources(t, &c, t.TempDir(), true)
	c.DownloadConcurrencySoftLimit = 1
	c.DirectCandidates, c.DownloadRoutes = routes, history
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestPromotedBlockFollowsValidRedirect(t *testing.T) {
	for _, mode := range []string{"alternate-redirect-original-still-pending", "same-target-one-ip", "same-target-two-ips", "cooldown-expires", "cooldown-clears"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const origin, destination = "play.udon.dance", "nya.xin.moe"
				const span = "bytes=0-1048575"
				data := strings.Repeat("r", int(DefaultBlockSize))
				target := videoURL(data)
				location := strings.Replace(target, origin, destination, 1)
				h := NewDownloadRoutes(true, "")
				h.policyDraw = func() float64 { return 0 } // The first origin holds its response headers.
				originalStarted := make(chan struct{}, 1)
				allowRedirect, originalRedirectClosed := make(chan struct{}), make(chan struct{})
				originalCanceled := make(chan struct{}, 1)
				upstreamReads := make(chan *promotionRaceBody, 4)
				var originCalls, targetCalls, activeTargets atomic.Int32
				var routes routeFixture
				ips := []string{"192.0.2.1", "198.51.100.2", "192.0.2.3"}
				cooling := mode == "cooldown-expires" || mode == "cooldown-clears"
				if mode == "same-target-two-ips" || cooling {
					ips = append(ips, "198.51.100.4")
				}
				for i, ip := range ips {
					host := origin
					if i >= 2 {
						host = destination
					}
					routes = append(routes, upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip,
						Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
							if r.URL.Hostname() != host || r.Header.Get("Range") != span {
								t.Errorf("unexpected target or Range: %s %s", r.URL, r.Header.Get("Range"))
							}
							if host == destination {
								number := targetCalls.Add(1)
								if n := activeTargets.Add(1); n > int32(len(ips)-2) {
									t.Errorf("same redirect target has %d simultaneous transfers", n)
								}
								body := &promotionRaceBody{ctx: r.Context(), data: data, ip: ip,
									entered: upstreamReads, finish: make(chan bool, 1), closed: make(chan struct{})}
								if mode == "same-target-one-ip" && number == 1 {
									// A bad complete response fails block validation without a
									// network-failure cooldown on the sole IP.
									body.data += "x"
								}
								resp := fixtureRangeResponse(r, data)
								resp.Body = &rangeCountedBody{ReadCloser: body, closed: sync.OnceFunc(func() { activeTargets.Add(-1) })}
								return resp, nil
							}
							number := originCalls.Add(1)
							var body io.ReadCloser = http.NoBody
							if i == 0 && number == 1 {
								originalStarted <- struct{}{}
								select {
								case <-r.Context().Done():
									originalCanceled <- struct{}{}
									return nil, r.Context().Err()
								case <-allowRedirect:
								}
								body = &rangeCountedBody{ReadCloser: http.NoBody, closed: sync.OnceFunc(func() { close(originalRedirectClosed) })}
							}
							return &http.Response{StatusCode: http.StatusFound, Request: r,
								Header: http.Header{"Location": {location}}, Body: body}, nil
						}),
					})
				}
				s := redirectRaceServer(t, routes, h)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				prepared := make(chan error, 1)
				go func() { _, err := s.Prefetch(ctx, target); prepared <- err }()
				receiveDemandEvent(t, originalStarted)
				h.record(routeKey{origin, routes[0].IP}, "download", DefaultBlockSize, false, 12*time.Second)
				h.record(routeKey{origin, routes[1].IP}, "download", DefaultBlockSize, false, 200*time.Millisecond)
				var retryAt time.Time
				if cooling {
					retryAt = h.record(routeKey{destination, ips[3]}, "download", 0, true, time.Millisecond)
				}
				result := make(chan *responseRecorder, 1)
				beforeRedirect := time.Now()
				go func() { result <- requestContext(ctx, s, http.MethodGet, target, map[string]string{"Range": span}) }()
				first := receiveDemandEvent(t, upstreamReads)
				wantTimeout := s.cfg.DownloadTimeout
				if mode == "same-target-two-ips" {
					wantTimeout = alternateIPLimit
				}
				checkRaceAttemptTimeout(t, first.ctx, beforeRedirect, wantTimeout)
				expectedOrigins, expectedTargets := int32(2), int32(1)
				if mode != "alternate-redirect-original-still-pending" {
					close(allowRedirect)
					receiveDemandEvent(t, originalRedirectClosed)
					var second *promotionRaceBody
					if cooling {
						// Both redirects are pending. Hold A until B delivers the block.
						synctest.Wait()
						if first.ip != ips[2] || targetCalls.Load() != 1 || !time.Now().Before(retryAt) {
							t.Fatalf("expected only A before B's retry, first=%s target calls=%d time left=%v", first.ip, targetCalls.Load(), time.Until(retryAt))
						}
						if mode == "cooldown-clears" {
							h.record(routeKey{destination, ips[3]}, "download", DefaultBlockSize, false, time.Millisecond)
						} else {
							time.Sleep(time.Until(retryAt))
						}
						synctest.Wait()
						select {
						case second = <-upstreamReads:
							if second.ip != ips[3] || activeTargets.Load() != 2 {
								t.Fatalf("expected recovered B alongside A, got %s with %d active", second.ip, activeTargets.Load())
							}
						default:
							t.Fatal("B recovered but the waiting redirect did not start while A was still pending")
						}
					} else if mode == "same-target-two-ips" {
						second = receiveDemandEvent(t, upstreamReads)
						checkRaceAttemptTimeout(t, second.ctx, beforeRedirect, s.cfg.DownloadTimeout)
						if second.ip == first.ip || activeTargets.Load() != 2 {
							t.Fatalf("independent redirect routes did not race: %s %s active=%d", first.ip, second.ip, activeTargets.Load())
						}
						first.finish <- false
						receiveDemandEvent(t, first.closed)
					} else {
						expectedOrigins++ // The ordinary block retry reopens the redirect after cooldown.
						failedAt := time.Now()
						first.finish <- true // The first target sends the oversized response.
						second = receiveDemandEvent(t, upstreamReads)
						if waited := time.Since(failedAt); waited < time.Second {
							t.Fatalf("same URL and IP retried after %s, want at least its one-second backoff", waited)
						}
					}
					second.finish <- true
					expectedTargets++
				} else {
					first.finish <- true
					receiveDemandEvent(t, originalCanceled)
				}
				got := receiveDemandEvent(t, result)
				if got.aborted || got.Code != http.StatusPartialContent || got.Body.String() != data {
					t.Fatalf("invalid complete result, status %d length %d", got.Code, got.Body.Len())
				}
				if err := receiveDemandEvent(t, prepared); err != nil || originCalls.Load() != expectedOrigins || targetCalls.Load() != expectedTargets {
					t.Fatalf("err=%v original HTTP attempts=%d target attempts=%d", err, originCalls.Load(), targetCalls.Load())
				}
			})
		})
	}
}

func TestPromotedBlockRemembersPeerRedirectFailure(t *testing.T) {
	for _, tc := range []struct {
		name             string
		status           int
		wantY, wantSpare int32
	}{
		{"used-ip-after-backoff", http.StatusInternalServerError, 1, 0},
		{"rejected-url-while-body-closes", http.StatusForbidden, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const origin, destination = "play.udon.dance", "nya.xin.moe"
				entry := videoURL(payload)
				final := strings.Replace(entry, origin, destination, 1)
				history := NewDownloadRoutes(true, "")
				history.policyDraw = func() float64 { return 0 }
				started, allowRedirect := make(chan struct{}), make(chan struct{})
				closing, allowClose := make(chan struct{}), make(chan struct{})
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				var firstOrigin sync.Once
				var spare, finalX, finalY atomic.Int32
				var routes routeFixture
				for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "198.51.100.1", "198.51.100.2"} {
					host := origin
					if i >= 3 {
						host = destination
					}
					rt := resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						switch i {
						case 0, 1:
							if i == 0 {
								firstOrigin.Do(func() {
									close(started)
									select {
									case <-allowRedirect:
									case <-ctx.Done():
									}
								})
							}
							return &http.Response{StatusCode: http.StatusFound, Request: r, Body: http.NoBody, Header: http.Header{"Location": {final}}}, nil
						case 2:
							spare.Add(1)
							return fixtureRangeResponse(r, payload), nil
						case 3:
							if finalX.Add(1) == 1 {
								body := &rangeCountedBody{ReadCloser: http.NoBody, closed: sync.OnceFunc(func() {
									close(closing)
									if tc.status == http.StatusForbidden {
										select {
										case <-allowClose:
										case <-ctx.Done():
										}
									}
								})}
								return &http.Response{StatusCode: tc.status, Request: r, Body: body}, nil
							}
						case 4:
							finalY.Add(1)
							if tc.status == http.StatusInternalServerError {
								return fixtureRangeResponse(r, payload), nil
							}
						}
						// A repeat on X, or any repeat on the rejected URL, stalls.
						<-r.Context().Done()
						return nil, r.Context().Err()
					})
					routes = append(routes, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: rt})
				}
				s := redirectRaceServer(t, routes, history)
				prepared := make(chan error, 1)
				go func() { _, err := s.Prefetch(ctx, entry); prepared <- err }()
				receiveDemandEvent(t, started)
				history.record(routeKey{origin, routes[1].IP}, "download", DefaultBlockSize, false, time.Second)
				result := make(chan *responseRecorder, 1)
				go func() { result <- requestContext(ctx, s, http.MethodGet, entry, nil) }()
				receiveDemandEvent(t, closing)
				synctest.Wait()
				if tc.status == http.StatusInternalServerError {
					time.Sleep(2 * time.Second) // X's first backoff expires before the survivor selects.
				}
				close(allowRedirect)
				synctest.Wait() // The primary follows the redirect while the 403 still owns its body.
				close(allowClose)
				got := <-result
				err := <-prepared
				if finalX.Load() != 1 || finalY.Load() != tc.wantY || spare.Load() != tc.wantSpare || err != nil {
					t.Fatalf("GET %d, prefetch %v, final X/Y calls %d/%d, spare entry calls %d", got.Code, err, finalX.Load(), finalY.Load(), spare.Load())
				}
				assertResponse(t, got, http.StatusOK, payload)
			})
		})
	}
}

func TestPromotedBlockBacksOffBothRejectedRedirects(t *testing.T) {
	for _, mode := range []string{"distinct-targets", "same-target-new-ip"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkRejectedRedirects(t, mode == "same-target-new-ip") })
		})
	}
}

func checkRejectedRedirects(t *testing.T, sameURL bool) {
	const origin, destination = "play.udon.dance", "nya.xin.moe"
	data := strings.Repeat("r", int(DefaultBlockSize))
	entry := videoURL(data)
	final := strings.Replace(entry, origin, destination, 1)
	history := NewDownloadRoutes(true, "")
	history.policyDraw = func() float64 { return 0 }
	started, allowPrimary := make(chan struct{}), make(chan struct{})
	type hit struct {
		at time.Time
		ip string
	}
	backupRequests := make(chan hit, 2)
	var primaryCalls, backupCalls, spareCalls, otherURLCalls atomic.Int32
	var routes routeFixture
	for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "198.51.100.1", "198.51.100.2"} {
		host := origin
		if i >= 3 {
			host = destination
		}
		routes = append(routes, upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip,
			Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
				if host == origin {
					// The backup and spare point to B. The primary may have a different URL.
					endpoint := "B"
					switch i {
					case 0:
						if !sameURL {
							endpoint = "A"
						}
						if primaryCalls.Add(1) == 1 {
							close(started)
							select {
							case <-allowPrimary:
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
					case 2:
						spareCalls.Add(1)
					}
					return &http.Response{StatusCode: http.StatusFound, Request: r, Body: http.NoBody,
						Header: http.Header{"Location": {final + "&endpoint=" + endpoint}}}, nil
				}
				if r.URL.Query().Get("endpoint") == "B" {
					backupRequests <- hit{time.Now(), ip}
					if backupCalls.Add(1) > 1 {
						return fixtureRangeResponse(r, data), nil
					}
				} else {
					otherURLCalls.Add(1)
				}
				return &http.Response{StatusCode: http.StatusForbidden, Request: r, Body: http.NoBody}, nil
			})})
	}
	s := redirectRaceServer(t, routes, history)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	prepared := make(chan error, 1)
	go func() { _, err := s.Prefetch(ctx, entry); prepared <- err }()
	receiveDemandEvent(t, started)
	history.record(routeKey{origin, routes[1].IP}, "download", DefaultBlockSize, false, 200*time.Millisecond)
	result := make(chan *responseRecorder, 1)
	go func() {
		result <- requestContext(ctx, s, http.MethodGet, entry, map[string]string{"Range": "bytes=0-1048575"})
	}()
	rejected := receiveDemandEvent(t, backupRequests)
	synctest.Wait() // Let the backup finish processing the 403 before the primary redirects.
	if sameURL {
		for i := range routes {
			if routes[i].IP == rejected.ip {
				routes[i].Transport = nil // Only the other IP can reach this URL now.
			}
		}
	}
	close(allowPrimary)
	retried := receiveDemandEvent(t, backupRequests)
	if sameURL && retried.ip == rejected.ip {
		t.Fatal("expected the retry to reach the rejected URL over the other IP")
	}
	if !sameURL && otherURLCalls.Load() != 1 {
		t.Fatalf("another URL should still get its own attempt, got %d", otherURLCalls.Load())
	}
	if elapsed := retried.at.Sub(rejected.at); elapsed < time.Second || spareCalls.Load() == 0 {
		t.Fatalf("rejected B was reached again after %s, spare entrance calls %d", elapsed, spareCalls.Load())
	}
	assertResponse(t, receiveDemandEvent(t, result), http.StatusPartialContent, data)
	if err := receiveDemandEvent(t, prepared); err != nil {
		t.Fatal(err)
	}
}

func TestRaceRetriesRejectedEntryAfterFirstBackoff(t *testing.T) {
	const host = "play.udon.dance"
	ips := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}
	for _, count := range []int{2, 3} {
		t.Run(fmt.Sprintf("%d-ips", count), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				type hit struct {
					ip string
					at time.Time
				}
				calls := make(chan hit, 3)
				reject := make(chan struct{})
				var requests atomic.Int32
				history := NewDownloadRoutes(true, "")
				history.policyDraw = func() float64 { return 0 }
				var routes routeFixture
				for _, ip := range ips[:count] {
					rt := resourceTransportFunc(func(req *http.Request) (*http.Response, error) {
						n := requests.Add(1)
						calls <- hit{ip, time.Now()}
						if n > 2 {
							return fixtureRangeResponse(req, payload), nil
						}
						select {
						case <-reject:
							return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Request: req}, nil
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
					})
					routes = append(routes, upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip, Transport: rt})
				}
				s := redirectRaceServer(t, routes, history)
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				target := videoURL(payload)
				prepared := make(chan error, 1)
				go func() { _, err := s.Prefetch(ctx, target); prepared <- err }()
				first := receiveDemandEvent(t, calls)
				history.record(routeKey{host, ips[1]}, "download", DefaultBlockSize, false, time.Second)
				result := make(chan *responseRecorder, 1)
				go func() {
					result <- requestContext(ctx, s, http.MethodGet, target, map[string]string{"Range": "bytes=0-"})
				}()
				second := receiveDemandEvent(t, calls)
				if first.ip != ips[0] || second.ip != ips[1] {
					t.Fatalf("first two paths %s, %s", first.ip, second.ip)
				}
				failed := time.Now()
				close(reject)
				assertResponse(t, <-result, http.StatusPartialContent, payload)
				if err := <-prepared; err != nil {
					t.Fatal(err)
				}
				retry := receiveDemandEvent(t, calls)
				if elapsed := retry.at.Sub(failed); elapsed != time.Second || requests.Load() != 3 {
					t.Fatalf("next HTTP request after %s, requests %d; want one retry after 1s", elapsed, requests.Load())
				}
				if count == 3 && retry.ip != ips[2] {
					t.Fatalf("retried %s before the untried path %s", retry.ip, ips[2])
				}
			})
		})
	}
}
