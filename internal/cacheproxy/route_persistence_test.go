package cacheproxy

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestRouteRestartPreservesSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const host = "media.example"
		a, b := routeKey{host, "192.0.2.1"}, routeKey{host, "192.0.2.2"}
		path := filepath.Join(t.TempDir(), "routes.json")
		h := NewDownloadRoutes(true, path)
		h.record(a, "download", DefaultBlockSize, false, 500*time.Millisecond)
		h.record(b, "sample", DefaultBlockSize, false, 2*time.Second)
		h.record(routeKey{"other.example", b.ip}, "sample", DefaultBlockSize, false, time.Second)
		h.Flush()
		time.Sleep(time.Minute)
		h.record(a, "download", DefaultBlockSize, false, 1500*time.Millisecond)
		h.record(b, "download", DefaultBlockSize/4, true, 3*time.Second)
		h.Flush()

		compare := func(restored *DownloadRoutes) {
			t.Helper()
			now := time.Now()
			candidates := func(routes *DownloadRoutes) []routePolicyCandidate {
				env := routes.policyEnvironment(host, now)
				return []routePolicyCandidate{
					routes.entries[a].policyCandidate(env, now),
					routes.entries[b].policyCandidate(env, now),
					(*routeEntry)(nil).policyCandidate(env, now),
				}
			}
			before, after := candidates(h), candidates(restored)
			if restored.entries[b] == nil || after[1].lastBlock != 0 || restored.entries[b].retry != (retryBackoff{}) {
				t.Fatal("failed IP regained a recheck bonus or retained its backoff")
			}
			for _, slack := range []float64{0, 2, 30, math.Inf(1)} {
				applyRoutePolicy(before, slack, true)
				applyRoutePolicy(after, slack, true)
				for i := range before {
					if diff := math.Abs(before[i].probability - after[i].probability); diff > 1e-12 || math.IsNaN(diff) {
						t.Fatalf("route %d at %v seconds: %g before restart, %g after", i, slack, before[i].probability, after[i].probability)
					}
				}
			}
		}
		time.Sleep(time.Minute)
		restored := NewDownloadRoutes(true, path)
		compare(restored)
		// A short tail triggers a second save but must not refresh policy age.
		restored.record(a, "download", 1024, false, time.Millisecond)
		restored.Flush()
		time.Sleep(22 * time.Hour)
		compare(NewDownloadRoutes(true, path))
	})
}

func TestRouteFailureAloneSchedulesSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "routes.json")
		k := routeKey{"media.example", "192.0.2.1"}
		h := NewDownloadRoutes(true, path)
		h.record(k, "download", DefaultBlockSize/2, true, time.Second)
		time.Sleep(4 * time.Second)
		h.record(k, "sample", 0, true, time.Second)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected file before flush: %v", err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		entry := NewDownloadRoutes(true, path).entries[k]
		if entry == nil || !entry.Failed || entry.policy == nil || entry.policy.Own != h.entries[k].policy.Own || entry.policy.Recent != h.entries[k].policy.Recent {
			t.Fatalf("failure statistics did not survive the coalesced save: %+v", entry)
		}
	})
}

func TestRouteStatsOutliveMeasurement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "routes.json")
		k := routeKey{"media.example", "192.0.2.1"}
		h := NewDownloadRoutes(true, path)
		for range 8 {
			h.record(k, "download", DefaultBlockSize, false, time.Second)
		}
		h.Flush()
		time.Sleep(24 * time.Hour)
		h = NewDownloadRoutes(true, path)
		e := h.entries[k]
		if e == nil || e.measured(time.Now()) || len(h.Snapshot()) != 0 {
			t.Fatal("expected hidden historical evidence without a current measurement")
		}
		if c := e.policyCandidate(routeOutcomes{}, time.Now()); c.observations != 4 || c.lastBlock != 0 {
			t.Fatalf("after one day: %g observations, last block %g", c.observations, c.lastBlock)
		}
		time.Sleep(13*24*time.Hour - time.Second)
		h.record(k, "download", 1024, false, time.Millisecond)
		h.Flush()
		probability := func(routes *DownloadRoutes) float64 {
			now := time.Now()
			env := routes.policyEnvironment(k.host, now)
			pool := []routePolicyCandidate{
				routes.entries[k].policyCandidate(env, now),
				(*routeEntry)(nil).policyCandidate(env, now),
			}
			applyRoutePolicy(pool, 0, true)
			return pool[0].probability
		}
		if live, restored := probability(h), probability(NewDownloadRoutes(true, path)); live <= .5 || live != restored {
			t.Fatalf("just before expiry: live %g, restored %g", live, restored)
		}
		time.Sleep(time.Second)
		restored := NewDownloadRoutes(true, path)
		if e := restored.entries[k]; e == nil || e.policy != nil {
			t.Fatal("short tail should survive without the expired statistics")
		}
		if live, restarted := probability(h), probability(restored); live != .5 || live != restarted {
			t.Errorf("at expiry: live %g, restored %g", live, restarted)
		}

		h.record(k, "download", DefaultBlockSize, false, time.Second)
		h.Flush()
		e = NewDownloadRoutes(true, path).entries[k]
		if got := e.policyCandidate(routeOutcomes{}, time.Now()).observations; got != 1 {
			t.Errorf("first full block after expiry: %g observations, want 1", got)
		}
	})
}

func TestRouteRestoreIgnoresInvalidEvidence(t *testing.T) {
	now := time.Now()
	r := savedRoute{
		RouteObservation: RouteObservation{Host: "media.example", IP: "192.0.2.1", ObservedAt: now, Source: "sample"},
		Policy:           routeSample(now, time.Second, false, DefaultBlockSize),
	}
	bad, future := r, r
	bad.IP, bad.Policy.Recent.Seconds[0] = "192.0.2.2", -1
	future.IP, future.Policy.At = "192.0.2.3", now.Add(time.Hour)
	path := filepath.Join(t.TempDir(), "routes.json")
	raw, err := json.Marshal(routeFile{Version: 2, Routes: []savedRoute{r, bad, future, r}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewDownloadRoutes(true, path)
	if env := h.policyHosts[r.Host]; env == nil || env.routes != 1 || env.recent.mass() > 1 {
		t.Fatalf("invalid or duplicate evidence contributed to host: %+v", env)
	}
}
