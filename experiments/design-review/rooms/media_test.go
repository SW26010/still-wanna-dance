//go:build swd_experiment

package main

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// A byte prefix ends at the earliest presentation time in any missing
// block. The MP4 scan assigns a cross-block sample to both blocks.
type mediaIndex struct {
	size   int64
	prefix []float64
}

func readIndexes(t *testing.T, root string) map[string]mediaIndex {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, "part-*.jsonl"))
	if err != nil || len(paths) == 0 {
		t.Fatal("missing local MP4 index")
	}
	result := map[string]mediaIndex{}
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal("cannot read media index")
		}
		d := json.NewDecoder(f)
		for {
			var m struct {
				Key              string
				Bytes            int64
				Progressive      bool
				ContainerSeconds float64
				Blocks           [][]*float64
			}
			err := d.Decode(&m)
			if err == io.EOF {
				break
			}
			if err != nil || m.Key == "" || m.ContainerSeconds <= 0 || len(m.Blocks) != int((m.Bytes+(1<<20)-1)>>20) {
				t.Fatal("invalid MP4 index")
			}
			if _, exists := result[m.Key]; exists {
				t.Fatal("duplicate file in MP4 index")
			}
			var prefix []float64
			if m.Progressive {
				prefix = make([]float64, len(m.Blocks)+1)
				prefix[len(m.Blocks)] = m.ContainerSeconds
				for j := len(m.Blocks) - 1; j >= 0; j-- {
					prefix[j] = prefix[j+1]
					if pts := m.Blocks[j][0]; pts != nil {
						prefix[j] = min(prefix[j], *pts)
					}
				}
			}
			result[m.Key] = mediaIndex{m.Bytes, prefix}
		}
		f.Close()
	}
	return result
}

// Rows store anonymous rate bins and cumulative block counts only. No
// resource identities, file timelines or visit order leave the machine.
type mediaData struct {
	Excluded [5]int
	Pairs    [][9]int
	Coverage map[string][][8]int
}

func readMedia(t *testing.T) mediaData {
	t.Helper()
	raw, err := os.ReadFile("../../../docs/evidence/design-review-20261220/reader-media.json")
	if err != nil {
		t.Fatal(err)
	}
	var data mediaData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

type mediaPair struct {
	r    rates
	a, b []float64
}

// The public bins suffice to check the 30-second target without the files.
func TestReaderMediaTarget(t *testing.T) {
	data := readMedia(t)
	synctest.Test(t, func(t *testing.T) {
		count, both := 0, 0
		for _, p := range data.Pairs {
			r := rates{time.Duration(p[0]) * time.Second / 10, time.Duration(p[1]) * time.Second / 10}
			n := admitted(t, r, 4*r.a, false)
			// Both readers already have a pending block in the 16 slots.
			a, b := max(1, p[6]-4), p[7]
			if (n >= a && 16-n >= b) != (a+b <= 16) {
				t.Fatal("30-second target missed despite enough slots")
			}
			count += p[8]
			if a+b <= 16 {
				both += p[8]
			}
		}
		if count != 184 || both != 177 {
			t.Fatalf("both ready in %d of %d", both, count)
		}
		t.Logf("30 seconds on both sides: all %d achievable pairs out of %d", both, count)
	})
}

func TestReaderMediaSource(t *testing.T) {
	root := os.Getenv("SWD_COVERAGE_INDEX")
	if root == "" {
		t.Skip("requires private VRC logs, song catalog and MP4 indexes")
	}
	index := readIndexes(t, root)
	catalog := readCatalog(t, os.Getenv("SWD_COVERAGE_LIBRARY"))
	visits, _ := readVisits(os.Getenv("SWD_COVERAGE_LOGS"))
	public, _ := publicVisits(visits)
	got := mediaData{Coverage: map[string][][8]int{}}
	bins := map[[8]int]int{}
	var pairs []mediaPair
	for _, v := range public {
		for _, a := range v.plays {
			for _, b := range a.previews {
				x, y := catalog[a.id], catalog[b.id]
				u, w := index[x.key], index[y.key]
				switch {
				case x.size == 0 || y.size == 0:
					got.Excluded[0]++
				case x.key == y.key:
					got.Excluded[1]++
				case u.size != x.size || w.size != y.size:
					got.Excluded[2]++
				case u.prefix == nil || w.prefix == nil:
					got.Excluded[3]++
				case u.size < 20<<20:
					got.Excluded[4]++
				default:
					pair := mediaPair{rates{x.perMiB, y.perMiB}, u.prefix, w.prefix}
					pairs = append(pairs, pair)
					key := [8]int{deciseconds(pair.r.a), deciseconds(pair.r.b)}
					for i := range 3 {
						target := float64(10 * (i + 1))
						key[2+i*2], _ = slices.BinarySearch(pair.a, target)
						key[3+i*2], _ = slices.BinarySearch(pair.b, target)
					}
					bins[key]++
				}
			}
		}
	}
	if len(pairs) == 0 {
		t.Fatal("no files matched")
	}
	for k, n := range bins {
		row := [9]int{}
		copy(row[:], k[:])
		row[8] = n
		got.Pairs = append(got.Pairs, row)
	}
	slices.SortFunc(got.Pairs, func(a, b [9]int) int { return slices.Compare(a[:], b[:]) })
	synctest.Test(t, func(t *testing.T) {
		// Identical priorities give FIFO within the playback tier.
		firstA, firstB := admitted(t, rates{}, 0, false), admitted(t, rates{}, 0, true)
		if firstA != 15 || firstB != 1 {
			t.Fatal("unexpected same-rank split")
		}
		for _, have := range []int{0, 2, 4} {
			const arms = 7
			var total [arms]float64
			var rows [arms][8]int
			for _, p := range pairs {
				h := p.r.a * time.Duration(have)
				n := admitted(t, p.r, h, false)
				coverage := func(k int) float64 { return min(p.a[have+k], p.b[16-k]) }
				swd, best := coverage(n), 0.0
				for k := 1; k <= 15; k++ {
					best = max(best, coverage(k))
				}
				for j, c := range [arms]float64{coverage(firstA), coverage(firstB), coverage(8), coverage(8 - have/2), coverage(proportional(p.r)), swd, best} {
					total[j] += c
					for i := range 3 {
						if c >= float64(10*(i+1)) {
							rows[j][2+i]++
						}
					}
					switch {
					case swd > c:
						rows[j][5]++
					case swd == c:
						rows[j][6]++
					default:
						rows[j][7]++
					}
				}
			}
			for j, name := range []string{"ranked", "previewFirst", "equal", "equalPrefix", "proportional", "swd", "bestWithIndex"} {
				rows[j][0] = have
				rows[j][1] = int(math.Round(1000 * total[j] / float64(len(pairs))))
				got.Coverage[name] = append(got.Coverage[name], rows[j])
			}
		}
	})
	t.Logf("eligible %d, anonymous bins %d", len(pairs), len(bins))
	if !reflect.DeepEqual(got, readMedia(t)) {
		t.Fatal("MP4 coverage or frequency table changed")
	}
}
