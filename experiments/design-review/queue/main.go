// Summarize queue opportunities and player retries without exporting identities.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"still-wanna-dance/internal/vrclog"
)

type summary struct {
	Files, QueueFiles, InvalidQueues, Snapshots, Repeats, HeadChanges int
	Selections, Missing, AtHead, BehindHead                           int
	// Elapsed whole seconds in continuous queue membership at room selection.
	Lead                                        map[string]int
	Errors, Retry, RetryWithoutID, RetryNoMatch int
	// Time from retry to the next matching start, before a competing event.
	RetryStart map[int]int
}

func scan(path string, s *summary) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s.Files++
	var queue []vrclog.Song
	var pending *vrclog.PlaybackEvent
	seen := map[int64]time.Time{}
	hasQueue := false
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		line := lines.Text()
		e, ok, err := vrclog.ParseWithPlayback(line)
		if err != nil {
			s.InvalidQueues++
		}
		if err != nil || e.Reset || e.QueueReset || e.EnteredRoom {
			queue = nil
			clear(seen)
			pending = nil
			continue
		}
		if !ok {
			continue
		}
		if e.Songs != nil {
			if !hasQueue {
				s.QueueFiles++
				hasQueue = true
			}
			s.Snapshots++
			if queue != nil && slices.Equal(queue, e.Songs) {
				s.Repeats++
			}
			if len(queue) > 0 && (len(e.Songs) == 0 || queue[0] != e.Songs[0]) {
				s.HeadChanges++
			}
			if len(line) < 19 {
				return fmt.Errorf("missing queue clock")
			}
			at, err := time.ParseInLocation("2006.01.02 15:04:05", line[:19], time.Local)
			if err != nil {
				return fmt.Errorf("invalid queue clock")
			}
			next := map[int64]time.Time{}
			for _, song := range e.Songs {
				if song.ID <= 0 {
					continue
				}
				start, ok := seen[song.ID]
				if !ok {
					start = at
				}
				next[song.ID] = start
			}
			queue, seen = e.Songs, next
		}
		p := e.Playback
		if p == nil {
			continue
		}
		switch p.Kind {
		case "room-selection":
			pending = nil
			if p.SongID <= 0 {
				continue
			}
			s.Selections++
			start, ok := seen[p.SongID]
			if !ok {
				s.Missing++
				continue
			}
			if queue[0].ID == p.SongID {
				s.AtHead++
			} else {
				s.BehindHead++
			}
			seconds := p.At.Unix() - start.Unix()
			bucket := "500+"
			for _, limit := range []int64{0, 1, 10, 30, 60, 120, 300, 500} {
				if seconds < limit {
					bucket = fmt.Sprintf("below%d", limit)
					break
				}
			}
			s.Lead[bucket]++
		case "error":
			s.Errors++
			pending = nil
		case "reload":
			pending = nil
			s.Retry++
			if p.SongID > 0 {
				pending = p
			} else {
				s.RetryWithoutID++
			}
		case "start":
			if pending != nil && pending.SongID == p.SongID && !p.At.Before(pending.At) {
				s.RetryStart[int(p.At.Sub(pending.At).Seconds())]++
			}
			pending = nil
		case "route", "room-route":
			if pending != nil && p.SongID != pending.SongID {
				pending = nil
			}
		case "room-stop", "room-stop-request", "stop", "end", "room-end":
			pending = nil
		}
	}
	return lines.Err()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: queue <private VRC log directory>")
		os.Exit(2)
	}
	files, err := os.ReadDir(os.Args[1])
	if err != nil {
		panic("cannot list input")
	}
	s := summary{Lead: map[string]int{}, RetryStart: map[int]int{}}
	for _, file := range files {
		if file.Type().IsRegular() && strings.HasSuffix(file.Name(), ".txt") {
			if err := scan(filepath.Join(os.Args[1], file.Name()), &s); err != nil {
				panic("cannot parse input")
			}
		}
	}
	if s.Files == 0 {
		panic("no .txt input")
	}
	s.RetryNoMatch = s.Retry - s.RetryWithoutID
	for _, n := range s.RetryStart {
		s.RetryNoMatch -= n
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(s); err != nil {
		panic(err)
	}
}
