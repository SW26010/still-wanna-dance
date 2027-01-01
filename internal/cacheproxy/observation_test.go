package cacheproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFirstVideoBodyRequiresSuccessfulWrite(t *testing.T) {
	for _, tc := range []struct {
		n    int
		err  error
		want int
	}{
		{0, io.ErrClosedPipe, 0}, {1, nil, 0}, {2, io.ErrClosedPipe, 0}, {2, nil, 1},
	} {
		out := &acceptedWriter{httptest.NewRecorder(), tc.n, tc.err}
		size := int64(4)
		calls := 0
		w := &responseWriter{ResponseWriter: out, expectedBytes: &size, onFirstBody: func(time.Time) { calls++ }}
		w.WriteHeader(http.StatusOK)
		if calls != 0 {
			t.Fatal("headers triggered observation")
		}
		if _, err := w.Write([]byte("ab")); err == nil {
			w.Write([]byte("cd"))
		}
		if calls != tc.want {
			t.Errorf("write (%d, %v): got %d observations, want %d", tc.n, tc.err, calls, tc.want)
		}
	}
}

func TestPlaybackArrivalObservedBeforeUpstreamResolution(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			s, _ := setup(t, func(w http.ResponseWriter, r *http.Request) { serveFixtureContent(w, r, payload) })
			var arrivals, bodyArrivals []time.Time
			s.cfg.BeginVideoRequest = func(at time.Time) func() bool {
				return func() bool { arrivals = append(arrivals, at); return len(arrivals) == 1 }
			}
			s.cfg.OnVideoBody = func(at time.Time) { bodyArrivals = append(bodyArrivals, at) }
			resolverCalls := 0
			fail := true
			s.cfg.ResolvePlayback = func(context.Context, string) (string, error) {
				resolverCalls++
				if len(arrivals) != resolverCalls {
					t.Errorf("arrival not recorded before resolver: arrivals=%d calls=%d", len(arrivals), resolverCalls)
				}
				if fail {
					return "", errors.New("isolated upstream failure")
				}
				return videoURL(payload), nil
			}
			for _, target := range []string{
				"http://api.udon.dance/Api/Songs/play",
				"http://api.udon.dance/Api/Songs/play?id=0",
				"http://api.udon.dance/Api/Songs/play?id=1&id=2",
				"http://api.udon.dance/Api/Songs/play?id=1&node=bad",
				"http://api.udon.dance/Api/Songs/play?id=1&node=cf&node=nya",
				"http://api.udon.dance/Api/Songs/play?id=%zz",
				"http://api.udon.dance/Api/Songs/%70lay?id=1",
				"http://unknown.test/Api/Songs/play?id=1",
			} {
				if w := request(s, method, target, nil); w.Code != 400 {
					t.Errorf("invalid request %s: %d", target, w.Code)
				}
			}
			request(s, "POST", "http://api.udon.dance/Api/Songs/play?id=1", nil)
			request(s, method, "http://api.udon.dance/Api/Songs/list", nil)
			if len(arrivals) != 0 || resolverCalls != 0 {
				t.Fatal("invalid/non-playback request counted")
			}
			before := time.Now()
			if w := request(s, method, "http://api.udon.dance/Api/Songs/play?id=1&node=cf", nil); w.Code != 502 {
				t.Fatal("expected resolution failure without old cache", w.Code)
			}
			if len(arrivals) != 1 || arrivals[0].Before(before) || len(bodyArrivals) != 0 {
				t.Fatal("failed playback arrival missing", arrivals)
			}
			fail = false
			if w := request(s, method, "http://api.udon.dance/Api/Songs/play?id=1", nil); w.Code != 200 {
				t.Fatal("expected resolved video", w.Code)
			}
			if len(arrivals) != 2 {
				t.Fatal("successful playback counted more than once", arrivals)
			}
			if method == http.MethodGet {
				if len(bodyArrivals) != 1 || !bodyArrivals[0].Equal(arrivals[1]) {
					t.Fatalf("OnVideoBody got %v, want only the successful GET arrival %v", bodyArrivals, arrivals[1])
				}
			} else if len(bodyArrivals) != 0 {
				t.Fatalf("unexpected HEAD body observations: %v", bodyArrivals)
			}
		})
	}
}

func TestVideoObservationExcludesPrefetchAndNonVideo(t *testing.T) {
	s, _ := setup(t, func(w http.ResponseWriter, r *http.Request) { serveFixtureContent(w, r, payload) })
	var arrivals []time.Time
	bodies := 0
	s.cfg.BeginVideoRequest = func(at time.Time) func() bool {
		return func() bool { arrivals = append(arrivals, at); return len(arrivals) == 1 }
	}
	s.cfg.OnVideoBody = func(time.Time) { bodies++ }
	if _, err := s.Prefetch(context.Background(), videoURL(payload)); err != nil {
		t.Fatal(err)
	}
	request(s, "GET", "http://api.udon.dance/Api/Songs/list", nil)
	request(s, "GET", "http://play.udon.dance/api/status", nil)
	request(s, "POST", videoURL(payload), nil)
	if len(arrivals) != 0 {
		t.Fatal("non-video or prefetch counted", arrivals)
	}
	before := time.Now()
	request(s, "HEAD", videoURL(payload), nil)
	if bodies != 0 {
		t.Fatal("counted prefetch, non-video or HEAD")
	}
	request(s, "GET", videoURL(payload), map[string]string{"Range": "bytes=0-1"})
	if bodies != 1 {
		t.Fatal("missing range body observation")
	}
	if len(arrivals) != 2 || arrivals[0].Before(before) || arrivals[1].Before(arrivals[0]) {
		t.Fatal("expected inbound video arrival times", arrivals)
	}
}
