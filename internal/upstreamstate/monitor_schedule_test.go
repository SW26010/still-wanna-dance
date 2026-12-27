package upstreamstate

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

func TestCandidateChangesWaitForScheduledCheck(t *testing.T) {
	for _, when := range []string{"during check", "between checks"} {
		t.Run(when, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &candidateFixture{expires: time.Now().Add(time.Hour), changed: make(chan struct{})}
				addCandidate := sync.OnceFunc(func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.second = true
					close(f.changed)
					f.changed = make(chan struct{})
				})
				ch := upstreamrequest.NewChannel()
				ch.Publish(f)
				m, err := NewMonitor(Options{Channel: ch, PlaybackSong: func(context.Context, int64) int64 {
					if when == "during check" {
						addCandidate()
					}
					return 42
				}})
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				if err := m.Start(); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				due := m.Snapshot().NextCheck
				if when == "between checks" {
					time.Sleep(time.Second)
					addCandidate()
					synctest.Wait()
				}
				if !due.After(time.Now()) || !m.Snapshot().NextCheck.Equal(due) {
					t.Fatalf("candidate change disturbed scheduled check at %v", due)
				}
				// Membership changes immediately, but the new IP has no measurement yet.
				if r := m.Results(Catalog); len(r) != 2 || r[0].State != "available" || r[1].State != "unknown" {
					t.Fatalf("before scheduled check: %+v", r)
				}
				time.Sleep(time.Until(due))
				synctest.Wait()
				if r := m.Results(Catalog); len(r) != 2 || r[1].State != "available" {
					t.Fatalf("after scheduled check: %+v", r)
				}
			})
		})
	}
}

func TestShortDNSLeaseDoesNotRepeatHealthyChecks(t *testing.T) {
	for _, lease := range []time.Duration{time.Hour, 45 * time.Second} {
		t.Run(lease.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, candidates := candidateMonitor(t)
				candidates.expires = time.Now().Add(lease)
				var catalogs, playback atomic.Int32
				m.onProgress = func(_ context.Context, p CheckProgress) {
					if p.Operation == Catalog {
						catalogs.Add(1)
					}
				}
				m.onPlaybackURL = func(context.Context, PlaybackURLResponse) { playback.Add(1) }
				if err := m.Start(); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				first := playback.Load()
				time.Sleep(5 * time.Second)
				synctest.Wait()
				if catalogs.Load() != 1 || playback.Load() != first {
					t.Fatalf("unchanged DNS candidates repeated healthy checks: catalogs=%d playback=%d (initial %d)", catalogs.Load(), playback.Load(), first)
				}
				m.Close()
			})
		})
	}
}
