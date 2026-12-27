package cacheproxy

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func TestHTTPRangeDoesNotAnchorQueue(t *testing.T) {
	body := bytes.Repeat([]byte("x"), int(2*rangeBlockSize))
	s, _ := setup(t, func(w http.ResponseWriter, r *http.Request) { serveFixtureContent(w, r, string(body)) })
	r, _ := http.NewRequest("GET", videoURL(string(body)), nil)
	v, _ := s.parseResolved(r)
	if _, err := s.Store.usage.db.Exec("INSERT INTO media(md5,byte_size) VALUES (?,?)", v.key, v.size); err != nil {
		t.Fatal(err)
	}
	s.wg.Wait()
	if _, err := s.Store.usage.db.Exec("INSERT INTO songs(id,end) VALUES (1,120)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.usage.db.Exec("INSERT INTO song_media(song_id,md5) VALUES (1,?)", v.key); err != nil {
		t.Fatal(err)
	}
	s.UpdatePrefetchQueue([]int64{2}, false)
	s.mu.Lock()
	base := s.queueStart
	s.mu.Unlock()
	w := request(s, "GET", videoURL(string(body)), map[string]string{"Range": "bytes=1048576-1048583"})
	if w.Code != http.StatusPartialContent || w.Body.String() != "xxxxxxxx" {
		t.Fatal(w.Code, w.Body.String())
	}
	s.mu.Lock()
	start := s.prefetchSources["2"].startAt
	s.mu.Unlock()
	if start != base {
		t.Fatal("GET changed the idle queue base", base, start)
	}
}

func TestHTTPDateRangeUsesActualPlaybackOffset(t *testing.T) {
	body := bytes.Repeat([]byte("x"), int(2*rangeBlockSize))
	s, cfg := setup(t, func(w http.ResponseWriter, r *http.Request) { serveFixtureContent(w, r, string(body)) })
	target := videoURL(string(body))
	r, _ := http.NewRequest("GET", target, nil)
	v, _ := s.parseResolved(r)
	if w := request(s, "GET", target, nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// Body delivery finishes independently of background publication/indexing.
	s.wg.Wait()
	if _, err := s.Store.usage.db.Exec("INSERT INTO songs(id,end) VALUES (1,120)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.usage.db.Exec("INSERT INTO song_media(song_id,md5) VALUES (1,?)", v.key); err != nil {
		t.Fatal(err)
	}
	date := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(cfg.videoFile(v.key), date, date); err != nil {
		t.Fatal(err)
	}
	for _, valid := range []bool{true, false} {
		validator, remaining, status := date, time.Minute, 206
		if !valid {
			validator = validator.Add(-time.Second)
			remaining = 2 * time.Minute
			status = 200
		}
		r.Header.Set("Range", "bytes=1048576-1048583")
		r.Header.Set("If-Range", validator.Format(http.TimeFormat))
		at := time.Now()
		ctx, err := s.playbackContext(r, v, at)
		if err != nil {
			t.Fatal(err)
		}
		clock, _ := ctx.Value(playbackClockKey{}).(*playbackClock)
		if clock == nil || clock.end() != at.Add(remaining) {
			t.Fatal("incorrect playback clock for date validator", valid, clock)
		}
		w := request(s, "GET", target, map[string]string{"Range": r.Header.Get("Range"), "If-Range": r.Header.Get("If-Range")})
		if w.Code != status {
			t.Fatal(valid, w.Code)
		}
	}
}

func TestPlaybackRangePosition(t *testing.T) {
	v := video{key: "checksum", size: 1000}
	for _, tc := range []struct {
		header, validator string
		start, end        int64
		valid             bool
	}{
		{"", "", 0, 1000, true}, {"bytes=250-", "", 250, 1000, true}, {"bytes=250-700", "", 250, 701, true},
		{"bytes=-100", "", 900, 1000, true}, {"bytes=-2000", "", 0, 1000, true}, {"bytes=1000-", "", 0, 0, false},
		{"bytes=-0", "", 0, 0, false}, {"bytes=50-10", "", 0, 0, false}, {"bytes=1-2,4-5", "", 0, 0, false},
		{"bytes=250-", `"checksum"`, 250, 1000, true}, {"bytes=250-", `"other"`, 0, 1000, true},
		{"bytes=250-9223372036854775807", "", 250, 1000, true}, {"bytes=999-999", "", 999, 1000, true},
	} {
		r, _ := http.NewRequest("GET", "http://example.test", nil)
		r.Header.Set("Range", tc.header)
		r.Header.Set("If-Range", tc.validator)
		span, valid := playbackRange(r, v)
		if span != (byteInterval{tc.start, tc.end}) || valid != tc.valid {
			t.Fatal(tc, span, valid)
		}
	}
	r, _ := http.NewRequest("HEAD", "http://example.test", nil)
	if _, valid := playbackRange(r, v); valid {
		t.Fatal("HEAD became a playback observation")
	}
}

func TestPlaybackDeadlinesStayAtRequestArrival(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := testSession(t)
		at := time.Now()
		clock := &playbackClock{at: at, offset: 8 * rangeBlockSize, limit: 20 * rangeBlockSize, media: mediaTiming{20 * rangeBlockSize, 200 * time.Second}}
		ctx := context.WithValue(context.Background(), playbackClockKey{}, clock)
		demand, release := addTestDemand(t, s, ctx, w.v, true)
		defer release()
		demand.flight = w.f
		time.Sleep(10 * time.Second) // Resolution/download delays do not move the clock.
		check := func(block int64, want time.Time) {
			t.Helper()
			plan, _, _ := w.plan(time.Now())
			if !plan[block].need.ActiveAt(time.Now()) {
				t.Fatal("missing block", block)
			}
			if p := plan[block]; p.need.ReadyBy != want {
				t.Fatal(block, p.need, want)
			}
		}
		plan, _, _ := w.plan(time.Now())
		if plan[0].need.ActiveAt(time.Now()) {
			t.Fatal("GET created a deadline before its range")
		}
		check(8, at)
		check(12, at.Add(40*time.Second))
		w.f.ranges.done[8] = true // This GET can continue when its first deadline arrives.
		time.Sleep(20 * time.Second)
		check(13, at.Add(50*time.Second))
		if clock.end() != at.Add(120*time.Second) {
			t.Fatal("incorrect remaining playback time", clock.end())
		}
	})
}

func TestPlaybackContextUsesArrivalAndIgnoresInvalidRanges(t *testing.T) {
	s, _ := setup(t, nil)
	v := video{key: "0123456789abcdef0123456789abcdef", size: 60_000_000}
	r, _ := http.NewRequest("GET", "http://example.test", nil)
	r.Header.Set("Range", "bytes=15000000-16000000")
	at := time.Now().Add(-15 * time.Second)
	ctx, err := s.playbackContext(r, v, at)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := ctx.Value(playbackClockKey{}).(*playbackClock)
	if p == nil || p.at != at || p.offset != 15_000_000 || p.limit != 16_000_001 || p.end() != at.Add(180*time.Second) {
		t.Fatal(p)
	}
	r.Header.Set("Range", "bytes=60000000-")
	ctx, err = s.playbackContext(r, v, at)
	if err != nil {
		t.Fatal(err)
	}
	d, release := addTestDemand(t, s, ctx, v, true)
	defer release()
	if d.clock != nil {
		t.Fatal("invalid HTTP range gained an implicit clock")
	}
}
