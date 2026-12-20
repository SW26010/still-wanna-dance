//go:build swd_experiment

package measure_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"still-wanna-dance/experiments/design-review/measure"
)

// The promoted read is followed by four sequential reads. Two future
// blocks are already in flight. Each frees a slot for one more block.
// Additional flows consume capacity but never count as player waits.
func raceTrial(t *testing.T, seed, peers int, capacity float64, mode, arm string) measure.Sample {
	rng := rand.New(rand.NewPCG(uint64(seed), 415))
	const dt = .01
	// Slots 0 and 1 share the first block. Slots 2..5 feed the player.
	const maxFlows = 15 + 4
	var bytes, rates [maxFlows]float64
	var finished [maxFlows]int
	bytes[0] = .05 + .8*rng.Float64()
	// Preserve the original draws for the 2- and 8-peer cases.
	for i := range 12 {
		rates[i] = .5 + .6*rng.Float64()
	}
	rates[1] = .7 + .6*rng.Float64()
	setup := 8 + rng.IntN(25)
	recover := 160 + rng.IntN(400)
	interval := 60 + rng.IntN(80)
	failOld, failNew := rng.Float64() < .05, rng.Float64() < .05
	failureAt := bytes[0] + (1-bytes[0])*(.3+.6*rng.Float64())
	newFailureAt := .2 + .7*rng.Float64()
	for i := 12; i < peers+4; i++ {
		rates[i] = .5 + .6*rng.Float64()
	}
	backup, silence, winner := -1, 0, -1
	row := measure.Sample{"overlap": 0, "waste": 0, "extra": 0, "fail": 0, "peak": 0, "first": 0, "follow": 0, "limited": 0}
	for tick := 0; tick < 6000; tick++ {
		if winner < 0 && backup < 0 && (finished[0] > 0 || arm == "current" || arm == "delay" && silence >= 25) {
			backup = tick
			if finished[0] == 0 {
				row["extra"] = 100
			}
		}
		var transfer [maxFlows]float64
		active := 0
		for i := 0; i < peers+4; i++ {
			if finished[i] != 0 || i < 2 && winner >= 0 || i == 1 && backup < 0 || (i == 4 || i == 5) && finished[i-2] == 0 {
				continue
			}
			active++
			if i == 1 && tick < backup+setup {
				continue
			}
			rate := rates[i]
			if i == 0 && tick < recover {
				switch mode {
				case "stall":
					rate = 0
				case "trickle":
					rate *= .08
				}
			}
			// Slow the link rate, then cap the last step at the remaining bytes.
			transfer[i] = min(rate, (1-bytes[i])/dt)
		}
		row["peak"] = max(row["peak"], float64(active))
		if winner < 0 && backup >= 0 && finished[0] == 0 && finished[1] == 0 {
			row["overlap"] += 10
		}
		link := capacity
		if mode == "shared" && tick < recover {
			link *= .18
		}
		if winner < 0 {
			var demand float64
			for _, rate := range transfer {
				demand += rate
			}
			if demand > link+1e-8 {
				row["limited"] = 100
			}
		}
		measure.ShareLink(transfer[:], link)
		before := bytes[0]
		used := 0.
		for i, rate := range transfer {
			if rate == 0 {
				continue
			}
			used += rate
			bytes[i] += rate * dt
			if bytes[i] >= 1-1e-9 || i == 0 && failOld && bytes[i] >= failureAt || i == 1 && failNew && bytes[i] >= newFailureAt {
				finished[i] = tick + 1
			}
		}
		if used > link+1e-8 {
			t.Fatal("egress exceeded")
		}
		if bytes[0] > before {
			silence = 0
		} else {
			silence++
		}
		if winner < 0 {
			if finished[0] > 0 && !failOld {
				winner = 0
			} else if finished[1] > 0 && !failNew {
				winner = 1
			}
			if winner >= 0 {
				row["first"] = float64(finished[winner] * 10)
				row["waste"] = bytes[1-winner] * 1024
			} else if finished[0] > 0 && finished[1] > 0 {
				row["wait"] = 60000
				row["waste"] = (bytes[0] + bytes[1]) * 1024
				row["fail"] = 100
				return row
			}
		}
		if winner >= 0 && finished[4] > 0 && finished[5] > 0 {
			// Request the next block after consuming the previous one,
			// advancing the playback clock only while data is available.
			at := finished[winner]
			for _, ready := range finished[2:6] {
				at += interval
				row["follow"] += float64(max(0, ready-at) * 10)
				at = max(at, ready)
			}
			row["wait"] = row["first"] + row["follow"]
			if row["wait"] != float64((at-4*interval)*10) || row["peak"] > float64(peers+2) {
				t.Fatal("reader accounting")
			}
			return row
		}
	}
	t.Fatal("undrained transfers")
	return nil
}

func TestTrickleCompletesAtReducedRate(t *testing.T) {
	// Seed 4058 needs 0.150408 MiB / (0.949919 MiB/s * 8%) = 1.9792 s.
	// The primary finishes before recovery, on the 198th 10 ms step.
	const want = 1980
	serial := raceTrial(t, 4058, 8, 100e6/(8<<20), "trickle", "serial")
	if serial["first"] != want {
		t.Errorf("serial first block took %.0f ms, want %d ms", serial["first"], want)
	}
	// At higher concurrency the backup takes longer than the slow primary.
	racing := raceTrial(t, 4058, 15, 50e6/(8<<20), "trickle", "current")
	if racing["first"] != want {
		t.Errorf("raced first block took %.0f ms, want %d ms", racing["first"], want)
	}
}

func TestPairedRace(t *testing.T) {
	for _, link := range []struct {
		label        string
		mibPerSecond float64
		peers        []int
	}{
		{"1", 1, []int{2, 8}},
		{"4", 4, []int{2, 8}},
		{"50Mbps", 50e6 / (8 << 20), []int{8, 15}},
		{"100Mbps", 100e6 / (8 << 20), []int{8, 15}},
		{"200Mbps", 200e6 / (8 << 20), []int{8, 15}},
	} {
		for _, peers := range link.peers {
			for _, mode := range []string{"normal", "trickle", "stall", "shared"} {
				scene := fmt.Sprintf("race/%s-%d-%s", link.label, peers, mode)
				for seed := 4001; seed <= 4064; seed++ {
					for _, arm := range []string{"current", "delay", "serial"} {
						measure.Log(t, scene, arm, seed, raceTrial(t, seed, peers, link.mibPerSecond, mode, arm))
					}
				}
			}
		}
	}
}
