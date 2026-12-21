// Command rooms counts competing demands in WannaDance visits. All identities
// stay in memory. Only pooled counts and relative times are printed.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"still-wanna-dance/internal/vrclog"
)

var ordinary = regexp.MustCompile(`^wrld_[a-zA-Z0-9-]+:[0-9]+~region\([a-zA-Z0-9-]+\)$`)
var currentTime = regexp.MustCompile(`current time = ([0-9]+(?:[.][0-9]+)?)\b`)

type snapshot struct {
	at    int64
	songs []int64
}

type preview struct {
	id, at, delay int64
}

type play struct {
	id, selected, start, end int64
	previews                 []preview
	maxForward               float64
}

type visit struct {
	instance, day        string
	private, nonPrivate  bool
	timeline             vrclog.PlayerTimeline
	selected, selectedAt int64
	active               *play
	plays                []*play
	queue                []snapshot
	previewID, previewAt int64
	previewAnchor        time.Time
	under                *play
	count                map[string]int
	quickStarts          [][4]int
}

func (v *visit) observe(e vrclog.Event, line string) error {
	if e.Songs != nil {
		if len(line) < 19 {
			return errors.New("missing queue timestamp")
		}
		at, err := time.ParseInLocation("2006.01.02 15:04:05", line[:19], time.Local)
		if err != nil {
			return errors.New("invalid queue timestamp")
		}
		s := snapshot{at: at.Unix()}
		for _, song := range e.Songs {
			s.songs = append(s.songs, song.ID)
		}
		v.count["snapshots"]++
		// Keep the last state in a log second, including a return to the
		// same order. Transient intermediate states get no duration.
		if n := len(v.queue); n > 0 && v.queue[n-1].at == s.at {
			v.queue = v.queue[:n-1]
		}
		v.queue = append(v.queue, s)
		return nil
	}
	p := e.Playback
	if p == nil {
		return nil
	}
	at := p.At.Unix()
	before := v.timeline.Anchor
	v.timeline.Observe(e, p.At)
	anchor := v.timeline.Anchor
	switch p.Kind {
	case "room-selection", "room-route":
		v.selected, v.selectedAt = p.SongID, at
		v.active = nil
		v.previewID = 0
	case "start":
		if p.SongID > 0 && p.SongID == v.previewID {
			dt := at - v.previewAt
			if dt >= 0 && dt <= 30 {
				v.count["previewStart"]++
				if v.under != nil && v.active == v.under && anchor.SongID == v.active.id && anchor.Started == v.previewAnchor {
					v.active.previews = append(v.active.previews, preview{p.SongID, at, dt})
					v.count["overlap"]++
				}
			}
			v.previewID = 0
		} else if p.SongID > 0 && p.SongID == v.selected && v.active == nil {
			v.active = &play{id: p.SongID, selected: v.selectedAt, start: at}
			v.selected = 0
			if p.Owner != nil && !*p.Owner {
				v.count["ownerAlreadyPlaying"]++
			}
			v.plays = append(v.plays, v.active)
		}
	case "preview":
		v.count["preview"]++
		v.previewID, v.previewAt, v.under = p.SongID, at, nil
		if a := v.active; a != nil && a.id != p.SongID && a.id == before.SongID && at > a.start {
			v.under = a
			v.previewAnchor = before.Started
			v.count["overlapRequests"]++
		}
	case "room-sync":
		a := v.active
		if a == nil || a.id != anchor.SongID || v.timeline.Role != vrclog.Follower ||
			anchor.At != p.At || anchor.Position != p.Position || at < a.start {
			break
		}
		if m := currentTime.FindStringSubmatch(line); m != nil {
			pos, err := strconv.ParseFloat(m[1], 64)
			if err != nil {
				return errors.New("bad player clock")
			}
			if pos >= 1 && at > a.start {
				a.maxForward = max(a.maxForward, p.Position-pos)
			}
		}
	case "end", "room-end", "pause", "stop", "error", "room-stop", "room-stop-request":
		if p.SongID == v.previewID {
			v.previewID = 0
		}
		if a := v.active; a != nil && (p.SongID == 0 || p.SongID == a.id) {
			// The timeline routes unlabelled StopVideo and ambiguous ends
			// to the preview when the same room playback continues.
			if (p.Kind == "stop" || p.Kind == "end") && before.SongID == a.id &&
				anchor.SongID == a.id && anchor.Started == before.Started {
				if p.Kind == "stop" && p.SongID == 0 {
					v.count["ignoredAnonymousStops"]++
				}
				if p.Kind == "end" && p.SongID == a.id {
					v.count["ignoredNamedEnds"]++
				}
				break
			}
			if (p.Kind == "end" || p.Kind == "room-end") && p.SongID == a.id {
				a.end = at
			}
			v.active = nil
		}
	case "transport":
		if p.Playing != nil && !*p.Playing {
			v.active = nil
		}
	}
	return nil
}

// A positive, unambiguous member must actually pass a retained predecessor.
// Advancing because a song left the queue is a separate observation.
func unique(q []int64, song int64) int {
	i := slices.Index(q, song)
	if song <= 0 || i < 0 || slices.Contains(q[i+1:], song) {
		return -1
	}
	return i
}

func passes(old, next []int64) bool {
	last := -1
	for _, s := range old {
		if unique(old, s) < 0 {
			continue
		}
		if i := unique(next, s); i >= 0 {
			if i < last {
				return true
			}
			last = i
		}
	}
	return false
}

func (v *visit) promotions(q []snapshot) {
	c := v.count
	for i := 1; i < len(q); i++ {
		s := q[i]
		prev := q[i-1].songs
		if passes(prev, s.songs) {
			c["reorder"]++
		}
		if len(s.songs) == 0 {
			continue
		}
		head := s.songs[0]
		rank := unique(prev, head)
		if rank <= 0 || unique(s.songs, head) != 0 {
			continue
		}
		passed := 0
		for _, id := range prev[:rank] {
			if unique(prev, id) >= 0 && unique(s.songs, id) > 0 {
				passed++
			}
		}
		if passed > 0 {
			c["passToHead"]++
		}
		// Follow only an unambiguous head until it leaves. A re-entry
		// before playback would make the original occurrence ambiguous.
		j := i + 1
		for j < len(q) && unique(q[j].songs, head) == 0 {
			j++
		}
		if j == len(q) || q[j].at > s.at+30 || slices.Contains(q[j].songs, head) {
			continue
		}
		for _, a := range v.plays {
			if a.id != head || a.selected < s.at || a.start < q[j].at || a.start > s.at+30 {
				continue
			}
			if slices.ContainsFunc(q[j+1:], func(x snapshot) bool { return x.at <= a.start && slices.Contains(x.songs, head) }) {
				break
			}
			c["behindToStart30"]++
			v.quickStarts = append(v.quickStarts, [4]int{rank + 1, passed, int(q[j].at - s.at), int(a.start - s.at)})
			if rank >= 2 {
				c["thirdToStart30"]++
			}
			if passed > 0 {
				c["passToStart30"]++
			}
			break
		}
	}
}

func (v *visit) summarize() {
	c := v.count
	c["visits"] = 1
	if c["resolvePlayHTTP"] > 0 && c["catalogHTTPS"] > 0 {
		c["httpPlayWithHTTPSCatalog"] = 1
	}
	q := slices.CompactFunc(v.queue, func(a, b snapshot) bool { return slices.Equal(a.songs, b.songs) })
	v.promotions(q)
	for _, a := range v.plays {
		c["roomStarts"]++
		if len(a.previews) > 0 {
			c["roomStartsWithPreview"]++
		}
		if a.maxForward >= 1 {
			c["forward1"]++
		}
		if a.maxForward >= 5 {
			c["forward5"]++
		}
		if a.end <= a.start {
			continue
		}
		c["namedEnds"]++
		for _, b := range a.previews {
			if b.at < a.end {
				c["overlapWithEnd"]++
			}
		}
		multiple, advance := false, false
		for i, s := range q {
			until := a.end
			if i+1 < len(q) {
				until = min(until, q[i+1].at)
			}
			if until-max(a.start, s.at) >= 10 {
				ids := map[int64]bool{}
				for _, id := range s.songs {
					if id > 0 && id != a.id {
						ids[id] = true
					}
				}
				multiple = multiple || len(ids) >= 2
			}
			if i == 0 || s.at < a.start+5 || s.at > a.end-5 {
				continue
			}
			prev := q[i-1].songs
			if slices.Contains(prev, a.id) || slices.Contains(s.songs, a.id) {
				continue
			}
			for _, id := range s.songs {
				if rank := unique(s.songs, id); rank >= 0 && id != a.id && unique(prev, id) > rank {
					advance = true
				}
			}
		}
		if multiple {
			c["playingAndTwoQueued"]++
		}
		if advance {
			c["advancedWhilePlaying"]++
		}
	}
}

// Count attempts before any redirect or playback outcome. The game's
// string loader and video resolver log different events for the same host.
func countPlayerURLs(c map[string]int, line string) {
	_, value, video := strings.Cut(line, "[Video Playback] Attempting to resolve URL ")
	if video {
		c["resolveAttempts"]++
	} else {
		var found bool
		_, value, found = strings.Cut(line, "[String Download] Attempting to load String from URL ")
		if !found {
			return
		}
	}
	raw, quoted := strings.CutPrefix(value, "'")
	raw, _, closed := strings.Cut(raw, "'")
	u, err := url.Parse(raw)
	if !quoted || !closed || err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		if video {
			c["resolveUnknown"]++
		}
		return
	}
	scheme := strings.ToUpper(u.Scheme)
	api := strings.EqualFold(u.Hostname(), "api.udon.dance")
	if !video {
		if api && u.Path == "/Api/Songs/list" {
			c["catalog"+scheme]++
		}
		return
	}
	if !api || u.Path != "/Api/Songs/play" {
		c["resolveOther"+scheme]++
		return
	}
	c["resolvePlay"+scheme]++
	switch nodes := u.Query()["node"]; {
	case len(nodes) == 0:
		c["resolvePlayNoNode"]++
	case len(nodes) == 1 && nodes[0] == "cf":
		c["resolvePlayCF"]++
	case len(nodes) == 1 && nodes[0] == "nya":
		c["resolvePlayNYA"]++
	}
}

func scan(f io.Reader) ([]*visit, error) {
	var out []*visit
	var v *visit
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		line := lines.Text()
		if _, title, ok := strings.Cut(line, "[Behaviour] Entering Room:"); ok {
			v = nil
			if name, _, _ := strings.Cut(strings.TrimSpace(title), " "); name == "WannaDance" {
				v = &visit{count: map[string]int{}}
			}
			continue
		}
		if v == nil {
			continue
		}
		if _, loc, ok := strings.Cut(line, "[Behaviour] Joining wrld_"); ok {
			if v.day != "" {
				v = nil
				continue
			}
			v.instance = "wrld_" + strings.TrimSpace(loc)
			continue
		}
		e, ok, err := vrclog.ParseWithPlayback(line)
		if err != nil {
			return nil, err
		}
		if e.Reset {
			v = nil
			continue
		}
		if e.EnteredRoom {
			if v.day != "" || len(line) < 19 {
				return nil, errors.New("ambiguous visit")
			}
			if _, err := time.Parse("2006.01.02 15:04:05", line[:19]); err != nil {
				return nil, errors.New("invalid visit timestamp")
			}
			v.day = line[:10]
			out = append(out, v)
			continue
		}
		if v.day == "" {
			continue
		}
		countPlayerURLs(v.count, line)
		if strings.Contains(line, "[VideoQueueManager]") {
			v.private = v.private || strings.Contains(line, "privateInstance = True")
			v.nonPrivate = v.nonPrivate || strings.Contains(line, "privateInstance = False")
		}
		if ok {
			if err := v.observe(e, line); err != nil {
				return nil, err
			}
		}
	}
	return out, lines.Err()
}

func aggregate(batch []*visit) map[string]any {
	hist := make([]int, 31)
	quick := make([][4]int, 0)
	for _, v := range batch {
		for _, a := range v.plays {
			for _, b := range a.previews {
				hist[b.delay]++
			}
		}
		quick = append(quick, v.quickStarts...)
	}
	slices.SortFunc(quick, func(a, b [4]int) int { return slices.Compare(a[:], b[:]) })
	rows := map[string][5]int{}
	for _, k := range []string{
		"visits", "snapshots", "roomStarts", "namedEnds", "playingAndTwoQueued", "advancedWhilePlaying",
		"resolveAttempts", "resolvePlayHTTP", "resolvePlayHTTPS", "resolveOtherHTTP", "resolveOtherHTTPS", "resolveUnknown",
		"resolvePlayNoNode", "resolvePlayCF", "resolvePlayNYA", "catalogHTTP", "catalogHTTPS", "httpPlayWithHTTPSCatalog",
		"reorder", "passToHead", "behindToStart30", "thirdToStart30", "passToStart30",
		"preview", "previewStart", "overlapRequests", "overlap", "overlapWithEnd", "roomStartsWithPreview",
		"ownerAlreadyPlaying", "forward1", "forward5", "ignoredAnonymousStops", "ignoredNamedEnds",
	} {
		days, rooms := map[string]bool{}, map[string]bool{}
		var n, visits, peak int
		for _, v := range batch {
			x := v.count[k]
			if x > 0 {
				n += x
				visits++
				peak = max(peak, x)
				days[v.day] = true
				if v.instance != "" {
					rooms[v.instance] = true
				}
			}
		}
		rows[k] = [5]int{n, visits, len(days), len(rooms), peak}
	}
	return map[string]any{"counts": rows, "overlapDelaySeconds": hist, "quickStarts": quick}
}

func publicVisits(all []*visit) (public []*visit, conflict int) {
	for _, v := range all {
		if !ordinary.MatchString(v.instance) {
			continue
		}
		if v.private {
			conflict++
			continue
		}
		public = append(public, v)
	}
	return public, conflict
}

func report(all []*visit, files int) map[string]any {
	for _, v := range all {
		v.summarize()
	}
	public, conflict := publicVisits(all)
	var confirmed, early []*visit
	for _, v := range public {
		if v.day < "2026.09.25" { // First repository commit (aec55cb7).
			early = append(early, v)
		}
		if v.nonPrivate {
			confirmed = append(confirmed, v)
		}
	}
	return map[string]any{
		"files": files, "excludedPrivateFlag": conflict,
		"columns":                 []string{"events", "visits", "entryDays", "instances", "maxEventsPerVisit"},
		"quickStartColumns":       []string{"priorRank", "retainedPredecessorsPassed", "leftAfterSeconds", "startedAfterSeconds"},
		"all":                     aggregate(all),
		"public":                  aggregate(public),
		"publicWithFlag":          aggregate(confirmed),
		"publicBeforeFirstCommit": aggregate(early),
	}
}

func readVisits(root string) ([]*visit, int) {
	paths, err := filepath.Glob(filepath.Join(root, "output_log_*.txt"))
	if err != nil || len(paths) == 0 {
		panic("no log files")
	}
	var all []*visit
	for _, name := range paths {
		file, err := os.Open(name)
		if err != nil {
			panic("unreadable input")
		}
		visits, err := scan(file)
		file.Close()
		if err != nil {
			panic("unreadable input or unrecognized visit")
		}
		all = append(all, visits...)
	}
	return all, len(paths)
}

func main() {
	if len(os.Args) != 2 {
		panic("usage: rooms <VRC log directory>")
	}
	all, files := readVisits(os.Args[1])
	if err := json.NewEncoder(os.Stdout).Encode(report(all, files)); err != nil {
		fmt.Fprintln(os.Stderr, "output failed")
		os.Exit(1)
	}
}
