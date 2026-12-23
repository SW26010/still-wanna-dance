package annual2026

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"still-wanna-dance/internal/cacheproxy"
)

type Whole struct {
	Count int   `json:"count"`
	Files int   `json:"files"`
	Total int   `json:"total"`
	Days  []Day `json:"days"`
}

type Example struct {
	Song
	At     string  `json:"at"`
	Source string  `json:"source"`
	Bytes  int64   `json:"bytes"`
	MS     float64 `json:"ms"`
}

type Transfers struct {
	Timeline
	Bytes       int64    `json:"bytes"`
	FirstBytes  int64    `json:"firstBytes"`
	FirstPlay   *Song    `json:"firstPlay,omitempty"`
	PosterSongs []Song   `json:"posterSongs,omitempty"`
	FirstID     int64    `json:"firstID,string,omitempty"`
	LastID      int64    `json:"lastID,string,omitempty"`
	LastTitle   string   `json:"lastTitle,omitempty"`
	Tagged      int      `json:"tagged"`
	ReadyBytes  int64    `json:"readyBytes"`
	ReadyCount  int      `json:"readyCount"`
	Cache       bool     `json:"cache"`
	File        bool     `json:"file"`
	Timed       int      `json:"timed"`
	Median      float64  `json:"median"`
	Responses   [4]int   `json:"responses"`
	Example     *Example `json:"example,omitempty"`
	Whole       Whole    `json:"whole"`
}

type transfer struct {
	at, id, bytes, size, response             int64
	title, outcome, header                    string
	latency, blocking, download, cache, local sql.NullInt64
}

func (r transfer) timed() bool {
	return r.latency.Valid && r.latency.Int64 >= 0 && r.blocking.Valid && (r.blocking.Int64 == 0 || r.blocking.Int64 == 1)
}

func (r transfer) source() string {
	if !r.download.Valid || !r.cache.Valid || !r.local.Valid || r.download.Int64 < 0 || r.cache.Int64 < 0 || r.local.Int64 < 0 {
		return ""
	}
	switch {
	case r.download.Int64 > 0:
		return "download"
	case r.cache.Int64 > 0 && r.local.Int64 > 0:
		return "mixed"
	case r.cache.Int64 > 0:
		return "cache"
	case r.local.Int64 > 0:
		return "file"
	}
	return ""
}

func (s *Transfers) recordSource(r transfer, date, kind string) {
	if kind == "" {
		return
	}
	s.Tagged++
	if kind != "download" {
		// A partial GET can read more blocks than it sends. Credit only bytes
		// actually delivered and never describe them as avoided downloads.
		s.ReadyCount++
		s.ReadyBytes += r.bytes
		s.Cache = s.Cache || r.cache.Int64 > 0
		s.File = s.File || r.local.Int64 > 0
	}
	if !r.timed() || r.outcome != "completed" || kind == "mixed" || r.size != r.bytes || r.response != r.bytes ||
		r.download.Int64+r.cache.Int64+r.local.Int64 != r.bytes {
		return
	}
	if r.header != "" && r.header != "bytes=0-" && r.header != "bytes=0-"+strconv.FormatInt(r.size-1, 10) {
		return
	}
	s.Whole.Total++
	if r.blocking.Int64 != 0 || r.download.Int64 != 0 {
		return
	}
	s.Whole.Count++
	if kind == "file" {
		s.Whole.Files++
	}
	days := s.Whole.Days
	if len(days) == 0 || days[len(days)-1].Date != date {
		days = append(days, Day{Date: date})
	}
	days[len(days)-1].Count++
	s.Whole.Days = days
}

// Only associate the first transfer with a play when it has exactly one
// plausible predecessor. A direct media URL alone does not identify a song.
func (r transfer) preceding(plays []play, catalog map[int64]Song) *Song {
	var match *Song
	for _, e := range plays {
		if e.at > r.at {
			break
		}
		if r.at-e.at > 4000 {
			continue
		}
		song, ok := catalog[e.id]
		if !ok || match != nil || r.id != 0 && r.id != e.id {
			return nil
		}
		match = &song
	}
	return match
}

func readTransfers(ctx context.Context, tx *sql.Tx, p period, plays []play, catalog map[int64]Song, cue play) (*Transfers, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.requested_at,coalesce(r.song_id,0),coalesce(s.name,''),r.transferred_bytes,
  r.first_body_ns,r.first_body_blocking,r.download_bytes,r.cache_bytes,r.local_bytes,
  r.outcome,r.range_header,coalesce(r.response_bytes,0),coalesce(m.byte_size,0)
  FROM request_events r LEFT JOIN media m ON m.md5=r.resource_md5 LEFT JOIN songs s ON s.id=r.song_id
  WHERE r.requested_at>=? AND r.requested_at<=? AND r.method='GET'
  AND r.status IN (200,206) AND r.transferred_bytes>0 ORDER BY r.requested_at,r.event_id`, p.from.UnixMilli(), p.through.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cal calendar
	var s Transfers
	var coverIDs [3]int64
	var times []int64
	for rows.Next() {
		var r transfer
		if err := rows.Scan(&r.at, &r.id, &r.title, &r.bytes, &r.latency, &r.blocking, &r.download, &r.cache, &r.local,
			&r.outcome, &r.header, &r.response, &r.size); err != nil {
			return nil, err
		}
		t := p.local(r.at)
		cal.count(t, r.bytes)
		s.Bytes += r.bytes
		s.LastTitle = strings.TrimSpace(r.title)
		s.LastID = 0
		if r.id > 0 && s.LastTitle != "" {
			s.LastID = r.id
			// Keep distinct covers for the envelope and poster. Partial
			// requests for the same video are not additional plays.
			if len(s.PosterSongs) < len(coverIDs) && !slices.Contains(coverIDs[:], r.id) {
				coverIDs[len(s.PosterSongs)] = r.id
				s.PosterSongs = append(s.PosterSongs, Song{ID: strconv.FormatInt(r.id, 10), Title: s.LastTitle})
			}
		}
		if cal.Count == 1 {
			cal.FirstTitle = s.LastTitle
			s.FirstID = s.LastID
			s.FirstPlay = r.preceding(plays, catalog)
		}
		if cal.Days == 1 {
			s.FirstBytes += r.bytes
		}
		source := r.source()
		s.recordSource(r, cal.current.Date, source)
		if !r.timed() {
			continue
		}
		ns := r.latency.Int64
		times = append(times, ns)
		bucket, _ := slices.BinarySearch([]int64{10e6, 100e6, 1e9}, ns)
		s.Responses[bucket]++
		if song, ok := catalog[cue.id]; ok && r.id == cue.id && r.at >= cue.at && r.at-cue.at <= 3000 &&
			r.outcome == "completed" && (s.Example == nil || r.bytes > s.Example.Bytes) {
			s.Example = &Example{song, t.Format(time.DateTime), source, r.bytes, float64(ns) / float64(time.Millisecond)}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cal.Count == 0 {
		return nil, nil
	}
	s.Timeline = cal.Timeline
	s.Timed = len(times)
	if latency := cacheproxy.LatencyQuantiles(times); latency.P50MS != nil {
		s.Median = *latency.P50MS
	}
	return &s, ctx.Err()
}
