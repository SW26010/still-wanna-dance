//go:build swd_experiment && swd_live

package cacheproxy

import (
	"bufio"
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

type historyBatch struct {
	Panel, Round                  int
	Arm                           string
	Paths, Observations, Distinct int
	AgeHours                      [2]int
	// Positive durations are full validated transfers. Negative durations
	// are failed attempts, followed by a retry when possible.
	MS      [8][]int64
	PriorMS [8]int64
}

type historyAttempt struct {
	at      time.Time
	elapsed time.Duration
	failed  bool
	bytes   int64
}

func observedDay(t *testing.T, host, day string, downloadsOnly bool) map[string][]historyAttempt {
	files, err := filepath.Glob(filepath.Join(os.Getenv("SWD_HISTORY_LOGS"), strings.ReplaceAll(day, "-", "")+"*.log*"))
	if err != nil {
		t.Fatal("invalid log directory")
	}
	byIP := make(map[string][]historyAttempt)
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal("history open failed")
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(nil, 4<<20)
		for scan.Scan() {
			line := scan.Text()
			if !strings.Contains(line, " event_name=resource_route_attempt ") || !strings.HasPrefix(line, day) {
				continue
			}
			fields := strings.Fields(line)
			row := make(map[string]string)
			for _, token := range fields[1:] {
				if k, v, ok := strings.Cut(token, "="); ok {
					row[k] = v
				}
			}
			if row["host"] != host || row["ip"] == "" || row["ip"] == `""` || (row["source"] != "sample" && row["source"] != "download") {
				continue
			}
			if downloadsOnly && row["source"] != "download" {
				continue
			}
			at, e1 := time.Parse(time.RFC3339Nano, fields[0])
			duration, e2 := time.ParseDuration(row["duration"])
			size, e3 := strconv.ParseInt(row["bytes"], 10, 64)
			// Before 6cc51b51 the recorder passed bytes alone to record.
			var lost int64
			var e4 error
			if raw, ok := row["discarded_bytes"]; ok {
				lost, e4 = strconv.ParseInt(raw, 10, 64)
			}
			failed, e5 := strconv.ParseBool(row["network_failure"])
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
				t.Fatal("history format changed")
			}
			if duration > 0 && (failed || size == DefaultBlockSize) {
				ip := row["ip"]
				byIP[ip] = append(byIP[ip], historyAttempt{at, duration, failed, size + lost})
			}
		}
		f.Close()
		if scan.Err() != nil {
			t.Fatal("history scan failed")
		}
	}
	for _, obs := range byIP {
		slices.SortStableFunc(obs, func(a, b historyAttempt) int { return a.at.Compare(b.at) })
	}
	return byIP
}

func priorMean(obs []historyAttempt) float64 {
	var mean float64
	for _, x := range obs {
		if x.failed {
			continue
		}
		if mean == 0 {
			mean = x.elapsed.Seconds()
		} else {
			mean = (mean + x.elapsed.Seconds()) / 2
		}
	}
	return mean
}

func importHistory(h *DownloadRoutes, k routeKey, obs []historyAttempt, now time.Time) {
	e := h.entry(k, now)
	for _, x := range obs {
		e.ObservedAt, e.Failed = x.at, x.failed
		if !x.failed {
			e.BlockAt, e.BlockDuration = x.at, x.elapsed
		}
		h.addPolicy(k, e, routeSample(x.at, x.elapsed, x.failed, x.bytes), now)
	}
}

// Each endpoint supplies just its first recorded outcome the next day.
// Integrate over first-pick probabilities without issuing any requests.
func TestNextDayFirst(t *testing.T) {
	if os.Getenv("SWD_HISTORY_LOGS") == "" {
		t.Skip("local history required")
	}
	const host = "play.udon.dance"
	var prior, priorBusiness map[string][]historyAttempt
	for day := 1; day <= 19; day++ {
		date := time.Date(2026, 12, day, 0, 0, 0, 0, time.FixedZone("local", 8*3600))
		next := observedDay(t, host, date.Format(time.DateOnly), false)
		business := observedDay(t, host, date.Format(time.DateOnly), true)
		nextDayCost(t, host, date, "NEXT", prior, prior, next)
		// Hold eligibility and next-day business outcomes fixed. Only the prior evidence changes.
		nextDayCost(t, host, date, "DOWNLOAD", priorBusiness, priorBusiness, business)
		nextDayCost(t, host, date, "MIXED", priorBusiness, prior, business)
		prior, priorBusiness = next, business
	}
}

func nextDayCost(t *testing.T, host string, date time.Time, label string, eligible, old, next map[string][]historyAttempt) {
	var ips []string
	for ip, seq := range eligible {
		if len(next[ip]) > 0 && priorMean(seq) > 0 {
			ips = append(ips, ip)
		}
	}
	if len(ips) < 10 {
		return
	}
	slices.Sort(ips)
	h := NewDownloadRoutes(true, "")
	best := math.Inf(1)
	var bestIP string
	for _, ip := range ips {
		importHistory(h, routeKey{host, ip}, old[ip], date)
		cost := priorMean(old[ip])
		cold := h.entries[routeKey{host, ip}].cooling(date)
		if bestIP != "" && cold != h.entries[routeKey{host, bestIP}].cooling(date) {
			if cold {
				continue
			}
		} else if cost >= best {
			continue
		}
		best, bestIP = cost, ip
	}
	env := h.policyEnvironment(host, date)
	for _, slack := range []float64{0, 2} {
		options := make([]routePolicyCandidate, len(ips))
		bestIndex := -1
		for i, ip := range ips {
			options[i] = h.entries[routeKey{host, ip}].policyCandidate(env, date)
			if ip == bestIP {
				bestIndex = i
			}
		}
		applyRoutePolicy(options, slack, true)
		var cost, fail, mass [3]float64
		for i, ip := range ips {
			p := .05 / float64(len(ips))
			greedy := 0.
			if i == bestIndex {
				p += .95
				greedy = 1
			}
			x := next[ip][0]
			late := min(30., max(0., x.elapsed.Seconds()-slack))
			if x.failed {
				late = 30
			}
			for j, w := range []float64{options[i].probability, p, greedy} {
				mass[j] += w
				cost[j] += w * late * 1000
				if x.failed {
					fail[j] += w * 100
				}
			}
		}
		for i := range cost {
			if math.Abs(mass[i]-1) > 1e-7 {
				t.Fatal("probability mass")
			}
			cost[i] = math.Round(cost[i]*10) / 10
			fail[i] = math.Round(fail[i]*1000) / 1000
		}
		line, err := json.Marshal(map[string]any{"day": date.Day() - 1, "paths": len(ips), "slack": slack, "cost": cost, "failure": fail})
		if err != nil {
			t.Fatal("invalid summary")
		}
		t.Logf("%s %s", label, line)
	}
}

// Use a common prior day. Only attempts with a validated full block or a
// recorded network failure can update the dispatch evidence.
func HistoryTransfer(t *testing.T, host string, candidates []upstreamrequest.Candidate, send func(int, string) bool) func(string, int, int) historyBatch {
	now := time.Now()
	byIP := observedDay(t, host, now.AddDate(0, 0, -1).Format(time.DateOnly), false)
	var base historyBatch
	var paths []upstreamrequest.Candidate
	means := map[string]float64{}
	base.AgeHours[0] = 48
	for _, c := range candidates {
		if c.Host != host || means[c.IP] > 0 {
			continue
		}
		obs := byIP[c.IP]
		means[c.IP] = priorMean(obs)
		if means[c.IP] == 0 {
			continue
		}
		for _, x := range obs {
			age := int(now.Sub(x.at) / time.Hour)
			base.AgeHours[0] = min(base.AgeHours[0], age)
			base.AgeHours[1] = max(base.AgeHours[1], age)
		}
		base.Observations += len(obs)
		paths = append(paths, c)
	}
	base.Paths = len(paths)
	if len(paths) < 8 || len(paths) > 1024 {
		t.Fatal("history candidate count outside trial bounds")
	}
	return func(arm string, panel, round int) historyBatch {
		result := base
		result.Arm, result.Panel, result.Round = arm, panel, round
		h := NewDownloadRoutes(true, "")
		for _, c := range paths {
			importHistory(h, routeKey{host, c.IP}, byIP[c.IP], now)
		}
		rng := rand.New(rand.NewPCG(uint64(8101+panel*4+round), 43))
		var chosen [8]string
		var deadlines [8]time.Time
		distinct := map[string]bool{}
		pool := slices.Clone(paths)
		for i := range chosen {
			rng.Shuffle(len(pool), func(a, b int) { pool[a], pool[b] = pool[b], pool[a] })
			draw := rng.Float64()
			h.policyDraw = func() float64 { return draw }
			a := &resourceAttempts{persistent: true, routing: &blockRouting{}}
			options := h.trialFirst(arm, pool, a, means, draw)
			deadlines[i] = time.Now().Add(time.Duration((i+round)%2) * 2 * time.Second)
			c, n, _ := h.chooseForAttempt(host, options, nil, deadlines[i], a, nil)
			if n == 0 {
				t.Fatal("no eligible route")
			}
			chosen[i] = c.IP
			distinct[c.IP] = true
			result.PriorMS[i] = h.entries[routeKey{host, c.IP}].BlockDuration.Milliseconds()
		}
		result.Distinct = len(distinct)
		var wg sync.WaitGroup
		for i, ip := range chosen {
			wg.Go(func() {
				for n := 0; n < 2; n++ {
					begin := time.Now()
					ok := send(i, ip)
					ms := max(1, time.Since(begin).Milliseconds())
					h.release(routeKey{host, ip})
					if !ok {
						ms = -ms
					}
					result.MS[i] = append(result.MS[i], ms)
					if ok || n == 1 {
						return
					}
					a := &resourceAttempts{persistent: true, routing: &blockRouting{dispatched: true}}
					c, count, _ := h.chooseForAttempt(host, paths, map[string]bool{ip: true}, deadlines[i], a, nil)
					if count == 0 {
						return
					}
					ip = c.IP
				}
			})
		}
		wg.Wait()
		return result
	}
}
