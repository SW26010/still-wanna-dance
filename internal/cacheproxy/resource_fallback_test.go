package cacheproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

type stalledResourceBody struct{ ctx context.Context }

func (b stalledResourceBody) Read([]byte) (int, error) { <-b.ctx.Done(); return 0, b.ctx.Err() }
func (b stalledResourceBody) Close() error             { return nil }

func TestResourceFallbackIncludesRangeValidationAndBody(t *testing.T) {
	for _, later := range []bool{false, true} {
		for _, failure := range []string{"wrong-range", "short", "header-timeout", "body-timeout"} {
			t.Run(fmt.Sprintf("later=%v/%s", later, failure), func(t *testing.T) {
				s, _ := setup(t, nil)
				s.cfg.DownloadTimeout = time.Second
				size := 36
				if later {
					size += int(rangeBlockSize)
				}
				body := bytes.Repeat([]byte("z"), size)
				target := videoURL(string(body))
				var calls [2]atomic.Int32
				s.cfg.ResourceTransports = func(got string) []http.RoundTripper {
					if got != target {
						t.Errorf("URL changed: %s", got)
					}
					var transports []http.RoundTripper
					for i := range 2 {
						transports = append(transports, resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
							calls[i].Add(1)
							var start, end int64
							fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
							resp := &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", start, end, size)}}, ContentLength: end - start + 1, Request: r}
							resp.Body = io.NopCloser(contextReader{r.Context(), bytes.NewReader(body[start : end+1])})
							if i == 0 && (!later || start > 0) {
								switch failure {
								case "wrong-range":
									resp.Header.Set("Content-Range", "bytes 0-0/1")
								case "short":
									resp.Body = io.NopCloser(bytes.NewReader(body[start:end]))
								case "header-timeout":
									<-r.Context().Done()
									return nil, r.Context().Err()
								case "body-timeout":
									resp.Body = stalledResourceBody{r.Context()}
								}
							}
							return resp, nil
						}))
					}
					return transports
				}
				if _, err := s.Prefetch(context.Background(), target); err != nil {
					t.Fatal(err)
				}
				wantFirst := int32(1)
				if later {
					wantFirst = 2
				}
				if calls[0].Load() != wantFirst || calls[1].Load() != 1 {
					t.Fatalf("first=%d backup=%d", calls[0].Load(), calls[1].Load())
				}
			})
		}
	}
}

func TestResourceBodyFallbackReachesLastCandidate(t *testing.T) {
	s, _ := setup(t, nil)
	var calls [upstreamrequest.MaxOperationCandidates + 2]atomic.Int32
	s.cfg.ResourceTransports = func(string) []http.RoundTripper {
		var transports []http.RoundTripper
		for i := range calls {
			transports = append(transports, resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls[i].Add(1)
				body := "short"
				if i == len(calls)-1 {
					body = payload
				}
				return &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {"bytes 0-35/36"}}, ContentLength: 36, Body: io.NopCloser(bytes.NewBufferString(body)), Request: r}, nil
			}))
		}
		return transports
	}
	if _, err := s.Prefetch(context.Background(), videoURL(payload)); err != nil {
		t.Fatal(err)
	}
	for i := range calls {
		if calls[i].Load() != 1 {
			t.Fatalf("candidate %d: calls=%d", i, calls[i].Load())
		}
	}
}

func TestRangeRedirectBudgetSurvivesBodyFailures(t *testing.T) {
	for _, tc := range []struct {
		name             string
		channels         int
		initialRedirects int
	}{
		{"single-channel", 1, 0},
		{"multiple-channels", 6, 0},
		{"initial-redirects", 6, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
				n := int(calls.Add(1))
				if n >= 40 {
					t.Error("redirect chain escaped its hop limit")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if n <= tc.initialRedirects || (n-tc.initialRedirects)%2 == 0 {
					u := *r.URL
					q := u.Query()
					q.Set("hop", strconv.Itoa(n))
					u.RawQuery = q.Encode()
					w.Header().Set("Location", "http://"+r.Host+u.RequestURI())
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				w.Header().Set("Content-Range", "bytes 0-35/36")
				w.WriteHeader(http.StatusPartialContent)
				io.WriteString(w, "short")
			})
			s.cfg.ResourceTransports = func(string) []http.RoundTripper {
				channels := make([]http.RoundTripper, tc.channels)
				for i := range channels {
					channels[i] = s.client.Transport
				}
				return channels
			}
			// Inspect one redirect chain independently of later business retry passes.
			err := readFixtureBlock(t, s, videoURL(payload), time.Time{})
			want := int32(12 - tc.initialRedirects)
			if !errors.Is(err, errTooManyVideoRedirects) || calls.Load() != want {
				t.Fatalf("calls=%d want=%d err=%v", calls.Load(), want, err)
			}
		})
	}
}

func TestPromotedBlockSharesRangeRedirectBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const host = "play.udon.dance"
		entry := videoURL(payload)
		type request struct {
			hop  string
			next chan string // Empty for a valid Range response.
		}
		sent := make(chan request, 2)
		transport := resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
			reply := make(chan string, 1)
			sent <- request{r.URL.Query().Get("hop"), reply}
			select {
			case hop := <-reply:
				if hop == "" {
					return fixtureRangeResponse(r, payload), nil
				}
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {entry + "&hop=" + hop}}, Body: http.NoBody, Request: r}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		var routes routeFixture
		for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
			routes = append(routes, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: transport})
		}
		history := NewDownloadRoutes(true, "")
		s := redirectRaceServer(t, routes, history)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		next := func(want string) chan string {
			t.Helper()
			r := receiveDemandEvent(t, sent)
			if r.hop != want {
				t.Fatalf("received hop %q, want %q", r.hop, want)
			}
			return r.next
		}
		prepared := make(chan error, 1)
		go func() { _, err := s.Prefetch(ctx, entry); prepared <- err }()
		next("") <- "1" // One hop was used before promotion.
		primary := next("1")
		for _, c := range routes {
			history.record(routeKey{host, c.IP}, "download", DefaultBlockSize, false, time.Second)
		}
		result := make(chan *responseRecorder, 1)
		go func() { result <- requestContext(ctx, s, http.MethodGet, entry, nil) }()
		backup := next("1")
		for _, hop := range []string{"2", "3"} {
			primary <- hop
			primary = next(hop)
			backup <- hop
			backup = next(hop)
		}
		primary <- "4" // A sixth hop must not start while the other branch can deliver.
		synctest.Wait()
		if len(sent) != 0 {
			t.Fatal("sent a sixth redirect in the same pass")
		}
		backup <- ""
		assertResponse(t, receiveDemandEvent(t, result), http.StatusOK, payload)
		if err := receiveDemandEvent(t, prepared); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBlockRetriesRemainingFinalIPAfterRedirect(t *testing.T) {
	for _, mode := range []string{"serial", "race", "race-with-distinct-final-URLs", "serial-503", "race-503"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				racing := strings.HasPrefix(mode, "race")
				distinct := mode == "race-with-distinct-final-URLs"
				unavailable := strings.HasSuffix(mode, "-503")
				const entryHost, finalHost = "play.udon.dance", "nya.xin.moe"
				entry := videoURL(payload)
				target := strings.Replace(entry, entryHost, finalHost, 1)
				history := NewDownloadRoutes(true, "")
				history.policyDraw = func() float64 { return 0 }
				entered := make(chan string, 4)
				release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				var entryCalls, goodCalls, rejected atomic.Int32
				var routes routeFixture
				for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
					host := finalHost
					if i == 0 {
						host = entryHost
					}
					tr := resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						if i == 0 {
							if entryCalls.Add(1) > 1 {
								return &http.Response{StatusCode: http.StatusGone, Body: http.NoBody, Request: r}, nil
							}
							return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: http.NoBody, Request: r}, nil
						}
						// The backup may reach its own signed URL. A later refusal of the
						// primary's URL must leave the backup's remaining IP available.
						if distinct && !r.URL.Query().Has("alternate") {
							switch i {
							case 2:
								return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target + "&alternate=1"}}, Body: http.NoBody, Request: r}, nil
							case 3:
								rejected.Add(1)
								return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Request: r}, nil
							}
						}
						resp := fixtureRangeResponse(r, payload)
						if i == 3 {
							goodCalls.Add(1)
							return resp, nil
						}
						wait := func() {
							entered <- ip
							select {
							case <-release[i-1]:
								time.Sleep(time.Millisecond)
							case <-r.Context().Done():
							}
						}
						if unavailable {
							wait()
							return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Request: r}, nil
						}
						resp.Body = io.NopCloser(publishReaderFunc(func(p []byte) (int, error) {
							wait()
							return copy(p, "truncated"), io.EOF
						}))
						return resp, nil
					})
					routes = append(routes, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: tr})
				}
				s := redirectRaceServer(t, routes, history)
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				prepared := make(chan error, 1)
				go func() { _, err := s.Prefetch(ctx, entry); prepared <- err }()
				first := receiveDemandEvent(t, entered)
				var response chan *responseRecorder
				if racing {
					history.record(routeKey{finalHost, routes[2].IP}, "download", DefaultBlockSize, false, 100*time.Millisecond)
					response = make(chan *responseRecorder, 1)
					go func() {
						response <- requestContext(ctx, s, http.MethodGet, entry, map[string]string{"Range": "bytes=0-"})
					}()
				} else {
					close(release[0])
				}
				second := receiveDemandEvent(t, entered)
				if first != routes[1].IP || second != routes[2].IP {
					t.Fatalf("unexpected final IPs %s, %s", first, second)
				}
				if racing {
					close(release[0])
				}
				close(release[1])
				if err := <-prepared; err != nil || entryCalls.Load() != 1 || goodCalls.Load() != 1 {
					t.Fatalf("entry calls=%d, healthy final IP calls=%d, err=%v", entryCalls.Load(), goodCalls.Load(), err)
				}
				if distinct && rejected.Load() != 1 {
					t.Fatalf("expected one rejected final URL, got %d", rejected.Load())
				}
				if racing {
					assertResponse(t, <-response, http.StatusPartialContent, payload)
				}
			})
		})
	}
}

func TestLaterRangeRedirectRetriesFinalEndpoint(t *testing.T) {
	for _, failure := range []string{"short", "wrong-range", "changed-etag"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := setup(t, nil, func(c *Config) { c.DownloadGrowInterval = 0 })
			body := bytes.Repeat([]byte("z"), int(2*rangeBlockSize+16))
			original := videoURL(string(body))
			// Each cold block uses all five redirects and must still be able
			// to retry the final endpoint on its backup channel.
			final := original + "&hop=5"
			var originalFirst, originalBackup, finalFirst, finalBackup atomic.Int32
			var entered atomic.Int32
			allStarted := make(chan struct{})
			s.cfg.ResourceTransports = func(target string) []http.RoundTripper {
				var transports []http.RoundTripper
				for channel := range 2 {
					transports = append(transports, resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						var start, end int64
						fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
						if target == original {
							if channel == 1 {
								originalBackup.Add(1)
								return nil, errors.New("A backup unavailable")
							}
							originalFirst.Add(1)
							// All cold tasks start before any final endpoint is known.
							if entered.Add(1) == 3 {
								close(allStarted)
							}
							select {
							case <-allStarted:
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
							return &http.Response{StatusCode: 307, Header: http.Header{"Location": {original + "&hop=1"}}, Body: http.NoBody, Request: r}, nil
						} else if target != final {
							hop, err := strconv.Atoi(r.URL.Query().Get("hop"))
							if err != nil || hop < 1 || hop >= 5 {
								t.Errorf("unexpected target %s", target)
							}
							return &http.Response{StatusCode: 307, Header: http.Header{"Location": {original + "&hop=" + strconv.Itoa(hop+1)}}, Body: http.NoBody, Request: r}, nil
						}
						resp := &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", start, end, len(body))}, "Etag": {`"stable"`}}, ContentLength: end - start + 1, Body: io.NopCloser(bytes.NewReader(body[start : end+1])), Request: r}
						if target == final {
							if channel == 0 {
								finalFirst.Add(1)
								if r.Header.Get("If-Match") != "" {
									t.Error("redirect forwarded a foreign entity condition")
								}
								if start == 0 {
									return resp, nil
								}
								// Other blocks already reached B through A. Publishing B
								// must preserve their cursor and B's own entity condition.
								if err := waitForSharedAddress(r.Context(), s, r.URL.Query().Get("e"), final); err != nil {
									return nil, err
								}
								switch failure {
								case "short":
									resp.Body = io.NopCloser(bytes.NewReader(body[start:end]))
								case "wrong-range":
									resp.Header.Set("Content-Range", "bytes 0-0/1")
								case "changed-etag":
									resp.Header.Set("ETag", `"other"`)
								}
							} else {
								finalBackup.Add(1)
								if r.Header.Get("If-Match") != `"stable"` {
									t.Error("final endpoint retry lost its own entity condition")
								}
							}
						}
						return resp, nil
					}))
				}
				return transports
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := s.Prefetch(ctx, original); err != nil {
				t.Fatal(err)
			}
			// This initial concurrent wave starts at A; each block's retry
			// stays at B and retains B's own entity condition.
			if originalFirst.Load() != 3 || originalBackup.Load() != 0 || finalFirst.Load() != 3 || finalBackup.Load() != 2 {
				t.Fatalf("A first=%d A backup=%d B first=%d B backup=%d", originalFirst.Load(), originalBackup.Load(), finalFirst.Load(), finalBackup.Load())
			}
		})
	}
}
