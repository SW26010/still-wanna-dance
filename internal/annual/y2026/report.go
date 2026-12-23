// Package annual2026 builds the on-demand WannaDance retrospective from committed
// history. It owns no store, background tasks or persistent user state.
package annual2026

import (
	"context"
	"database/sql"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/vrcx"
)

const minimumRecords = 3

type Report struct {
	Through            string     `json:"through"`
	SWD                *Transfers `json:"swd"`
	Music              *Music     `json:"music"`
	VRCXAvailable      bool       `json:"vrcxAvailable"`
	HistoryUnavailable bool       `json:"historyUnavailable"`
}

// Through includes the opening instant, capped at the end of local 2026.
func Through(now time.Time) time.Time {
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, now.Location()).Add(-time.Nanosecond)
	if now.Before(end) {
		return now
	}
	return end
}

type period struct {
	from, through time.Time
}

func reportPeriod(now time.Time) period {
	return period{time.Date(2026, 1, 1, 0, 0, 0, 0, now.Location()), Through(now)}
}

// CanInvite checks only availability for VRCX. Playback details require opt-in.
func CanInvite(ctx context.Context, history *cacheproxy.RequestHistory, source string, now time.Time) bool {
	if history != nil {
		p := reportPeriod(now)
		probe, cancel := context.WithTimeout(ctx, time.Second)
		enough, err := history.HasVideoTransfers(probe, p.from.UnixMilli(), p.through.UnixMilli(), minimumRecords)
		cancel()
		if err == nil && enough {
			return true
		}
	}
	return vrcx.HasHistory(ctx, source)
}

func (p period) local(ms int64) time.Time {
	return time.UnixMilli(ms).In(p.from.Location())
}

// Build never opens VRCX without an explicit selection. A missing SWD store
// still permits a play calendar. No author, user or room IDs enter the result.
func Build(ctx context.Context, history *cacheproxy.RequestHistory, source string, now time.Time) (Report, error) {
	p := reportPeriod(now)
	result := Report{Through: p.through.Format(time.DateTime), HistoryUnavailable: history == nil}
	var plays []play
	if source != "" {
		last := make(map[int64]int64)
		_, err := vrcx.ReadThrough(ctx, source, p.through, func(id, at int64) {
			// Start before the reporting period so midnight never resets the anchor.
			if prev, ok := last[id]; ok && cacheproxy.RepeatDemand(prev, at) {
				return
			}
			last[id] = at
			if at >= p.from.UnixMilli() {
				plays = append(plays, play{id, at})
			}
		})
		if err != nil {
			return Report{}, err
		}
		result.VRCXAvailable = len(plays) > 0
	}

	if history == nil {
		result.Music, _ = summarizeMusic(p, plays, nil)
		return result, ctx.Err()
	}
	err := history.ReadSnapshot(ctx, func(tx *sql.Tx) error {
		var catalog map[int64]Song
		if len(plays) > 0 {
			var err error
			catalog, err = readCatalog(ctx, tx, plays)
			if err != nil {
				return err
			}
		}
		var cue play
		result.Music, cue = summarizeMusic(p, plays, catalog)
		transfers, err := readTransfers(ctx, tx, p, plays, catalog, cue)
		result.SWD = transfers
		return err
	})
	return result, err
}

type Bin struct {
	Count int `json:"count"`
	Days  int `json:"days"`
}

type Day struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type Streak struct {
	From string `json:"from"`
	To   string `json:"to"`
	Days int    `json:"days"`
}

type Month struct {
	Bin
	Key       string   `json:"key"`
	Bytes     int64    `json:"bytes,omitempty"`
	Distinct  int      `json:"distinct,omitempty"`
	Highlight *Edition `json:"highlight,omitempty"`
}

// Timeline is shared by successful video requests and deduplicated plays.
// Months are in calendar order, including the year to keep Januaries distinct.
type Timeline struct {
	Bin
	First      string  `json:"first"`
	Last       string  `json:"last"`
	FirstTitle string  `json:"firstTitle,omitempty"`
	Peak       Day     `json:"peak"`
	Streak     Streak  `json:"streak"`
	Months     []Month `json:"months"`
	Daily      []Day   `json:"daily,omitempty"`
	Hours      [24]Bin `json:"hours"`
}

// Input must be chronological. An hour contributes at most once per local
// date, even on a clock change. No raw timeline leaves the process.
type calendar struct {
	Timeline
	day     time.Time
	current Day
	seen    [24]bool
	run     Streak
}

func (c *calendar) count(t time.Time, bytes int64) {
	if c.Count == 0 {
		c.First = t.Format(time.DateTime)
	}
	c.Count++
	c.Last = t.Format(time.DateTime)
	if c.day.IsZero() || c.day.Year() != t.Year() || c.day.YearDay() != t.YearDay() {
		date := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		key := date.Format("2006-01")
		if len(c.Months) == 0 || c.Months[len(c.Months)-1].Key != key {
			c.Months = append(c.Months, Month{Key: key})
			if len(c.Months) > 1 {
				c.Daily = nil
			}
		}
		c.Months[len(c.Months)-1].Days++
		c.Days++
		c.current = Day{Date: date.Format(time.DateOnly)}
		if c.day.IsZero() || !c.day.AddDate(0, 0, 1).Equal(date) {
			c.run = Streak{From: c.current.Date}
		}
		c.run.To = c.current.Date
		c.run.Days++
		if c.run.Days > c.Streak.Days {
			c.Streak = c.run
		}
		if len(c.Months) == 1 {
			if !c.day.IsZero() {
				for d := c.day.AddDate(0, 0, 1); d.Before(date); d = d.AddDate(0, 0, 1) {
					c.Daily = append(c.Daily, Day{Date: d.Format(time.DateOnly)})
				}
			}
			c.Daily = append(c.Daily, c.current)
		}
		c.seen = [24]bool{}
		c.day = date
	}
	m := &c.Months[len(c.Months)-1]
	m.Count++
	m.Bytes += bytes
	c.current.Count++
	if len(c.Daily) > 0 {
		c.Daily[len(c.Daily)-1].Count++
	}
	if c.current.Count > c.Peak.Count {
		c.Peak = c.current
	}
	h := t.Hour()
	c.Hours[h].Count++
	if !c.seen[h] {
		c.Hours[h].Days++
		c.seen[h] = true
	}
}
