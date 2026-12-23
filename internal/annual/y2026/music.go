package annual2026

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type play struct{ id, at int64 }

type Song struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Artist  string `json:"artist,omitempty"`
	Dancer  string `json:"dancer,omitempty"`
	Group   string `json:"group,omitempty"`
	Size    int64  `json:"size,omitempty"`
	major   string
	warmUp  bool
	seconds float64
}

func (s Song) closing() bool {
	return strings.EqualFold(s.Artist, "BTS") && (strings.EqualFold(s.Title, "Permission To Dance") || strings.EqualFold(s.Title, "Permission To Dance (Class Ver)"))
}

type Edition struct {
	Song
	Count int `json:"count"`
}

type Ranked struct {
	Edition
	Days   int            `json:"days"`
	Months map[string]int `json:"months"`
}

type Series struct {
	Major      string  `json:"major"`
	Count      int     `json:"count"`
	Songs      int     `json:"songs"`
	Group      string  `json:"group,omitempty"`
	GroupCount int     `json:"groupCount,omitempty"`
	Highlight  Edition `json:"highlight"`
}

type WarmUp struct {
	Bin
	FirstDays int       `json:"firstDays"`
	Rank      []Edition `json:"rank"`
}

type Closing struct {
	Bin
	AfterNine int       `json:"afterNine"`
	Editions  []Edition `json:"editions"`
}

type Repetition struct {
	Song
	Date  string   `json:"date"`
	Ties  int      `json:"ties"`
	Times []string `json:"times"`
}

type Moment struct {
	Song
	At       string `json:"at"`
	First    string `json:"first"`
	Count    int    `json:"count"`
	Distinct int    `json:"distinct"`
	DayCount int    `json:"dayCount"`
}

type Music struct {
	Timeline
	PlayCounts    map[int64]int `json:"playCounts"`
	PlaySeconds   float64       `json:"playSeconds"`
	Songs         int           `json:"songs"`
	FirstDaySongs int           `json:"firstDaySongs"`
	FirstSong     *Song         `json:"firstSong,omitempty"`
	Rank          []Ranked      `json:"rank"`
	Series        []Series      `json:"series,omitempty"`
	WarmUp        *WarmUp       `json:"warmUp,omitempty"`
	Repeat        *Repetition   `json:"repeat,omitempty"`
	Moment        *Moment       `json:"moment,omitempty"`
	Coda          *Closing      `json:"coda,omitempty"`
}

func readCatalog(ctx context.Context, tx *sql.Tx, plays []play) (map[int64]Song, error) {
	wanted := map[int64]bool{}
	for _, play := range plays {
		wanted[play.id] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.id,coalesce(s.name,''),coalesce(s.artist,''),coalesce(s.dancer,''),
 coalesce(s.groupName,''),coalesce(s.major,''),coalesce(m.byte_size,0),s.tag,
 CASE WHEN s.end > coalesce(s.start,0) AND coalesce(s.start,0)>=0 THEN s.end-coalesce(s.start,0) ELSE 0 END FROM songs s
 LEFT JOIN song_media sm ON sm.song_id=s.id LEFT JOIN media m ON m.md5=sm.md5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	catalog := make(map[int64]Song)
	for rows.Next() {
		var id int64
		var song Song
		var rawTags sql.RawBytes
		if err := rows.Scan(&id, &song.Title, &song.Artist, &song.Dancer, &song.Group, &song.major, &song.Size, &rawTags, &song.seconds); err != nil {
			return nil, err
		}
		if !wanted[id] {
			continue
		}
		song.Title = strings.TrimSpace(song.Title)
		if song.Title == "" {
			continue
		}
		song.ID = strconv.FormatInt(id, 10)
		song.Artist = strings.TrimSpace(song.Artist)
		song.Dancer = strings.TrimSpace(song.Dancer)
		song.Group = strings.TrimSpace(song.Group)
		song.major = strings.TrimSpace(song.major)
		var tags []string
		song.warmUp = len(rawTags) > 0 && json.Unmarshal(rawTags, &tags) == nil && slices.Contains(tags, "warm-up")
		catalog[id] = song
	}
	return catalog, rows.Err()
}

type tally struct {
	Bin
	last string
}

type counts map[int64]tally

func (c counts) add(id int64, date string) {
	t := c[id]
	t.Count++
	if t.last != date {
		t.Days++
		t.last = date
	}
	c[id] = t
}

func (c counts) ordered(catalog map[int64]Song) []int64 {
	var ids []int64
	for id := range c {
		if _, ok := catalog[id]; ok {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b int64) int {
		return cmp.Or(cmp.Compare(c[b].Count, c[a].Count), cmp.Compare(c[b].Days, c[a].Days), cmp.Compare(a, b))
	})
	return ids
}

func (c counts) rankedSeries(catalog map[int64]Song, byMajor map[string][]int64) []Series {
	var result []Series
	for major, ids := range byMajor {
		s := Series{Major: major, Songs: len(ids)}
		groups := make(map[string]int)
		for _, id := range ids {
			s.Count += c[id].Count
			groups[catalog[id].Group] += c[id].Count
		}
		// IDs are in annual rank order. The best song in the winning group
		// also breaks ties between groups, or stands alone if none are named.
		best := ids[0]
		for _, id := range ids {
			group := catalog[id].Group
			if group != "" && groups[group] > s.GroupCount {
				s.Group, s.GroupCount, best = group, groups[group], id
			}
		}
		s.Highlight = Edition{catalog[best], c[best].Count}
		result = append(result, s)
	}
	slices.SortFunc(result, func(a, b Series) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Songs, a.Songs), cmp.Compare(a.Major, b.Major))
	})
	return result
}

func summarizeMusic(p period, plays []play, catalog map[int64]Song) (*Music, play) {
	if len(plays) == 0 {
		return nil, play{}
	}
	var cal calendar
	var coda Closing
	var warm WarmUp
	var warmDay string
	var closingDay string
	all := counts{}
	months := map[string]counts{}
	var early play
	bestTime := -1
	var seconds float64
	for i, e := range plays {
		// VRCX records starts, not stops. Never count the gap between songs
		// or let a skipped song run past the next play or the report cutoff.
		if duration := catalog[e.id].seconds; duration > 0 {
			until := p.through.UnixMilli()
			if i+1 < len(plays) {
				until = min(until, plays[i+1].at)
			}
			seconds += min(duration, max(0, float64(until-e.at)/1000))
		}
		t := p.local(e.at)
		cal.count(t, 0)
		date := cal.current.Date
		all.add(e.id, date)
		key := date[:7]
		if months[key] == nil {
			months[key] = counts{}
		}
		months[key].add(e.id, date)
		if catalog[e.id].closing() {
			coda.Count++
			if t.Hour() >= 21 {
				coda.AfterNine++
			}
			if closingDay != date {
				coda.Days++
				closingDay = date
			}
		} else if catalog[e.id].warmUp {
			warm.Count++
			if cal.current.Count == 1 {
				warm.FirstDays++
			}
			if warmDay != date {
				warm.Days++
				warmDay = date
			}
		}
		if t.Hour() < 6 {
			clock := ((t.Hour()*60+t.Minute())*60+t.Second())*1000 + t.Nanosecond()/1e6
			if clock >= bestTime {
				bestTime = clock
				early = e
			}
		}
	}
	m := &Music{Timeline: cal.Timeline, Songs: len(all), Rank: []Ranked{}}
	m.PlaySeconds = math.Round(seconds)
	m.PlayCounts = make(map[int64]int, len(all))
	for id, total := range all {
		m.PlayCounts[id] = total.Count
	}
	if song, ok := catalog[plays[0].id]; ok {
		m.FirstSong = &song
		m.FirstTitle = song.Title
	}
	byMajor := make(map[string][]int64)
	for _, id := range all.ordered(catalog) {
		edition := Edition{catalog[id], all[id].Count}
		if edition.closing() {
			coda.Editions = append(coda.Editions, edition)
			continue
		}
		if edition.warmUp && len(warm.Rank) < 3 {
			warm.Rank = append(warm.Rank, edition)
		}
		if major := edition.major; major != "" && !strings.EqualFold(major, "Hide") && !strings.EqualFold(edition.Group, "Hide") {
			byMajor[major] = append(byMajor[major], id)
		}
		if len(m.Rank) < 5 {
			r := Ranked{Edition: edition, Days: all[id].Days, Months: map[string]int{}}
			for key, totals := range months {
				if total := totals[id].Count; total > 0 {
					r.Months[key] = total
				}
			}
			m.Rank = append(m.Rank, r)
		}
	}
	m.Series = all.rankedSeries(catalog, byMajor)
	if warm.Count >= 2 {
		m.WarmUp = &warm
	}
	if coda.Count > 0 {
		m.Coda = &coda
	}
	for i := range m.Months {
		month := &m.Months[i]
		totals := months[month.Key]
		month.Distinct = len(totals)
		for _, id := range totals.ordered(catalog) {
			if !catalog[id].closing() {
				month.Highlight = &Edition{catalog[id], totals[id].Count}
				break
			}
		}
	}
	// Count all plays of a version within a local date, even with other songs
	// between them. Resolve ties by first play (then numeric song ID).
	var cue play
	var maxDaily, ties int
	var first play
	var times []int64
	for begin := 0; begin < len(plays); {
		date := p.local(plays[begin].at).Format(time.DateOnly)
		end := begin
		bySong := make(map[int64][]int64)
		for end < len(plays) && p.local(plays[end].at).Format(time.DateOnly) == date {
			e := plays[end]
			bySong[e.id] = append(bySong[e.id], e.at)
			end++
		}
		if begin == 0 {
			m.FirstDaySongs = len(bySong)
		}
		for id, at := range bySong {
			song, known := catalog[id]
			if !known || song.closing() || len(at) < 2 || len(at) < maxDaily {
				continue
			}
			if len(at) > maxDaily {
				maxDaily = len(at)
				ties = 0
				times = nil
			}
			ties++
			if times == nil || at[0] < first.at || at[0] == first.at && id < first.id {
				first = play{id, at[0]}
				times = at
			}
		}
		if (early.id == 0 && date == m.Peak.Date) || (early.id != 0 && date == p.local(early.at).Format(time.DateOnly)) {
			cue = early
			batch := plays[begin:end]
			distinct := len(bySong)
			if cue.id == 0 {
				cue = batch[0]
			} else {
				ids := map[int64]bool{}
				n := 0
				for _, e := range batch {
					if p.local(e.at).Hour() >= 6 {
						break
					}
					ids[e.id] = true
					n++
				}
				batch = batch[:n]
				distinct = len(ids)
			}
			if song, ok := catalog[cue.id]; ok {
				m.Moment = &Moment{Song: song, At: p.local(cue.at).Format(time.DateTime), First: p.local(batch[0].at).Format(time.DateTime),
					Count: len(batch), Distinct: distinct, DayCount: end - begin}
			}
		}
		begin = end
	}
	if times != nil {
		r := &Repetition{Song: catalog[first.id], Date: p.local(first.at).Format(time.DateOnly), Ties: ties}
		for _, ms := range times {
			r.Times = append(r.Times, p.local(ms).Format(time.TimeOnly))
		}
		m.Repeat = r
	}
	return m, cue
}
