package upstreamstate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
)

func TestColdCatalogKeepsValidationErrorForSync(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"field", strings.Replace(catalogFixture, `"id":42`, `"id":42,"volume":"bad"`, 1), "volume"},
		{"oversize", strings.Repeat("x", int(upstreamcheck.MaxCatalogBytes)+1), upstreamcheck.ErrCatalogTooLarge.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ch := upstreamrequest.NewChannel()
				ch.Publish(samplingTestPool{entry(Catalog, "api"): {
					{ID: "invalid", Mode: "direct", Transport: transportFunc(func(*http.Request) (*http.Response, error) {
						return response(200, tc.body), nil
					})},
					{ID: "offline", Mode: "direct", Transport: transportFunc(func(*http.Request) (*http.Response, error) {
						time.Sleep(time.Second)
						return response(503, ""), nil
					})},
				}})
				m, err := NewMonitor(Options{Channel: ch})
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				synced := 0
				upstreamcheck.CheckConnectivity(t.Context(), upstreamcheck.ConnectivityAccess{
					Catalog: m.ReadCatalog,
				}, upstreamcheck.ConnectivityBusiness{OnCatalog: func(_ context.Context, response CatalogResponse) (bool, error) {
					synced++
					if err := response.Err; err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("missing validation error %q: %v", tc.want, err)
					}
					return false, nil
				}}, upstreamcheck.Catalog, func(upstreamcheck.Result) {})
				if synced != 1 {
					t.Fatalf("got %d sync feedback calls", synced)
				}
			})
		})
	}
}

func TestColdCatalogReaderFollowsSelectedCheck(t *testing.T) {
	for _, tc := range []struct {
		delay time.Duration
		code  int
		state string
	}{{0, 200, "available"}, {0, 503, "upstream_error"}, {0, 0, "channel_unavailable"}, {2 * time.Second, 200, "timeout"}} {
		t.Run(tc.state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered := make(chan struct{})
				calls := 0
				m := testMonitor(t, func(r *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						close(entered)
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					if tc.code == 0 {
						return nil, upstreamrequest.ErrUnavailable
					}
					time.Sleep(tc.delay)
					return response(tc.code, catalogFixture), nil
				})
				read := make(chan string, 1)
				go func() {
					ctx, cancel := context.WithTimeout(t.Context(), time.Second)
					defer cancel()
					result, id, body := m.ReadCatalog(ctx)
					if result.State == "available" && (id != 42 || len(body.Catalog.Songs) != 1 || body.Catalog.Songs[0].ID != 42) {
						t.Error("reader lost the replacement response")
					}
					read <- result.State
				}()
				<-entered
				if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
					t.Fatal(err)
				}
				if state := <-read; state != tc.state || calls != 2 {
					t.Fatalf("reader got %s after %d requests", state, calls)
				}
			})
		})
	}
}

func TestColdCatalogReaderUsesPlaybackPrerequisite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		playing := make(chan struct{})
		catalogs := 0
		m := testMonitor(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/Api/Songs/list" {
				catalogs++
				return fixture(r)
			}
			close(playing)
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		playback := make(chan error, 1)
		go func() { playback <- m.CheckSelected(ctx, CheckPlayback) }()
		<-playing
		reader, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		result, id, body := m.ReadCatalog(reader)
		stop()
		<-playback
		if result.State != "available" || id != 42 || len(body.Catalog.Songs) != 1 || body.Catalog.Songs[0].ID != 42 || catalogs != 1 {
			t.Fatalf("prerequisite returned %s, song %d, %d requests", result.State, id, catalogs)
		}
		if _, ok := m.Recommended(Catalog); ok {
			t.Fatal("playback check changed catalog recommendations")
		}
	})
}

func TestCatalogTimingSpansDifferentSampleSongs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		song := 0
		m := testMonitor(t, func(*http.Request) (*http.Response, error) {
			time.Sleep(time.Duration(song) * time.Second)
			return response(200, strings.Replace(catalogFixture, `"id":42`, fmt.Sprintf(`"id":%d`, song), 1)), nil
		})
		for _, id := range []int{1, 3} {
			song = id
			if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
				t.Fatal(err)
			}
		}
		r := resultFor(t, m, Catalog, "api")
		if r.Samples != 2 || r.ProbeDurationMS == nil || *r.ProbeDurationMS != 2000 {
			t.Fatal(r)
		}
	})
}

func TestColdCatalogReadJoinsScheduledProbeAndRejectsRetiredChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		m := testMonitor(t, func(r *http.Request) (*http.Response, error) {
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		if err := m.Start(); err != nil {
			t.Fatal(err)
		}
		<-entered
		finished := make(chan error, 1)
		go func() { result, _, _ := m.ReadCatalog(t.Context()); finished <- result.Err }()
		synctest.Wait()
		m.channel.Release(m.channel.Snapshot().Revision)
		if err := <-finished; !errors.Is(err, upstreamrequest.ErrRetired) {
			t.Fatalf("retired catalog read: %v", err)
		}
		m.Close()
	})
}

func TestCatalogDeliveryReusesOneValidatedResponse(t *testing.T) {
	for _, mode := range []string{"ordinary", "candidates"} {
		t.Run(mode, func(t *testing.T) {
			var m *Monitor
			var requests int
			var f *candidateFixture
			wantRequests := 1
			if mode == "candidates" {
				m, f = candidateMonitor(t)
				wantRequests = 2
			} else {
				m = testMonitor(t, func(r *http.Request) (*http.Response, error) { requests++; return fixture(r) })
			}
			calls := 0
			m.onCatalog = func(ctx context.Context, response CatalogResponse) {
				calls++
				m.Snapshot() // Callback cannot hold the monitor lock.
				if ctx.Err() != nil || len(response.Catalog.Songs) != 1 {
					t.Errorf("catalog=%+v, error=%v", response, ctx.Err())
				}
			}
			if err := m.CheckSelected(context.Background(), CheckCatalog); err != nil {
				t.Fatal(err)
			}
			if f != nil {
				f.mu.Lock()
				requests = f.calls
				f.mu.Unlock()
			}
			if calls != 1 || requests != wantRequests {
				t.Fatalf("deliveries=%d, requests=%d, want %d", calls, requests, wantRequests)
			}
		})
	}
}

func TestCatalogDeliveryKeepsNewestValidRevisionAndItsSample(t *testing.T) {
	ch := upstreamrequest.NewChannel()
	candidate := func(name, body string) upstreamrequest.Candidate {
		return upstreamrequest.Candidate{ID: name, Mode: "direct", Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return response(200, body), nil
		})}
	}
	newer := strings.NewReplacer("20261004", "20261005", `"id":42`, `"id":43`).Replace(catalogFixture)
	ch.Publish(samplingTestPool{entry(Catalog, "api"): {
		candidate("old", catalogFixture),
		candidate("new", newer),
		candidate("invalid", `{"time":"20261006000000"}`),
		candidate("oversize", strings.Repeat("x", int(upstreamcheck.MaxCatalogBytes)+1)),
	}})
	var delivered CatalogResponse
	var calls int
	m, err := NewMonitor(Options{Channel: ch, OnCatalog: func(_ context.Context, r CatalogResponse) {
		calls++
		delivered = r
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || delivered.Err != nil || delivered.Catalog.Revision != "20261005235822" || m.songID != 43 {
		t.Fatalf("deliveries=%d, catalog=%+v, sample=%d", calls, delivered, m.songID)
	}
}

func TestCatalogDeliveryRejectsCanceledAndRetiredBatches(t *testing.T) {
	m := testMonitor(t, fixture)
	m.onCatalog = func(context.Context, CatalogResponse) { t.Error("invalid batch delivered") }
	r, _ := upstreamcheck.ParseCatalogResponse([]byte(catalogFixture))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.deliverCatalog(ctx, m.channel.Snapshot().Revision, r)
	m.deliverCatalog(context.Background(), m.channel.Snapshot().Revision+1, r)
}

func TestInvalidProbeReportsValidationFailure(t *testing.T) {
	badField := strings.Replace(catalogFixture, `"id":42`, `"id":42,"volume":"bad"`, 1)
	for _, tc := range []struct{ name, body, wantTime string }{
		{"missing", `{}`, ""},
		{"bad field", badField, "20261004235822"},
		{"bad group", strings.Replace(catalogFixture, `"songInfos"`, `"groupName":42,"songInfos"`, 1), "20261004235822"},
		{"bad group before time", `{"groups":{"contents":[{"major":false,"songInfos":[{"id":42}]}]},"time":"20261004235822"}`, "20261004235822"},
		{"bad time", strings.Replace(catalogFixture, "20261004", "20261304", 1), ""},
		{"oversize", strings.Repeat("x", int(upstreamcheck.MaxCatalogBytes)+1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testMonitor(t, func(*http.Request) (*http.Response, error) { return response(200, tc.body), nil })
			var calls int
			var got CatalogResponse
			m.onCatalog = func(_ context.Context, r CatalogResponse) {
				calls++
				got = r
			}
			if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
				t.Fatal(err)
			}
			result := resultFor(t, m, Catalog, "api")
			if result.HTTP != 200 || result.State != "unavailable" || result.Reason != "invalid" || result.CatalogTime != tc.wantTime {
				t.Fatalf("unexpected diagnostics: %+v", result)
			}
			if calls != 1 || got.Err == nil || got.Catalog.Revision != "" || len(got.Catalog.Songs) != 0 {
				t.Fatalf("deliveries=%d catalog=%+v", calls, got)
			}
			if tc.name == "oversize" && !errors.Is(got.Err, upstreamcheck.ErrCatalogTooLarge) {
				t.Fatal(got.Err)
			}
			if _, ok := m.Recommended(Catalog); ok {
				t.Fatal("invalid catalog was recommended")
			}
		})
	}
}

func TestCatalogRecommendationRanksCompleteReadTime(t *testing.T) {
	m, f := candidateMonitor(t)
	at := time.Now().Add(-time.Minute)
	feed := func(slowerStartDuration time.Duration) {
		m.mu.Lock()
		defer m.mu.Unlock()
		at = at.Add(time.Second)
		for _, sample := range []struct {
			channel           string
			latency, duration time.Duration
		}{
			{"a/api.udon.dance", time.Millisecond, time.Second},
			{"b/api.udon.dance", 10 * time.Millisecond, slowerStartDuration},
		} {
			recordFixture(m, observation{op: Catalog, route: "api", channel: sample.channel, state: "available", at: at, latency: sample.latency, duration: sample.duration})
		}
		m.updatePreferencesLocked(f, at, CheckCatalog)
	}
	for _, round := range []struct {
		slowerStartDuration time.Duration
		want                string
	}{
		{1200 * time.Millisecond, "a"},
		{100 * time.Millisecond, "a"},
		{100 * time.Millisecond, "b"},
	} {
		feed(round.slowerStartDuration)
		s, ok := m.Recommended(Catalog)
		if !ok || s.Channel.IP != round.want {
			t.Fatalf("catalog preference IP=%q, want %q", s.Channel.IP, round.want)
		}
	}
}

func TestPlaybackUdonPrerequisiteDeliveredOnce(t *testing.T) {
	requests := 0
	m := testMonitor(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/Api/Songs/list" {
			requests++
		}
		return fixture(r)
	})
	deliveries := 0
	m.onCatalog = func(_ context.Context, r CatalogResponse) {
		deliveries++
		if !r.Received() {
			t.Fatal(r)
		}
	}
	for i := 0; i < 2; i++ {
		if err := m.CheckSelected(context.Background(), CheckPlayback); err != nil {
			t.Fatal(err)
		}
	}
	if requests != 1 || deliveries != 1 {
		t.Fatal("monitor did not fetch/reuse Udon sample", requests)
	}
}
