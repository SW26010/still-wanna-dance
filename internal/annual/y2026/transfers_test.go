package annual2026

import (
	"database/sql"
	"testing"
	"time"
)

func TestInvitationCutoff(t *testing.T) {
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	for _, third := range []time.Time{end.Add(-time.Millisecond), end} {
		history := historyForTest(t, func(db *sql.DB) {
			for i := range 3 {
				execute(t, db, `INSERT INTO request_events
					(requested_at,method,range_header,outcome,transferred_bytes,elapsed_ms,status)
					VALUES(?,'GET','','completed',100,10,200)`, third.Add(-time.Duration(i)*time.Minute).UnixMilli())
			}
		})
		if CanInvite(t.Context(), history, "", third.Add(-time.Millisecond)) {
			t.Fatal("invited before the third transfer")
		}
		if CanInvite(t.Context(), history, "", end.Add(time.Hour)) != third.Before(end) {
			t.Fatalf("wrong invitation after New Year for third transfer at %v", third)
		}
	}
}

func TestPosterSongsKeepDistinctKnownTransfers(t *testing.T) {
	now := time.Date(2026, 11, 2, 20, 0, 0, 0, time.Local)
	history := historyForTest(t, func(db *sql.DB) {
		execute(t, db, "INSERT INTO songs(id,name) VALUES(9100001,'A'),(9100002,'B'),(9100003,'C'),(9100004,'D'),(9100005,' ')")
		for _, id := range []int{9100005, 9100002, 9100002, 9100003, 9100001, 9100004} {
			execute(t, db, `INSERT INTO request_events
				(requested_at,method,range_header,outcome,transferred_bytes,elapsed_ms,status,song_id)
				VALUES(?,'GET','','completed',100,10,206,?)`, now.UnixMilli(), id)
		}
	})
	report, err := Build(t.Context(), history, "", now)
	if err != nil {
		t.Fatal(err)
	}
	songs := report.SWD.PosterSongs
	if len(songs) != 3 || songs[0].ID != "9100002" || songs[1].Title != "C" || songs[2].ID != "9100001" || report.SWD.Count != 6 {
		t.Fatalf("unexpected poster songs: %+v", songs)
	}
}

func TestResponseAndTransferCounts(t *testing.T) {
	const key = "00000000000000000000000000000001"
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := from.AddDate(1, 0, 0)
	history := historyForTest(t, func(db *sql.DB) {
		execute(t, db, "INSERT INTO media(md5,byte_size) VALUES(?,100)", key)
		execute(t, db, "INSERT INTO songs(id,name) VALUES(9100001,'A')")
		insert := func(at time.Time, header, method, outcome string, status, size int, ns, blocking, download, cache, file any) {
			execute(t, db, `INSERT INTO request_events
(resource_md5,requested_at,method,range_header,outcome,transferred_bytes,elapsed_ms,status,song_id,response_bytes,first_body_ns,first_body_blocking,download_bytes,cache_bytes,local_bytes)
VALUES(?,?,?,?,?,?,1,?,9100001,?,?,?,?,?,?)`,
				key, at.UnixMilli(), method, header, outcome, size, status, size, ns, blocking, download, cache, file)
		}
		insert(from.Add(-time.Millisecond), "", "GET", "completed", 200, 100, 1, 0, 0, 0, 100)
		insert(from, "", "GET", "completed", 200, 100, 10000000, 0, 0, 100, 0)
		insert(from, "bytes=0-99", "GET", "completed", 206, 100, 100000000, 0, 0, 0, 100)
		insert(from, "bytes=0-", "GET", "completed", 206, 100, 1000000000, 1, 100, 0, 0)
		insert(from, "bytes=50-", "GET", "interrupted", 206, 25, 1000000001, 0, 0, 50, 0)
		insert(from, "", "GET", "completed", 200, 100, nil, nil, nil, nil, nil)
		insert(from, "", "GET", "completed", 200, 0, 1, 0, 1, 0, 0)
		insert(from, "", "GET", "failed", 500, 100, 1, 0, 0, 0, 100)
		insert(from, "", "HEAD", "completed", 200, 100, 1, 0, 0, 0, 100)
		insert(end.Add(-time.Millisecond), "bytes=0-", "GET", "completed", 206, 100, 1, 0, 0, 100, 0)
		insert(end, "", "GET", "completed", 200, 100, 1, 0, 0, 0, 100)
	})
	early, err := Build(t.Context(), history, "", from)
	if err != nil || early.SWD == nil || early.SWD.Count != 5 {
		t.Fatalf("opening instant: %+v %v", early, err)
	}
	result, err := Build(t.Context(), history, "", end)
	if err != nil {
		t.Fatal(err)
	}
	s := result.SWD
	if s == nil || s.Count != 6 || s.Days != 2 || s.Bytes != 525 || s.FirstBytes != 425 || s.FirstID != 9100001 || s.LastID != 9100001 || s.FirstTitle != "A" || s.LastTitle != "A" || s.FirstPlay != nil || s.Example != nil {
		t.Fatalf("unexpected request summary: %+v", s)
	}
	if s.Timed != 5 || s.Responses != [4]int{2, 1, 1, 1} || s.Median != 100 {
		t.Errorf("unexpected distribution: %+v", s)
	}
	if s.Tagged != 5 || s.ReadyCount != 4 || s.ReadyBytes != 325 || !s.File || !s.Cache || s.Whole.Total != 4 || s.Whole.Count != 3 || s.Whole.Files != 1 || len(s.Whole.Days) != 2 || s.Whole.Days[0].Count != 2 || s.Whole.Days[1].Count != 1 {
		t.Errorf("source coverage: %+v", s)
	}
}

func TestWholeTransferRequiresCompleteEvidence(t *testing.T) {
	val := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	base := transfer{outcome: "completed", size: 100, bytes: 100, response: 100, latency: val(1), blocking: val(0), download: val(0), cache: val(100), local: val(0)}
	for name, change := range map[string]func(*transfer){
		"range":          func(r *transfer) { r.header = "bytes=1-" },
		"unknown size":   func(r *transfer) { r.size = 0 },
		"interrupted":    func(r *transfer) { r.outcome = "canceled" },
		"response":       func(r *transfer) { r.response = 101 },
		"bytes":          func(r *transfer) { r.bytes = 99 },
		"missing timing": func(r *transfer) { r.blocking = sql.NullInt64{} },
		"waited":         func(r *transfer) { r.blocking = val(1) },
		"source sum":     func(r *transfer) { r.cache = val(110) },
		"mixed":          func(r *transfer) { r.cache = val(90); r.local = val(10) },
		"not recorded":   func(r *transfer) { r.local = sql.NullInt64{} },
	} {
		r := base
		change(&r)
		var totals Transfers
		totals.recordSource(r, "2026-01-01", r.source())
		if totals.Whole.Count != 0 {
			t.Errorf("counted %s as a full transfer", name)
		}
	}
}

func TestFirstPlayRequiresOneMatchingPredecessor(t *testing.T) {
	r := transfer{id: 1, at: 5000}
	songs := map[int64]Song{1: {Title: "One"}, 2: {Title: "Two"}}
	if got := r.preceding([]play{{1, 1000}, {2, 5001}}, songs); got == nil || got.Title != "One" {
		t.Fatal("lost a matched play")
	}
	for _, events := range [][]play{{{1, 999}}, {{2, 4999}}, {{1, 5001}}, {{1, 4999}, {2, 5000}}, {{2, 4999}, {1, 5000}}} {
		if r.preceding(events, songs) != nil {
			t.Errorf("claimed a match for %v", events)
		}
	}
}
