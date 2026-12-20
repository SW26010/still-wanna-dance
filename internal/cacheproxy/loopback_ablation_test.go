//go:build swd_experiment

package cacheproxy

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// Real concurrent Range requests to a loopback-only HTTP server. Each path
// either owns one FIFO service slot or serves connections independently.
func TestRouteLoopback(t *testing.T) {
	payload := strings.Repeat("a", int(DefaultBlockSize))
	const host = "fixture.example"
	const n = 8
	service := func(i int) time.Duration { return time.Duration(50+i*18) * time.Millisecond }
	for _, shared := range []bool{true, false} {
		for seed := 6001; seed <= 6012; seed++ {
			arms := []string{"current", "EWMA", "load"}
			rand.New(rand.NewPCG(uint64(seed), 851)).Shuffle(len(arms), func(i, j int) { arms[i], arms[j] = arms[j], arms[i] })
			for _, arm := range arms {
				h := NewDownloadRoutes(true, "")
				means := map[string]float64{}
				var slots [n]sync.Mutex
				var arrived atomic.Int32
				gate := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					path, err := strconv.Atoi(r.URL.Path[1:])
					if err != nil || path < 0 || path >= n {
						http.Error(w, "path", 400)
						return
					}
					if arrived.Add(1) == n {
						close(gate)
					}
					select {
					case <-gate:
					case <-r.Context().Done():
						return
					}
					if shared {
						slots[path].Lock()
						defer slots[path].Unlock()
					}
					time.Sleep(service(path))
					serveFixtureContent(w, r, payload)
				}))
				client := server.Client()
				client.Timeout = 5 * time.Second
				var cs []upstreamrequest.Candidate
				index := map[string]int{}
				for i := range n {
					ip := fmt.Sprintf("192.0.2.%d", i+1)
					cs = append(cs, upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: client.Transport})
					h.record(routeKey{host, ip}, "sample", DefaultBlockSize, false, service(i))
					means[ip] = service(i).Seconds()
					index[ip] = i
				}
				rng := rand.New(rand.NewPCG(uint64(seed), 33))
				picks := make([]upstreamrequest.Candidate, n)
				unique := map[string]bool{}
				for i := range picks {
					rng.Shuffle(n, func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
					a := &resourceAttempts{persistent: true, routing: &blockRouting{}}
					draw := rng.Float64()
					h.policyDraw = func() float64 { return draw }
					pool := h.trialFirst(arm, cs, a, means, draw)
					picks[i], _, _ = h.chooseForAttempt(host, pool, nil, time.Now(), a, nil)
					unique[picks[i].IP] = true
				}
				done := make(chan time.Duration, n)
				begin := time.Now()
				for _, c := range picks {
					go func() {
						req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/"+strconv.Itoa(index[c.IP]), nil)
						if err != nil {
							t.Error(err)
							done <- 0
							return
						}
						req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", len(payload)-1))
						res, err := client.Do(req)
						if err != nil {
							t.Error(err)
							done <- 0
							return
						}
						body, err := io.ReadAll(res.Body)
						res.Body.Close()
						elapsed := time.Since(begin)
						if res.StatusCode != 206 || res.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-%d/%d", len(payload)-1, len(payload)) || err != nil || string(body) != payload {
							t.Error("invalid delivery")
						}
						h.release(routeKey{host, c.IP})
						done <- elapsed
					}()
				}
				var total, last time.Duration
				for range n {
					d := <-done
					total += d
					last = max(last, d)
				}
				server.Close()
				if arrived.Load() != n {
					t.Fatal("incomplete batch")
				}
				t.Logf("HTTP shared=%t seed=%d arm=%s paths=%d mean_ms=%.3f last_ms=%.3f", shared, seed, arm, len(unique), total.Seconds()*1000/n, last.Seconds()*1000)
			}
		}
	}
}

// Make the successful spare eligible immediately, after a controlled pause,
// or only via serial retry. This exercises production promotion and cleanup,
// without introducing a runtime strategy switch.
func TestPromotionLoopback(t *testing.T) {
	for _, arm := range []string{"current", "delay", "serial"} {
		t.Run(arm, func(t *testing.T) {
			const host = "play.udon.dance"
			data := strings.Repeat("r", int(DefaultBlockSize))
			history := NewDownloadRoutes(true, "")
			history.policyDraw = func() float64 { return 0 }
			entered := make(chan struct{})
			stopped := make(chan struct{})
			var calls atomic.Int32
			var backupAt atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/old" {
					close(entered)
					defer close(stopped)
					select {
					case <-r.Context().Done():
						return
					case <-time.After(850 * time.Millisecond):
						http.Error(w, "temporary", 503)
						return
					}
				}
				backupAt.Store(time.Now().UnixNano())
				serveFixtureContent(w, r, data)
			}))
			defer upstream.Close()
			var paths routeFixture
			for i, name := range []string{"old", "spare"} {
				paths = append(paths, upstreamrequest.Candidate{Host: host, IP: fmt.Sprintf("192.0.2.%d", i+1), Mode: "direct",
					Transport: resourceTransportFunc(func(r *http.Request) (*http.Response, error) {
						local, err := http.NewRequestWithContext(r.Context(), r.Method, upstream.URL+"/"+name, nil)
						if err != nil {
							return nil, err
						}
						local.Header = r.Header.Clone()
						res, err := upstream.Client().Transport.RoundTrip(local)
						if res != nil {
							res.Request = r
						}
						return res, err
					})})
			}
			s, _ := setup(t, nil, func(c *Config) {
				c.DirectCandidates = paths
				c.DownloadRoutes = history
				c.DownloadConcurrencySoftLimit = 1
			})
			target := videoURL(data)
			// Bound the download independently of fixture database creation.
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			prefetched := make(chan error, 1)
			go func() { _, err := s.Prefetch(ctx, target); prefetched <- err }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			ready := func() {
				history.record(routeKey{host, paths[1].IP}, "download", DefaultBlockSize, false, 100*time.Millisecond)
			}
			if arm == "current" {
				ready()
			}
			begin := time.Now()
			read := make(chan *responseRecorder, 1)
			go func() {
				read <- requestContext(ctx, s, http.MethodGet, target, map[string]string{"Range": fmt.Sprintf("bytes=0-%d", len(data)-1)})
			}()
			if arm == "delay" {
				time.Sleep(250 * time.Millisecond)
				ready()
			}
			select {
			case resp := <-read:
				if resp.Code != 206 || resp.aborted || resp.Body.String() != data {
					t.Fatalf("incomplete read: status %d size %d", resp.Code, resp.Body.Len())
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			elapsed := time.Since(begin)
			select {
			case err := <-prefetched:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("original never closed")
			}
			if calls.Load() != 2 || backupAt.Load() == 0 {
				t.Fatal("attempt accounting", calls.Load())
			}
			t.Logf("PROMOTE %s spare_ms=%.1f delivered_ms=%.1f", arm, float64(backupAt.Load()-begin.UnixNano())/1e6, elapsed.Seconds()*1000)
		})
	}
}
