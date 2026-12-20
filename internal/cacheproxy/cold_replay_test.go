//go:build swd_experiment && swd_live

package cacheproxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Archived input only. I is an index into the same 1,000-route roster in each batch.
// Each arm requested block zero. The original harness shared transfers for equal (slot,I).
type coldResult struct {
	I          int
	OK         bool
	Secs, When float64
	Body       int64
}

func coldTime(t float64) time.Time { return time.UnixMicro(int64(math.Round(t * 1e6))) }

func coldHistory(t *testing.T, root, name string) map[int][]historyAttempt {
	var rows []struct {
		I     int
		At, D float64
		B     int64
		F     bool
	}
	data, err := os.ReadFile(filepath.Join(root, "init-"+name+".json"))
	if err != nil || json.Unmarshal(data, &rows) != nil || len(rows) == 0 {
		t.Fatal("missing archive calibration", name)
	}
	out := map[int][]historyAttempt{}
	for _, x := range rows {
		if x.I < 0 || x.I >= 1000 || x.D <= 0 || (!x.F && x.B != DefaultBlockSize) {
			t.Fatal("bad initial observation")
		}
		out[x.I] = append(out[x.I], historyAttempt{coldTime(x.At), time.Duration(x.D * 1e9), x.F, x.B})
	}
	return out
}

func coldSlots(t *testing.T, raw map[string]json.RawMessage) []map[int]coldResult {
	var slots []map[int]coldResult
	for key, b := range raw {
		switch key {
		case "scored", "idx", "size", "prod":
			continue // prod has no pinned route.
		}
		var results []coldResult
		if b[0] == '{' {
			b = append(append([]byte{'['}, b...), ']')
		}
		if json.Unmarshal(b, &results) != nil || len(results) == 0 {
			t.Fatal("unrecognized arm")
		}
		if slots == nil {
			for range results {
				slots = append(slots, map[int]coldResult{})
			}
		}
		if len(results) != len(slots) {
			t.Fatal("unpaired slots")
		}
		for i, x := range results {
			if x.I < 0 || x.I >= 1000 || x.Secs <= 0 || x.OK && x.Body != DefaultBlockSize {
				t.Fatal("bad measured block")
			}
			if prev, ok := slots[i][x.I]; ok && prev != x {
				t.Fatal("inconsistent shared transfer")
			}
			slots[i][x.I] = x
		}
	}
	return slots
}

// Only prior rounds contribute. Keep the host's background evidence even when
// conditioning this decision on just the measured alternatives.
func coldDecision(t *testing.T, at time.Time, history map[int][]historyAttempt, measured map[int]coldResult) {
	const host = "cold.example"
	h := NewDownloadRoutes(true, "")
	var full, subset []eligibleRoute
	var means [1000]float64
	var empty routeEntry
	for i := range 1000 {
		ip := fmt.Sprintf("198.18.%d.%d", i/250, i%250+1)
		key := routeKey{host, ip}
		if seq := history[i]; len(seq) > 0 {
			slices.SortStableFunc(seq, func(a, b historyAttempt) int { return a.at.Compare(b.at) })
			if seq[len(seq)-1].at.After(at) {
				t.Fatal("lookahead in archived history")
			}
			importHistory(h, key, seq, at)
			means[i] = priorMean(seq)
		}
		entry := h.entries[key]
		if entry == nil {
			entry = &empty
		}
		full = append(full, eligibleRoute{index: i, entry: entry})
		if _, ok := measured[i]; ok {
			if means[i] <= 0 {
				t.Fatal("missing successful prior")
			}
			subset = append(subset, full[i])
		}
	}
	mean := func(i int) float64 { return means[i] }
	_, covered := measured[trialEWMA(full, mean, at, false).index]
	best := trialEWMA(subset, mean, at, false)
	near := nearEWMA(subset, mean, at, best)
	env := h.policyEnvironment(host, at)
	// Each cell stores EWMA ms, signed elapsed ms, discarded bytes, retry column,
	// current and single-attempt scoring p(0), p(2) in millionths.
	cells := make([][8]int, len(subset))
	var mass, minimum [2]int
	for k, slack := range []float64{0, 2} {
		seen := 0.
		for i, c := range trialScores(full, env, at, slack, true) {
			if _, ok := measured[i]; ok {
				seen += c.probability
			}
		}
		mass[k] = int(math.Round(1e6 * seen))
		options := trialScores(subset, env, at, slack, true)
		single := trialScores(subset, env, at, slack, false)
		for i, c := range options {
			cells[i][4+k] = int(math.Round(1e6 * c.probability))
			cells[i][6+k] = int(math.Round(1e6 * single[i].probability))
			if c.loss < options[minimum[k]].loss {
				minimum[k] = i
			}
		}
	}
	greedy := -1
	for i, r := range subset {
		if r.index == best.index {
			greedy = i
		}
		x := measured[r.index]
		cells[i][0] = int(math.Round(1000 * means[r.index]))
		cells[i][1] = int(math.Round(x.Secs * 1000))
		cells[i][3] = -1
		if !x.OK {
			if x.Secs < 30 {
				t.Fatal("retry deadline assumption changed")
			}
			cells[i][1] *= -1
			cells[i][2] = int(x.Body)
			rest := slices.Delete(slices.Clone(subset), i, i+1)
			next := rest[preferredEligibleRoute(rest, at, at.Add(time.Duration(x.Secs*1e9)))].index
			for j, other := range subset {
				if other.index == next {
					cells[i][3] = j
				}
			}
		}
	}
	line, err := json.Marshal([]any{greedy, minimum, covered, mass, near, cells})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("COLD %s", line)
}

func TestArchivedColdChoices(t *testing.T) {
	root := os.Getenv("SWD_COLD_ARCHIVE")
	if root == "" {
		t.Skip("local cold-selection archive required")
	}
	for _, name := range []string{"ab", "hold", "leaders-live", "leaders-pairs", "leader-recheck", "recheck0103", "cold0113", "cold0114"} {
		data, err := os.ReadFile(filepath.Join(root, name+".jsonl"))
		if err != nil {
			t.Fatal("missing archive", name)
		}
		var history map[int][]historyAttempt
		for j, b := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
			var raw map[string]json.RawMessage
			var scored float64
			if json.Unmarshal(b, &raw) != nil || json.Unmarshal(raw["scored"], &scored) != nil {
				t.Fatal("bad archived round")
			}
			reset := fmt.Sprintf("%s-%d", name, j)
			if _, err := os.Stat(filepath.Join(root, "init-"+reset+".json")); err == nil {
				history = coldHistory(t, root, reset)
			} else if j == 0 {
				history = coldHistory(t, root, name)
			}
			slots := coldSlots(t, raw)
			t.Logf("BATCH %s", name)
			for _, slot := range slots {
				var low, high float64 = math.Inf(1), 0.
				for _, x := range slot {
					low = min(low, x.When)
					high = max(high, x.When)
				}
				if high-low > .00031 {
					t.Fatal("start skew above 0.31 ms")
				}
				if len(slot) == 1 {
					t.Log("SINGLE")
					continue
				}
				coldDecision(t, coldTime(scored), history, slot)
			}
			// Even different slots in this round were launched together.
			for _, slot := range slots {
				for i, x := range slot {
					if x.When < scored {
						t.Fatal("start before decision")
					}
					history[i] = append(history[i], historyAttempt{coldTime(x.When + x.Secs), time.Duration(x.Secs * 1e9), !x.OK, x.Body})
				}
			}
		}
	}
}
