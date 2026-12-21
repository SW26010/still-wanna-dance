//go:build swd_experiment

package cacheproxy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"still-wanna-dance/internal/blocksched"
	"still-wanna-dance/internal/vrclog"
)

// Gate the real HTTP upstream by block. A wave is a set of requests observed
// before releasing any of their bodies, independent of TCP arrival order.
type rangeExperiment struct {
	*Server
	t              *testing.T
	body, url, key map[int]string
	starts         chan [2]int
	gates          map[[2]int]chan struct{}
}

func newRangeExperiment(t *testing.T, songs ...[2]int) *rangeExperiment {
	x := &rangeExperiment{t: t, body: map[int]string{}, url: map[int]string{}, key: map[int]string{},
		starts: make(chan [2]int, 128), gates: map[[2]int]chan struct{}{}}
	ids := map[string]int{}
	for i, spec := range songs {
		id := i + 1
		var b strings.Builder
		b.Grow(spec[0] * int(rangeBlockSize))
		for block := range spec[0] {
			b.WriteString(strings.Repeat(fmt.Sprintf("%02d%02d", id, block), int(rangeBlockSize)/4))
			x.gates[[2]int{id, block}] = make(chan struct{})
		}
		x.body[id] = b.String()
		x.url[id], x.key[id] = videoURL(x.body[id]), videoKey(x.body[id])
		ids[x.key[id]] = id
	}
	var seen sync.Map
	x.Server, _ = setup(t, func(w http.ResponseWriter, r *http.Request) {
		id := ids[r.URL.Query().Get("e")]
		var lo, hi int64
		n, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &lo, &hi)
		k := [2]int{id, int(lo / rangeBlockSize)}
		if err != nil || n != 2 || lo%rangeBlockSize != 0 || hi != lo+rangeBlockSize-1 || x.gates[k] == nil {
			t.Errorf("invalid upstream range %q for song %d", r.Header.Get("Range"), id)
			w.WriteHeader(400)
			return
		}
		if _, dup := seen.LoadOrStore(k, true); dup {
			t.Errorf("second upstream request for %v", k)
		}
		x.starts <- k
		select {
		case <-x.gates[k]:
			serveFixtureContent(w, r, x.body[id])
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}, func(c *Config) {
		c.CacheUnlimited = false
		c.DownloadGrowInterval = 0 // Compare dispatch order with all 16 ordinary slots open.
		c.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		c.ResolvePlayback = func(_ context.Context, song string) (string, error) {
			id, err := strconv.Atoi(song)
			return x.url[id], err
		}
	})
	for i, spec := range songs {
		id := i + 1
		seedPrioritySong(t, x.Server, strconv.Itoa(id), x.key[id])
		if _, err := x.Store.db.Exec("UPDATE media SET byte_size=? WHERE md5=?", len(x.body[id]), x.key[id]); err != nil {
			t.Fatal(err)
		}
		if _, err := x.Store.db.Exec("UPDATE songs SET end=? WHERE id=?", spec[1], id); err != nil {
			t.Fatal(err)
		}
	}
	return x
}

func (x *rangeExperiment) wave(id, first, end int) {
	x.t.Helper()
	want := map[[2]int]bool{}
	for i := first; i < end; i++ {
		want[[2]int{id, i}] = true
	}
	for len(want) > 0 {
		k := receiveDemandEvent(x.t, x.starts)
		if !want[k] {
			x.t.Fatalf("got song/block %v, remaining wave %v", k, want)
		}
		delete(want, k)
	}
}

func (x *rangeExperiment) release(id, first, end int) {
	for i := first; i < end; i++ {
		close(x.gates[[2]int{id, i}])
	}
}

func (x *rangeExperiment) waitUntil(ready func(blocksched.Observation) bool) {
	x.t.Helper()
	wake := make(chan struct{}, 1)
	defer x.scheduler.WatchChanges(wake)()
	for !ready(x.scheduler.Observation()) {
		receiveDemandEvent(x.t, wake)
	}
}

func (x *rangeExperiment) readers(id, block, count, active int) {
	x.t.Helper()
	key := downloadTaskKey(x.key[id], int64(len(x.body[id])), int64(block))
	x.waitUntil(func(view blocksched.Observation) bool {
		task := view.Tasks[key]
		return task.Readers == count && task.Running && view.Active == active && view.Open == 16
	})
}

// All byte intervals are half-open. Verify the exact downstream bytes as well
// as each upstream request, including for overlapping and unaligned ranges.
func (x *rangeExperiment) read(id int, lo, hi int64, preview bool) func() {
	h := map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", lo, hi-1)}
	done := make(chan *responseRecorder, 1)
	go func() {
		if preview {
			target := PreviewTarget{Resource: x.key[id], Size: int64(len(x.body[id])), AdmissionSongID: strconv.Itoa(id)}
			done <- previewResponseContext(x.t.Context(), x.Server, target, h)
		} else {
			h["User-Agent"] = "NSPlayer/12"
			done <- requestContext(x.t.Context(), x.Server, "GET", x.url[id], h)
		}
	}()
	return func() {
		x.t.Helper()
		w := receiveDemandEvent(x.t, done)
		want := fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, len(x.body[id]))
		if w.Code != 206 || w.aborted || w.Header().Get("Content-Range") != want || w.Body.String() != x.body[id][lo:hi] {
			x.t.Fatalf("%s: status=%d aborted=%v bytes=%d", want, w.Code, w.aborted, w.Body.Len())
		}
	}
}

func TestSchedulingRangePrefix(t *testing.T) {
	const m = rangeBlockSize
	x := newRangeExperiment(t, [2]int{80, 240})
	done := x.read(1, 8*m, 72*m, false)
	x.wave(1, 8, 24)
	x.release(1, 8, 24)
	x.wave(1, 24, 40)
	x.readers(1, 24, 1, 16)
	x.release(1, 24, 72)
	done()
	x.wave(1, 40, 72)
	t.Log("64 MiB GET at 8 MiB: first wave [8,24), next read blocked at 24 MiB, 64 distinct upstream blocks")

	resume := x.read(1, 68*m, 76*m, false)
	x.wave(1, 72, 76)
	x.release(1, 72, 76)
	resume()
	t.Log("overlapping 8 MiB GET at 68 MiB: 4 MiB reused, only [72,76) fetched")
}

func TestSchedulingTwoReaders(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		secondsA, readyA, newA, newB int
	}{
		{"different-rates", 120, 0, 4, 12},
		{"same-rate", 40, 0, 8, 8},
		{"same-rate-ahead", 40, 4, 6, 10},
	} {
		for _, first := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/first=%d", tc.name, first), func(t *testing.T) {
				// Hold ordinary slots until both GETs wait at their first missing block.
				x := newRangeExperiment(t, [2]int{20, tc.secondsA}, [2]int{20, 40}, [2]int{16, 160})
				if err := x.UpdatePrefetchQueue([]int64{3}, false); err != nil {
					t.Fatal(err)
				}
				background := make(chan error, 1)
				go func() {
					_, err := x.PrefetchQueuePlayback(t.Context(), 3)
					background <- err
				}()
				x.wave(3, 0, 16)
				var finish [2]func()
				ready := 0
				for i, id := range []int{first, 3 - first} {
					finish[i] = x.read(id, 0, 20*rangeBlockSize, false)
					x.wave(id, 0, 1)
					block := 0
					if id == 1 {
						// Advance the real reader while the 16 background jobs stay held.
						for block < tc.readyA {
							x.release(id, block, block+1)
							block++
							x.wave(id, block, block+1)
						}
						ready = block
					}
					x.readers(id, block, 1, 17+i)
					x.waitUntil(func(view blocksched.Observation) bool { return len(view.Tasks) == 16+20*(i+1)-ready })
				}
				x.release(3, 0, 16)
				// The two first missing blocks already count against the limit.
				for range 14 {
					k := receiveDemandEvent(t, x.starts)
					if !(k[0] == 1 && k[1] > tc.readyA && k[1] < tc.readyA+tc.newA ||
						k[0] == 2 && k[1] > 0 && k[1] < tc.newB) {
						t.Fatalf("unexpected admission %v", k)
					}
				}
				x.release(1, tc.readyA, 20)
				x.release(2, 0, 20)
				for _, check := range finish {
					check()
				}
				if err := receiveDemandEvent(t, background); err != nil {
					t.Fatal(err)
				}
				t.Logf("A %d ready + %d new, B %d new. Coverage %d s / %d s",
					tc.readyA, tc.newA, tc.newB, (tc.readyA+tc.newA)*tc.secondsA/20, tc.newB*2)
			})
		}
	}
}

func TestSchedulingPreviewDuringPlayback(t *testing.T) {
	const m = rangeBlockSize
	x := newRangeExperiment(t, [2]int{20, 100}, [2]int{8, 80})
	now := time.Now()
	x.applyPlaybackTimeline(vrclog.PlayerTimeline{Role: vrclog.Owner, Anchor: vrclog.PlaybackAnchor{SongID: 1, At: now, Started: now}}, true)
	x.mu.Lock()
	bound := x.formal != nil && x.formal.key == x.key[1]
	x.mu.Unlock()
	if !bound {
		t.Fatal("formal playback not bound")
	}
	finish := x.read(1, 0, 20*m, false)
	x.wave(1, 0, 16)
	x.release(1, 0, 1)
	x.wave(1, 16, 17)
	x.readers(1, 1, 1, 16)
	a := x.read(2, 9*m/4, 14*m/4, true)
	x.wave(2, 2, 3)
	b := x.read(2, 10*m/4, 15*m/4, true)
	x.readers(2, 2, 2, 17)
	x.release(2, 2, 3)
	x.wave(2, 3, 4)
	x.readers(2, 3, 2, 17)
	x.release(2, 3, 4)
	a()
	b()
	x.read(2, 10*m/4, 14*m/4, true)()
	x.readers(1, 1, 1, 16)
	x.release(1, 1, 20)
	finish()
	x.wave(1, 17, 20)
	t.Log("16 active playback blocks: two overlapping preview reads shared the 17th slot, 3.5 MiB delivered from 2 MiB, playback completed")
}

func TestSchedulingQueuePromotion(t *testing.T) {
	for _, move := range []bool{false, true} {
		t.Run(fmt.Sprintf("promote=%t", move), func(t *testing.T) {
			x := newRangeExperiment(t, [2]int{8, 195}, [2]int{12, 195}, [2]int{12, 200})
			if err := x.UpdatePrefetchQueue([]int64{1, 2, 3}, false); err != nil {
				t.Fatal(err)
			}
			prepared := make(chan error, 3)
			prepare := func(id int64) {
				_, err := x.PrefetchQueuePlayback(t.Context(), id)
				prepared <- err
			}
			// Fix the starting state by registering C first. At +410 s its
			// first six blocks are within the default 500 s window.
			go prepare(3)
			x.wave(3, 0, 6)
			x.release(3, 0, 2)
			go prepare(1)
			x.wave(1, 0, 8)
			go prepare(2)
			x.wave(2, 0, 4)
			readC := func() func() {
				finish := x.read(3, 0, 12*rangeBlockSize, false)
				x.readers(3, 2, 1, 16)
				return finish
			}
			var finish func()
			if move {
				if err := x.UpdatePrefetchQueue([]int64{3, 1, 2}, false); err != nil {
					t.Fatal(err)
				}
				finish = readC()
			}
			x.release(1, 0, 6)
			if move {
				x.wave(3, 6, 12)
				t.Log("C moved to front and read: first 2 MiB reused, 4 requests joined, all 6 openings went to C")
			} else {
				x.wave(2, 4, 10)
				t.Log("unchanged queue: all 6 openings went to B")
				finish = readC()
				x.release(2, 4, 10)
				x.wave(3, 6, 12)
			}
			x.release(3, 2, 12)
			finish()
			// Only C can have completed. Removing it brings the end of B
			// back inside the preparation window in the promotion arm.
			if err := receiveDemandEvent(t, prepared); err != nil {
				t.Fatal(err)
			}
			if err := x.UpdatePrefetchQueue([]int64{1, 2}, false); err != nil {
				t.Fatal(err)
			}
			x.release(1, 6, 8)
			x.release(2, 0, 4)
			nextB := 10
			if move {
				nextB = 4
			}
			x.wave(2, nextB, 12)
			x.release(2, nextB, 12)
			for range 2 {
				if err := receiveDemandEvent(t, prepared); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
