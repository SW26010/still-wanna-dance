//go:build swd_experiment && swd_live

package cacheproxy_test

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamnet"
	"still-wanna-dance/internal/upstreamrequest"
)

// Explicitly opt-in real upstream experiment. Discard all bodies. Never
// log an address, request URL, raw error, or local instance state.
func TestFieldTransfer(t *testing.T) {
	for panel := range 3 {
		if !t.Run(strconv.Itoa(panel), func(t *testing.T) { fieldTransfer(t, panel) }) {
			break
		}
	}
}

func openField(t *testing.T, ctx context.Context) (*upstreamrequest.Pool, *upstreamcheck.Sample, []upstreamrequest.Candidate) {
	dns := upstreamnet.NewDirectResolver(nil)
	t.Cleanup(func() { dns.Close() })
	pool, err := upstreamrequest.NewPool(dns)
	if err != nil {
		t.Fatal("no direct pool")
	}
	t.Cleanup(pool.CloseIdleConnections)
	api, err := pool.Candidates(ctx, catalogmeta.UdonURL)
	if err != nil || len(api) == 0 {
		t.Fatal("no metadata candidates")
	}
	var sample *upstreamcheck.Sample
	for _, c := range api[:min(2, len(api))] {
		_, s, _ := upstreamcheck.ProbePlayback(ctx, []*http.Client{{Transport: c.Transport}}, upstreamcheck.DefaultPolicy(), 1343, playbacksource.Entries()[0])
		if s != nil && s.Size >= 9*cacheproxy.DefaultBlockSize {
			sample = s
			break
		}
	}
	if sample == nil {
		t.Fatal("no valid sample")
	}
	all, err := pool.Candidates(ctx, sample.URL)
	if err != nil {
		t.Fatal("video DNS unavailable")
	}
	return pool, sample, all
}

// Only the current candidate pool can supply an address. Historical logs
// are a local source of prior observations, never an input to dialing.
func TestHistoryTransfer(t *testing.T) {
	if os.Getenv("SWD_HISTORY_LOGS") == "" {
		t.Skip("requires a local history directory")
	}
	for panel := range 2 {
		if !t.Run(strconv.Itoa(panel), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			pool, sample, all := openField(t, ctx)
			if sample.Size < 17*cacheproxy.DefaultBlockSize {
				t.Fatal("sample too short")
			}
			cfg := cacheproxy.DefaultConfig()
			cfg.DirectCandidates = pool
			send := func(slot int, ip string) bool {
				local := cfg
				local.DownloadRoutes = cacheproxy.NewDownloadRoutes(true, "")
				block := int64(1 + panel*8 + slot)
				return cacheproxy.SampleBlockOnIP(ctx, local, &http.Client{}, sample.URL, block, ip) == nil
			}
			run := cacheproxy.HistoryTransfer(t, sample.Host, all, send)
			for round := range 4 {
				arms := []string{"current", "load"}
				if (round == 1 || round == 2) != (panel == 1) {
					slices.Reverse(arms)
				}
				for _, arm := range arms {
					result := run(arm, panel, round)
					encoded, err := json.Marshal(result)
					if err != nil || ctx.Err() != nil {
						t.Fatal("history panel incomplete")
					}
					t.Logf("HISTORY %s", encoded)
					time.Sleep(time.Second)
				}
			}
		}) {
			break
		}
	}
}

func fieldTransfer(t *testing.T, panel int) {
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	pool, sample, all := openField(t, ctx)
	var paths []upstreamrequest.Candidate
	var ips []string
	for _, c := range all {
		if net.ParseIP(c.IP).To4() != nil && c.Host == sample.Host && !slices.Contains(ips, c.IP) {
			paths = append(paths, c)
			ips = append(ips, c.IP)
		}
		if len(ips) == 8 {
			break
		}
	}
	if len(ips) < 8 {
		t.Fatal("incomplete pool")
	}
	cfg := cacheproxy.DefaultConfig()
	cfg.DirectCandidates = pool
	batch := func(chosen []string, calibrate bool) []time.Duration {
		times := make([]time.Duration, len(chosen))
		var wg sync.WaitGroup
		for i, ip := range chosen {
			wg.Go(func() {
				local := cfg
				local.DownloadRoutes = cacheproxy.NewDownloadRoutes(true, "")
				block := int64(i + 1)
				if calibrate {
					block = 0
				}
				start := time.Now()
				if cacheproxy.SampleBlockOnIP(ctx, local, &http.Client{}, sample.URL, block, ip) == nil {
					times[i] = time.Since(start)
				}
			})
		}
		wg.Wait()
		return times
	}
	times := batch(ips, true)
	t.Logf("CALIBRATION %v", times)
	var valid []upstreamrequest.Candidate
	var observed []time.Duration
	for i, d := range times {
		if d > 0 {
			valid = append(valid, paths[i])
			observed = append(observed, d)
		}
	}
	if len(valid) < 4 {
		t.Fatal("fewer than four valid calibrated routes")
	}
	arms := []string{"current", "EWMA", "load"}
	rand.New(rand.NewPCG(6101, 9)).Shuffle(3, func(i, j int) { arms[i], arms[j] = arms[j], arms[i] })
	// Each arm occurs twice in every position across all six orders.
	arms = append(arms[panel:], arms[:panel]...)
	for round := range 2 {
		if round == 1 {
			slices.Reverse(arms)
		}
		for _, arm := range arms {
			chosen := cacheproxy.FieldBatch(arm, 6101+uint64(2*panel+round), valid, observed)
			if len(chosen) != len(valid) {
				t.Fatal("incomplete reservations")
			}
			time.Sleep(time.Second)
			results := batch(chosen, false)
			var columns []int
			successes := 0
			for i, ip := range chosen {
				columns = append(columns, slices.Index(ips, ip))
				if results[i] > 0 {
					successes++
				}
			}
			t.Logf("BATCH round=%d arm=%s slots=%v durations=%v", round, arm, columns, results)
			if successes == 0 {
				t.Fatal("all transfers failed")
			}
		}
	}
}
