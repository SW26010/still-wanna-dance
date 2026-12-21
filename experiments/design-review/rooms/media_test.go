//go:build swd_experiment

package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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

// Only anonymous rate bins, cumulative counts and relative block order
// leave the machine. File timestamps and visit sequences stay private.
type mediaData struct {
	Excluded [5]int
	Pairs    [][9]int
	Orders   []mediaOrder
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

// Only the order matters while all candidates are in the window. Merge
// 20 A blocks and 16 B blocks, breaking ties by registration (A first).
type mediaOrder struct {
	Need    [6]int `json:"need"`
	Linear  string `json:"linear"`
	Indexed string `json:"indexed"`
	Count   int    `json:"count"`
}

func (p mediaPair) order(indexed bool) string {
	a, b := 0, 0
	var order [36]byte
	for i := range order {
		first := p.r.a*time.Duration(a) <= p.r.b*time.Duration(b)
		if indexed {
			first = p.a[a] <= p.b[b]
		}
		if b == 16 || a < 20 && first {
			order[i] = 'A'
			a++
		} else {
			order[i] = 'B'
			b++
		}
	}
	return string(order[:])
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
	orders := map[mediaOrder]int{}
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
					orders[mediaOrder{Need: [6]int(key[2:]), Linear: pair.order(false), Indexed: pair.order(true)}]++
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
	for order, n := range orders {
		order.Count = n
		got.Orders = append(got.Orders, order)
	}
	slices.SortFunc(got.Orders, func(a, b mediaOrder) int {
		return cmp.Or(slices.Compare(a.Need[:], b.Need[:]), strings.Compare(a.Linear, b.Linear), strings.Compare(a.Indexed, b.Indexed))
	})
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

// All blocks start in the window. Replacing absolute timestamps by
// their ranks keeps every comparison, after dropping A's cached prefix.
func rankOffsets(t *testing.T, order string, have int) [32]time.Duration {
	if strings.Count(order, "A") != 20 || strings.Count(order, "B") != 16 || len(order) != 36 {
		t.Fatal("invalid order")
	}
	var offsets [32]time.Duration
	a, b := -have, 16
	for i, reader := range order {
		if reader == 'A' {
			if a >= 0 && a < 16 {
				offsets[a] = time.Duration(i) * time.Millisecond
			}
			a++
		} else {
			offsets[b] = time.Duration(i) * time.Millisecond
			b++
		}
	}
	return offsets
}

type comparison struct{ linear, indexed []int }

func (c *comparison) add(linear, indexed, count int) {
	for range count {
		c.linear = append(c.linear, linear)
		c.indexed = append(c.indexed, indexed)
	}
}

// Count both 30-second prefixes delivered before the earliest possible
// GET expiry.
func (c comparison) before30(have int) [4]int {
	row := [4]int{have}
	for i, a := range c.linear {
		b := c.indexed[i]
		switch {
		case a < 30000 && b < 30000:
			row[1]++
		case a < 30000:
			row[2]++
		case b < 30000:
			row[3]++
		}
	}
	return row
}

func (c comparison) stats(have, target int) [11]int {
	earlier, later, gained, lost := 0, 0, 0, 0
	var sum int64
	for i, a := range c.linear {
		delta := a - c.indexed[i]
		sum += int64(delta)
		if delta > 0 {
			earlier++
			if delta > 1000 {
				gained++
			}
		} else if delta < 0 {
			later++
			if delta < -1000 {
				lost++
			}
		}
	}
	n := len(c.linear)
	return [11]int{have, target, median(slices.Clone(c.linear)), median(slices.Clone(c.indexed)), earlier, n - earlier - later, later,
		int(math.Round(1000 * float64(sum) / float64(n))), gained, lost, max(slices.Max(c.linear), slices.Max(c.indexed))}
}

// Both arms use the real scheduler. The indexed arm knows the MP4
// presentation order before its first transfer, at zero acquisition cost.
func TestReaderIndexedDelivery(t *testing.T) {
	media, data := readMedia(t), readDelivery(t)
	for _, have := range []int{0, 2, 4} {
		t.Run(fmt.Sprintf("A%dMiB", have), func(t *testing.T) {
			checkIndexedDelivery(t, media, data, have)
		})
	}
}

func checkIndexedDelivery(t *testing.T, media mediaData, data deliveryData, have int) {
	inputs := data.assignments()
	j := have / 2
	want := data.IndexComparison
	if len(want.All) != 9 || len(want.Under30) != 9 || len(want.Before30) != 3 {
		t.Fatal("missing MP4 timing summary")
	}
	var all, under30 [3]comparison
	var hits, best [3]int
	changed := 0
	synctest.Test(t, func(t *testing.T) {
		for _, p := range media.Orders {
			if p.Count <= 0 || slices.Min(p.Need[:]) < 1 || slices.Max(p.Need[:]) > 16 {
				t.Fatal("invalid order frequency or block count")
			}
			linear, indexed := rankOffsets(t, p.Linear, have), rankOffsets(t, p.Indexed, have)
			for k, input := range inputs {
				a, b := delivery{ms: input}, delivery{ms: input}
				n, m := runPair(t, linear, false, &a), runPair(t, indexed, false, &b)
				if k == 0 && n != m {
					changed += p.Count
				}
				shortProfile := slices.Max(input[:]) < 30000
				for i := range 3 {
					x, y := max(0, p.Need[2*i]-have), p.Need[2*i+1]
					if k == 0 {
						if n >= x && 16-n >= y {
							hits[i] += p.Count
						}
						if m >= x && 16-m >= y {
							best[i] += p.Count
						}
					}
					u, v := a.ready.by(x, y)[2], b.ready.by(x, y)[2]
					// For 10 and 20 seconds the indexed order also hits
					// the lower bound with every required block started at once.
					floor := slices.Max(input[16 : 16+y])
					if x > 0 {
						floor = max(floor, slices.Max(input[:x]))
					}
					if u < floor || v < floor || i < 2 && v != floor {
						t.Fatal("indexed replay missed the simultaneous-start bound")
					}
					all[i].add(u, v, p.Count)
					if shortProfile {
						under30[i].add(u, v, p.Count)
					}
				}
			}
		}
	})
	t.Logf("A has %d blocks, changed splits: %d, joint targets: %v vs %v", have, changed, hits, best)
	if got := all[2].before30(have); got != want.Before30[j] {
		t.Errorf("30-second prefixes before the cutoff: %v", got)
	}
	for i := range 3 {
		if len(all[i].linear) != 184*116*2 || len(under30[i].linear) != 184*68*2 {
			t.Fatal("incomplete MP4 comparison")
		}
		if hits[i] != media.Coverage["swd"][j][i+2] || best[i] != media.Coverage["bestWithIndex"][j][i+2] {
			t.Fatal("first wave differs from original MP4 coverage")
		}
		target := 10 * (i + 1)
		if got := all[i].stats(have, target); got != want.All[3*j+i] {
			t.Errorf("MP4 comparison changed: %v", got)
		}
		if got := under30[i].stats(have, target); got != want.Under30[3*j+i] {
			t.Errorf("MP4 comparison changed for short profiles: %v", got)
		}
	}
}
