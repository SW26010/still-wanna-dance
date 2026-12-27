package upstreamstate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
)

func TestColdCatalogKeepsStructuralErrorAfterTransportFailure(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"structure", strings.Replace(catalogFixture, `"songInfos"`, `"notSongs"`, 1), "缺少歌曲数组"},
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
				paths := m.CatalogPaths(t.Context())
				result := paths.Check
				if len(paths.Clients) != 0 || result.State != "invalid" || result.Err == nil || !strings.Contains(result.Err.Error(), tc.want) {
					t.Fatalf("missing validation error %q: %+v", tc.want, result)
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
					paths := m.CatalogPaths(ctx)
					result := paths.Check
					if result.State == "available" && (len(paths.Clients) != 1 || result.CatalogTime != "20261004235822") {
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

func TestPlaybackCheckDoesNotWaitForInterruptedCatalogRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch := upstreamrequest.NewChannel()
		entered := make(chan struct{})
		var phases []Operation
		var catalogs, playback int
		ch.Publish(transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/Api/Songs/list" {
				catalogs++
				if catalogs == 1 {
					close(entered)
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				time.Sleep(2 * time.Second)
			} else {
				playback++
			}
			return fixture(r)
		}))
		m, err := NewMonitor(Options{
			Channel: ch, PlaybackSong: func(context.Context, int64) int64 { return 42 },
			OnProgress: func(_ context.Context, p CheckProgress) { phases = append(phases, p.Operation) },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		read := make(chan upstreamcheck.Result, 1)
		go func() { read <- m.CatalogPaths(t.Context()).Check }()
		<-entered
		start := time.Now()
		if err := m.CheckSelected(t.Context(), CheckPlayback); err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		result := <-read
		synctest.Wait()
		if elapsed >= time.Second || playback != 1 || catalogs != 2 || result.State != "available" {
			t.Fatalf("playback took %v, playback=%d catalogs=%d result=%+v", elapsed, playback, catalogs, result)
		}
		if !slices.Equal(phases, []Operation{Catalog, PlaybackURL, "", Catalog, ""}) {
			t.Fatal("incorrect phase order", phases)
		}
	})
}

func TestExperimentReaderUsesPlaybackPrerequisite(t *testing.T) {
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
		paths := m.CatalogPaths(reader)
		result := paths.Check
		stop()
		<-playback
		if result.State != "available" || len(paths.Clients) != 1 || result.CatalogTime != "20261004235822" || catalogs != 1 {
			t.Fatalf("prerequisite returned %+v, %d requests", result, catalogs)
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
		go func() { finished <- m.CatalogPaths(t.Context()).Check.Err }()
		synctest.Wait()
		m.channel.Release(m.channel.Snapshot().Revision)
		if err := <-finished; !errors.Is(err, upstreamrequest.ErrRetired) {
			t.Fatalf("retired catalog read: %v", err)
		}
		m.Close()
	})
}

func TestCatalogRoutingKeepsEachPathVersion(t *testing.T) {
	ch := upstreamrequest.NewChannel()
	candidate := func(name, body string) upstreamrequest.Candidate {
		return upstreamrequest.Candidate{ID: name, Mode: "direct", Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return response(200, body), nil
		})}
	}
	newer := strings.NewReplacer("20261004", "20261005", `"id":42`, `"id":0`).Replace(catalogFixture)
	ch.Publish(samplingTestPool{entry(Catalog, "api"): {
		candidate("old", catalogFixture),
		candidate("new", newer),
		candidate("invalid", `{"time":"20261006000000"}`),
	}})
	m, err := NewMonitor(Options{Channel: ch})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, path := range m.RequestSelections(Catalog, Constraints{}) {
		got[path.Channel.ID] = path.Result.CatalogTime
	}
	if len(got) != 2 || got["old"] != "20261004235822" || got["new"] != "20261005235822" {
		t.Fatal("expected both structurally valid routes", got)
	}
}

func TestInvalidProbeReportsValidationFailure(t *testing.T) {
	for _, tc := range []struct{ name, body, wantTime string }{
		{"missing", `{}`, ""},
		{"no array", `{"time":"20261004235822","groups":{"contents":[{}]}}`, "20261004235822"},
		{"empty", `{"groups":{"contents":[{"songInfos":[]}]},"time":"20261004235822"}`, "20261004235822"},
		{"bad time", strings.Replace(catalogFixture, "20261004", "20261304", 1), ""},
		{"oversize", strings.Repeat("x", int(upstreamcheck.MaxCatalogBytes)+1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := upstreamrequest.NewChannel()
			ch.Publish(transportFunc(func(*http.Request) (*http.Response, error) { return response(200, tc.body), nil }))
			m, err := NewMonitor(Options{Channel: ch})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			if err := m.CheckSelected(t.Context(), CheckCatalog); err != nil {
				t.Fatal(err)
			}
			result := resultFor(t, m, Catalog, "api")
			if result.HTTP != 200 || result.State != "unavailable" || result.Reason != "invalid" || result.CatalogTime != tc.wantTime {
				t.Fatalf("unexpected diagnostics: %+v", result)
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

func TestStandaloneExperimentReusesRemoteSong(t *testing.T) {
	requests := 0
	m := testMonitor(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/Api/Songs/list" {
			requests++
		}
		return fixture(r)
	})
	for i := 0; i < 2; i++ {
		if err := m.CheckSelected(context.Background(), CheckPlayback); err != nil {
			t.Fatal(err)
		}
	}
	if requests != 1 {
		t.Fatal("monitor did not fetch/reuse Udon sample", requests)
	}
}
