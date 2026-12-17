package cacheproxy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPersistedURLRedirectTrustIsTaskScoped(t *testing.T) {
	for _, kind := range []string{"same-host", "cross-host", "changed-content"} {
		t.Run(kind, func(t *testing.T) {
			s, cfg := setup(t, nil)
			target := strings.Replace(videoURL(payload), "play.udon.dance", "media.example", 1)

			if err := s.ObserveSongURL(context.Background(), PlaybackObservation{SongID: 42, URL: target, Node: "cf"}); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			cfg.IsResourceHost = func(string) bool { return false }
			cfg.ResolvePlayback = func(context.Context, string) (string, error) { return "", errors.New("API unavailable") }
			var bodies atomic.Int32
			cfg.ResourceTransports = func(string) []http.RoundTripper {
				return []http.RoundTripper{resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Query().Get("redirected") == "1" {
						bodies.Add(1)
						return fixtureRangeResponse(r, payload), nil
					}
					next := target + "&redirected=1"
					if kind == "cross-host" {
						next = strings.Replace(next, "media.example", "other.example", 1)
					}
					if kind == "changed-content" {
						next = strings.Replace(next, "s=36", "s=37", 1)
					}
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {next}}, Body: http.NoBody, Request: r}, nil
				})}
			}
			var err error
			reopenFixtureStore(t, &cfg)
			s, err = New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 600*time.Millisecond)
			defer cancel()
			w := requestContext(ctx, s, "GET", "http://api.udon.dance/Api/Songs/play?id=42", nil)
			if kind == "same-host" {
				if w.Code != 200 || w.Body.String() != payload || bodies.Load() != 1 {
					t.Fatalf("status=%d bodies=%d", w.Code, bodies.Load())
				}
			} else {
				assertFullGETAbortedBeforeBody(t, w)
				if ctx.Err() == nil || bodies.Load() != 0 {
					t.Fatalf("untrusted redirect accepted: err=%v bodies=%d", ctx.Err(), bodies.Load())
				}
			}
			if w := request(s, "GET", target, nil); w.Code != 400 {
				t.Fatalf("inbound permissions widened: %d", w.Code)
			}
		})
	}
}
