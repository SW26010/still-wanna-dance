package annual2026

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/cacheproxy"
)

func TestThrough(t *testing.T) {
	zone := time.FixedZone("local", 8*3600)
	end := time.Date(2026, 12, 31, 23, 59, 59, 999999999, zone)
	for _, now := range []time.Time{end.AddDate(0, -2, 0), end.Add(-time.Second), end, end.Add(time.Nanosecond), end.AddDate(0, 1, 0)} {
		want := now
		if now.Year() > 2026 {
			want = end
		}
		if got := Through(now); got != want {
			t.Errorf("through(%s) = %s, want %s", now, got, want)
		}
	}
}

func TestLetterEligibility(t *testing.T) {
	for _, tc := range []struct {
		requests, plays int
		want            bool
	}{
		{0, 0, false}, {1, 0, false}, {0, 1, false}, {2, 2, false},
		{3, 0, true}, {0, 3, true}, {3, 2, true}, {1, 10, true},
	} {
		r := Report{VRCXAvailable: true}
		if tc.requests > 0 {
			r.SWD = &Transfers{}
			r.SWD.Count = tc.requests
		}
		if tc.plays > 0 {
			r.Music = &Music{}
			r.Music.Count = tc.plays
		}
		if r.AllowsLetter() != tc.want {
			t.Errorf("requests=%d plays=%d want eligibility %v", tc.requests, tc.plays, tc.want)
		}
	}
}

func TestLetter(t *testing.T) {
	paragraphs, err := Letter()
	if err != nil {
		t.Fatal(err)
	}
	if len(paragraphs) != 8 || strings.Count(paragraphs[len(paragraphs)-1], "\n") != 1 {
		t.Fatal("unexpected letter layout")
	}
	// Check the approved text without exposing it in test fixtures or diagnostics.
	sum := sha256.Sum256([]byte(strings.Join(paragraphs, "\n\n")))
	if fmt.Sprintf("%x", sum) != "4f1c2a911a8cdaaa5103b5a45efa4b48c7c8318ed620aec41bafa8ccbbfd9809" {
		t.Fatal("letter content changed")
	}
}

func execute(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}
func database(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
func historyForTest(t *testing.T, seed func(*sql.DB)) *cacheproxy.RequestHistory {
	t.Helper()
	path := filepath.Join(t.TempDir(), "storage.sqlite")
	store, err := cacheproxy.CreateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	db := database(t, path)
	seed(db)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	history := cacheproxy.NewRequestHistory(path)
	t.Cleanup(history.Close)
	return history
}

func TestBuildPlayHistory(t *testing.T) {
	zone := time.FixedZone("local", 8*3600)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, zone)
	now := start.AddDate(1, 0, 0)
	path := filepath.Join(t.TempDir(), "VRCX.sqlite3")
	db := database(t, path)
	execute(t, db, "CREATE TABLE gamelog_video_play(created_at TEXT,video_url TEXT)")
	add := func(id int, at time.Time) {
		execute(t, db, "INSERT INTO gamelog_video_play VALUES(?,?)", at.UTC().Format(time.RFC3339Nano), fmt.Sprintf("https://api.udon.dance/Api/Songs/play?id=%d", id))
	}
	// The first anchor predates the report. Midnight and skipped observations
	// must not reset the 30 second window.
	add(9000001, start.Add(-10*time.Second))
	add(9000001, start.Add(15*time.Second))
	add(9000001, start.Add(20*time.Second))
	add(9000002, start.Add(35*time.Second))
	add(9000001, start.Add(50*time.Second))
	add(9000002, start.Add(2*time.Minute))
	add(9000002, start.Add(3*time.Minute))
	add(9000001, start.AddDate(0, 0, 1))
	for i := range 5 {
		add(9000003+i%2, start.Add(21*time.Hour+time.Duration(i)*time.Minute))
	}
	add(9000004, start.AddDate(1, 0, 0).Add(-time.Millisecond))
	add(9000001, start.AddDate(1, 0, 0))
	add(9000002, start.AddDate(1, 0, 0).Add(time.Second))
	execute(t, db, "INSERT INTO gamelog_video_play VALUES('bad','unrelated')")
	history := historyForTest(t, func(db *sql.DB) {
		execute(t, db, `INSERT INTO songs (id,name,artist,dancer) VALUES
   (9000001,'First','Artist','One'),(9000002,'Second','Artist','Two'),
   (9000003,'Permission To Dance','BTS','Group A'),(9000004,'Permission To Dance (Class Ver)','BTS','Group B')`)
		execute(t, db, `UPDATE songs SET tag=CASE id
			WHEN 9000001 THEN '["newbie","warm-up"]'
			WHEN 9000002 THEN '["not-warm-up"]'
			WHEN 9000003 THEN '["warm-up"]' END`)
	})
	base, err := Build(t.Context(), history, "", now)
	if err != nil || base.SWD != nil || base.Music != nil || base.VRCXAvailable || base.HistoryUnavailable {
		t.Fatalf("empty report: %+v, %v", base, err)
	}
	result, err := Build(t.Context(), history, path, now)
	if err != nil {
		t.Fatal(err)
	}
	m := result.Music
	if !result.VRCXAvailable || result.SWD != nil || m == nil || m.Count != 12 || m.Songs != 4 || m.Days != 3 || m.First != "2026-01-01 00:00:20" || m.Last != "2026-12-31 23:59:59" {
		t.Fatalf("bad date bounds or deduplication: %+v", m)
	}
	if len(m.Rank) != 2 || m.Rank[0].Title != "First" || m.Rank[0].Count != 3 || m.Rank[0].Days != 2 || m.Rank[1].Count != 3 {
		t.Errorf("rank: %+v", m.Rank)
	}
	if w := m.WarmUp; w == nil || w.Count != 3 || w.Days != 2 || w.FirstDays != 2 || len(w.Rank) != 1 || w.Rank[0].Title != "First" || w.Rank[0].Count != 3 {
		t.Errorf("warm-up: %+v", w)
	}
	if m.Coda == nil || m.Coda.Count != 6 || m.Coda.Days != 2 || m.Coda.AfterNine != 6 || len(m.Coda.Editions) != 2 {
		t.Errorf("coda: %+v", m.Coda)
	}
	if m.Repeat == nil || m.Repeat.Title != "Second" || len(m.Repeat.Times) != 3 || m.Repeat.Times[0] != "00:00:35" || m.Repeat.Ties != 1 {
		t.Errorf("repeat: %+v", m.Repeat)
	}
	if m.Hours[0] != (Bin{Count: 6, Days: 2}) || m.Moment == nil || m.Moment.At != "2026-01-01 00:03:00" || m.Moment.Distinct != 2 || m.Moment.Count != 5 || m.Moment.DayCount != 10 {
		t.Errorf("hour or moment: %+v, %+v", m.Hours[0], m.Moment)
	}
	if len(m.Months) != 2 || m.Months[0].Highlight == nil || m.Months[0].Highlight.Title != "First" || m.Months[1].Highlight != nil || m.Streak.Days != 2 || m.Daily != nil {
		t.Errorf("calendar: %+v", m.Timeline)
	}
	early, err := Build(t.Context(), history, path, start.AddDate(0, 1, 0))
	if err != nil || early.Through != "2026-02-01 00:00:00" || early.Music == nil || early.Music.Count != 11 || len(early.Music.Months) != 1 {
		t.Fatalf("midyear: %+v %v", early, err)
	}
	result, err = Build(t.Context(), nil, path, now)
	if err != nil || !result.HistoryUnavailable || result.Music.Count != 12 || len(result.Music.Rank) != 0 || result.Music.Moment != nil || result.Music.Repeat != nil {
		t.Errorf("no catalog: %+v %v", result, err)
	}
}

func TestPosterPlayTimeAndCounts(t *testing.T) {
	now := time.Date(2026, 10, 1, 15, 0, 0, 0, time.UTC)
	history := historyForTest(t, func(db *sql.DB) {
		execute(t, db, `INSERT INTO songs(id,name,start,end) VALUES
			(9000001,'A',10,190),(9000002,'B',0,120),(9000003,'C',0,0)`)
	})
	path := filepath.Join(t.TempDir(), "VRCX.sqlite3")
	db := database(t, path)
	execute(t, db, "CREATE TABLE gamelog_video_play(created_at TEXT,video_url TEXT)")
	for _, item := range []struct{ ago, id int }{{600, 1}, {598, 1}, {300, 2}, {240, 3}, {20, 1}} {
		execute(t, db, "INSERT INTO gamelog_video_play VALUES(?,?)",
			now.Add(-time.Duration(item.ago)*time.Second).Format(time.RFC3339),
			fmt.Sprintf("https://api.udon.dance/Api/Songs/play?id=%d", 9000000+item.id))
	}
	report, err := Build(t.Context(), history, path, now)
	if err != nil {
		t.Fatal(err)
	}
	// One full track, one skip, one unknown duration and an in-progress play.
	m := report.Music
	if m == nil || m.PlaySeconds != 180+60+20 || m.PlayCounts[9000001] != 2 || m.PlayCounts[9000003] != 1 {
		t.Fatalf("unexpected poster stats: %+v", m)
	}
}

func TestWarmUpRanking(t *testing.T) {
	start := time.Date(2026, 1, 1, 23, 57, 0, 0, time.FixedZone("local", 8*3600))
	p := reportPeriod(start)
	catalog := map[int64]Song{}
	for _, id := range []int64{1, 2, 3, 4} {
		catalog[id] = Song{Title: fmt.Sprint(id), warmUp: true}
	}
	var plays []play
	for i, id := range []int64{99, 2, 2, 1, 3, 4, 2, 1, 1} {
		plays = append(plays, play{id, start.Add(time.Duration(i) * time.Minute).UnixMilli()})
	}
	if m, _ := summarizeMusic(p, plays[:2], catalog); m.WarmUp != nil {
		t.Fatal("single warm-up should not get a chapter")
	}
	m, _ := summarizeMusic(p, plays, catalog)
	w := m.WarmUp
	if w == nil || w.Count != 8 || w.Days != 2 || w.FirstDays != 1 || len(w.Rank) != 3 ||
		w.Rank[0].Title != "2" || w.Rank[1].Title != "1" || w.Rank[2].Title != "3" {
		t.Fatalf("unexpected warm-up ranking: %+v", w)
	}
}

func TestBuildRanksOnlyKnownNonClosingSongs(t *testing.T) {
	history := historyForTest(t, func(db *sql.DB) {
		execute(t, db, `INSERT INTO songs (id,name,artist,major,groupName) VALUES
			(9000001,'Known','Artist',' Major in Fitness Dance ',' Mylee Dance '),
			(9000002,'Permission To Dance','BTS','Major in K-POP','Other K-POP')`)
	})
	path := filepath.Join(t.TempDir(), "VRCX.sqlite3")
	db := database(t, path)
	execute(t, db, "CREATE TABLE gamelog_video_play(created_at TEXT,video_url TEXT)")
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	add := func(id, count int) {
		t.Helper()
		for range count {
			execute(t, db, "INSERT INTO gamelog_video_play VALUES(?,?)", at.Format(time.RFC3339), fmt.Sprintf("https://api.udon.dance/Api/Songs/play?id=%d", id))
			at = at.Add(time.Minute)
		}
	}
	add(9000003, 5) // Missing, more plays than the known song.
	add(9000004, 4) // Missing, tied with the known song.
	add(9000002, 6)
	add(9000001, 4)
	report, err := Build(t.Context(), history, path, at)
	if err != nil {
		t.Fatal(err)
	}
	m := report.Music
	if m == nil || m.Count != 19 || m.Songs != 4 || m.Coda == nil || m.Coda.Count != 6 {
		t.Fatalf("missing plays or closing song: %+v", m)
	}
	if len(m.Rank) != 1 || m.Rank[0].Title != "Known" || len(m.Months) != 1 || m.Months[0].Highlight == nil || m.Months[0].Highlight.Title != "Known" {
		t.Fatalf("unexpected annual or monthly ranking: %+v, %+v", m.Rank, m.Months)
	}
	if m.Repeat == nil || m.Repeat.Title != "Known" || len(m.Repeat.Times) != 4 || m.Repeat.Ties != 1 {
		t.Fatalf("expected the known song alone with four plays, got %+v", m.Repeat)
	}
	if len(m.Series) != 1 || m.Series[0].Major != "Major in Fitness Dance" || m.Series[0].Group != "Mylee Dance" || m.Series[0].Count != 4 {
		t.Fatalf("unexpected series: %+v", m.Series)
	}
}

func TestSeriesBeyondTopFive(t *testing.T) {
	p := period{from: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	catalog := map[int64]Song{}
	var plays []play
	add := func(major, group string, count int) {
		id := int64(len(catalog) + 1)
		catalog[id] = Song{ID: fmt.Sprint(id), Title: "Same title", major: major, Group: group}
		for range count {
			plays = append(plays, play{id, p.from.Add(time.Duration(len(plays)) * time.Minute).UnixMilli()})
		}
	}
	for _, major := range []string{"B", "A", "C", "D", "E"} {
		add(major, "", 6)
	}
	add("Fitness", "Solo", 4)
	add("Fitness", "Crew", 3)
	add("Fitness", "Crew", 3)
	add("F", "First", 3)
	add("F", "Second", 3)
	add("", "Missing major", 2)
	add("Hide", "Hidden", 2)
	add("Hidden", "Hide", 2)
	m, _ := summarizeMusic(p, plays, catalog)
	if len(m.Rank) != 5 || m.Rank[4].ID != "5" || len(m.Series) != 7 {
		t.Fatalf("rank or series: %+v, %+v", m.Rank, m.Series)
	}
	if s := m.Series[0]; s.Major != "Fitness" || s.Count != 10 || s.Songs != 3 || s.Group != "Crew" || s.GroupCount != 6 || s.Highlight.ID != "7" || s.Highlight.Count != 3 {
		t.Errorf("expected two versions to lead their group outside the top five: %+v", s)
	}
	if s := m.Series[1]; s.Major != "F" || s.Count != 6 || s.Songs != 2 || s.Group != "First" || s.Highlight.ID != "9" {
		t.Errorf("unexpected series or group tie: %+v", s)
	}
	if s := m.Series[2]; s.Major != "A" || s.Group != "" || s.GroupCount != 0 || s.Highlight.ID != "2" {
		t.Errorf("unexpected ungrouped highlight: %+v", s)
	}
}

func TestSingleMonthAndNonconsecutiveTie(t *testing.T) {
	p := period{from: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	t0 := p.from.Add(15 * time.Hour).UnixMilli()
	items := []play{{2, t0}, {1, t0 + 60000}, {2, t0 + 120000}, {1, t0 + 180000}, {3, t0 + 2*86400000}}
	m, _ := summarizeMusic(p, items, map[int64]Song{1: {Title: "One"}, 2: {Title: "Two"}})
	if m.Repeat == nil || m.Repeat.Title != "Two" || m.Repeat.Ties != 2 || len(m.Repeat.Times) != 2 {
		t.Fatalf("daily ties: %+v", m.Repeat)
	}
	if m.Moment == nil || m.Moment.Title != "Two" || m.Moment.Count != 4 || len(m.Daily) != 3 || m.Daily[1].Count != 0 || m.Days != 2 || m.Streak.Days != 1 {
		t.Fatalf("daytime fallback: %+v", m)
	}
}

func TestCancellationAndInvalidSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sqlite")
	if _, err := Build(t.Context(), nil, path, time.Now()); err == nil {
		t.Fatal("accepted missing source")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Build(ctx, nil, "", time.Now()); err == nil {
		t.Fatal("ignored cancellation")
	}
}
