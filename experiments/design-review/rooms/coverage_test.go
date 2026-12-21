//go:build swd_experiment

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	_ "modernc.org/sqlite"
	"still-wanna-dance/internal/blocksched"
)

// Each coefficient is the media duration represented by one complete MiB.
type rates struct{ a, b time.Duration }

func deciseconds(d time.Duration) int {
	return int(d.Round(100*time.Millisecond) / (100 * time.Millisecond))
}

// Split by consumption speed, nearest integer, ties go to A.
func proportional(r rates) int {
	den := r.a + r.b
	return min(15, max(1, int((16*r.b+den/2)/den)))
}

type coverageData struct {
	Matched, Eligible int
	Pairs             [][3]int
	Rounded, Original [][7]int
}

func readCoverage(t *testing.T) coverageData {
	t.Helper()
	var data coverageData
	b, err := os.ReadFile("../../../docs/evidence/design-review-20261220/reader-coverage.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func (r rates) offsets(lead time.Duration) [32]time.Duration {
	var offsets [32]time.Duration
	for j := range 16 {
		offsets[j] = lead + r.a*time.Duration(j)
		offsets[16+j] = r.b * time.Duration(j)
	}
	return offsets
}

func admitted(t *testing.T, r rates, lead time.Duration, reverse bool) int {
	return runPair(t, r.offsets(lead), reverse, nil)
}

// Fill the ordinary slots before either GET registers. The two waiting
// readers secure their first missing blocks. Release the background jobs
// together and count the contiguous prefixes admitted by the real scheduler.
func runPair(t *testing.T, offsets [32]time.Duration, reverse bool, replay *delivery) int {
	t.Helper()
	s := blocksched.New(blocksched.Config{SoftLimit: 16})
	defer s.Close()
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	reads := s.NewReadRequests(key, nil)
	defer reads.Close()
	now := time.Now()
	starts := make(chan int, 48)
	schedule := func(id int, offset time.Duration, gate <-chan struct{}) {
		run := func(ctx context.Context, p *blocksched.Progress) blocksched.Result {
			starts <- id
			select {
			case <-gate:
				p.Ready()
				return blocksched.Result{}
			case <-ctx.Done():
				return blocksched.Result{Err: ctx.Err()}
			}
		}
		// Isolate ordering. Keep demands alive through the last transfer,
		// without the GET layer's per-block ReadyBy + 30 s expiration.
		_, _, err := s.Schedule(key(int64(id)), 1<<20, run, blocksched.Need{ReadyBy: now.Add(offset), LeaseUntil: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}
	background := make(chan struct{})
	for i := range 16 {
		schedule(32+i, 0, background)
	}
	synctest.Wait()
	if len(starts) != 16 {
		t.Fatal("incomplete initial load")
	}
	for range 16 {
		<-starts
	}
	order := [2]int{0, 1}
	if reverse {
		order = [2]int{1, 0}
	}
	var stop [2]func()
	for _, reader := range order {
		for j := range 16 {
			id := 16*reader + j
			var gate chan struct{}
			if replay != nil {
				gate = make(chan struct{})
				replay.gates[id] = gate
			}
			schedule(id, offsets[id], gate)
		}
		stop[reader] = reads.Wait(t.Context(), int64(16*reader))
	}
	synctest.Wait()
	if len(starts) != 2 {
		t.Fatal("expected two blocking reads")
	}
	close(background)
	synctest.Wait()
	if len(starts) != 16 {
		t.Fatalf("got %d admissions, want 16", len(starts))
	}
	var seen [32]bool
	n := 0
	for range 16 {
		id := <-starts
		if seen[id] {
			t.Fatal("duplicate admission")
		}
		seen[id] = true
		if id < 16 {
			n++
		}
	}
	for i := range 16 {
		if seen[i] != (i < n) || seen[i+16] != (i < 16-n) {
			t.Fatal("non-contiguous prefix")
		}
	}
	if replay != nil {
		replay.drain(t, reads, stop, seen, starts)
	}
	return n
}

func checkCoverage(t *testing.T, pairs []rates, expected [][7]int) {
	t.Helper()
	if len(pairs) == 0 || len(expected) != 4 {
		t.Fatal("incomplete replay inputs")
	}
	synctest.Test(t, func(t *testing.T) {
		for i, seconds := range []int{0, 4, 8, 16} {
			lead := time.Duration(seconds) * time.Second
			var equal, byRate, timed time.Duration
			var winsRate, winsEqual, same int
			for _, r := range pairs {
				// Maximize the time covered on both sides. Reserve at least one
				// new block per reader, as in the two missing-read admissions.
				coverage := func(a int) time.Duration { return min(lead+time.Duration(a)*r.a, time.Duration(16-a)*r.b) }
				best := time.Duration(0)
				for a := 1; a < 16; a++ {
					best = max(best, coverage(a))
				}
				x, y := admitted(t, r, lead, false), admitted(t, r, lead, true)
				if coverage(x) != best || coverage(y) != best {
					t.Fatalf("suboptimal allocation at %d s", seconds)
				}
				if x == y {
					same++
				}
				k := proportional(r)
				equal += coverage(8)
				byRate += coverage(k)
				timed += coverage(x)
				if best > coverage(k) {
					winsRate++
				}
				if best > coverage(8) {
					winsEqual++
				}
			}
			ms := func(total time.Duration) int {
				return int(math.Round(float64(total) / float64(len(pairs)) / float64(time.Millisecond)))
			}
			got := [7]int{seconds, ms(equal), ms(byRate), ms(timed), winsRate, winsEqual, same}
			t.Logf("%d pairs, lead %d s, mean coverage (ms) equal %d, proportional %d, scheduled %d, better than proportional %d", len(pairs), seconds, got[1], got[2], got[3], winsRate)
			if got != expected[i] {
				t.Errorf("got %v, want %v", got, expected[i])
			}
		}
	})
}

func TestReaderCoverage(t *testing.T) {
	data := readCoverage(t)
	var pairs []rates
	for _, bin := range data.Pairs {
		if bin[0] <= 0 || bin[1] <= 0 || bin[2] <= 0 {
			t.Fatal("invalid rate bin")
		}
		for range bin[2] {
			pairs = append(pairs, rates{time.Duration(bin[0]) * time.Second / 10, time.Duration(bin[1]) * time.Second / 10})
		}
	}
	if len(pairs) != data.Eligible {
		t.Fatal("public frequency counts do not add up")
	}
	checkCoverage(t, pairs, data.Rounded)
}

// Check the unrounded measurements and the published bins from local files.
// Never log catalog IDs, exact coefficients or visit order.
func TestReaderCoverageSource(t *testing.T) {
	logs, library := os.Getenv("SWD_COVERAGE_LOGS"), os.Getenv("SWD_COVERAGE_LIBRARY")
	if logs == "" && library == "" {
		t.Skip("requires private VRC logs and song catalog")
	}
	if logs == "" || library == "" {
		t.Fatal("supply both SWD_COVERAGE_LOGS and SWD_COVERAGE_LIBRARY")
	}
	data := readCoverage(t)
	catalog := readCatalog(t, library)
	visits, _ := readVisits(logs)
	public, _ := publicVisits(visits)
	matched := 0
	var pairs []rates
	bins := map[[2]int]int{}
	for _, v := range public {
		for _, a := range v.plays {
			for _, b := range a.previews {
				matched++
				r := rates{catalog[a.id].perMiB, catalog[b.id].perMiB}
				if r.a == 0 || r.b == 0 {
					continue
				}
				pairs = append(pairs, r)
				bins[[2]int{deciseconds(r.a), deciseconds(r.b)}]++
			}
		}
	}
	var hist [][3]int
	for k, n := range bins {
		hist = append(hist, [3]int{k[0], k[1], n})
	}
	slices.SortFunc(hist, func(a, b [3]int) int { return slices.Compare(a[:], b[:]) })
	if matched != data.Matched || len(pairs) != data.Eligible || !slices.Equal(hist, data.Pairs) {
		t.Fatal("local pairs differ from the public histogram")
	}
	checkCoverage(t, pairs, data.Original)
}

type catalogEntry struct {
	key    string
	size   int64
	perMiB time.Duration
}

func readCatalog(t *testing.T, path string) map[int64]catalogEntry {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal("invalid catalog path")
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal("cannot open local catalog")
	}
	defer db.Close()
	rows, err := db.Query("SELECT s.id,s.end,m.byte_size,m.md5 FROM songs s JOIN song_media sm ON s.id=sm.song_id JOIN media m ON m.md5=sm.md5 WHERE s.end>0 AND m.byte_size>=16*1048576")
	if err != nil {
		t.Fatal("cannot read local catalog")
	}
	defer rows.Close()
	catalog := map[int64]catalogEntry{}
	for rows.Next() {
		var id int64
		var entry catalogEntry
		var end float64
		if rows.Scan(&id, &end, &entry.size, &entry.key) != nil {
			t.Fatal("invalid catalog row")
		}
		entry.perMiB = time.Duration(math.Round(end * float64(time.Second) * (1 << 20) / float64(entry.size)))
		if prev, exists := catalog[id]; exists && prev != entry {
			t.Fatal("ambiguous media in catalog")
		}
		catalog[id] = entry
	}
	if rows.Err() != nil {
		t.Fatal("incomplete catalog")
	}
	return catalog
}
