//go:build swd_experiment && swd_live

package cacheproxy

import (
	"math/rand/v2"
	"slices"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// FieldBatch reserves all first choices before sending a simultaneous
// burst. Recreate a private history for every arm. No production instance.
func FieldBatch(arm string, seed uint64, paths []upstreamrequest.Candidate, times []time.Duration) []string {
	h := NewDownloadRoutes(true, "")
	means := map[string]float64{}
	host := paths[0].Host
	for i, c := range paths {
		h.record(routeKey{host, c.IP}, "sample", DefaultBlockSize, false, times[i])
		means[c.IP] = times[i].Seconds()
	}
	candidates := slices.Clone(paths)
	rng := rand.New(rand.NewPCG(seed, 171))
	var chosen []string
	for i := range len(paths) {
		rng.Shuffle(len(paths), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
		draw := rng.Float64()
		h.policyDraw = func() float64 { return draw }
		a := &resourceAttempts{persistent: true, routing: &blockRouting{}}
		pool := h.trialFirst(arm, candidates, a, means, draw)
		c, n, _ := h.chooseForAttempt(host, pool, nil, time.Now().Add(time.Duration(i%2)*2*time.Second), a, nil)
		if n == 0 {
			return nil
		}
		chosen = append(chosen, c.IP)
	}
	return chosen
}
