package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/vrclog"
)

func TestVisitBoundariesAndPublicSample(t *testing.T) {
	const enter = "[Behaviour] Entering Room: WannaDance example\n[Behaviour] Joining wrld_fixture:1~region(test)\n2026.08.15 10:00:00 [Behaviour] Successfully joined room\n"
	log := enter + "[VideoQueueManager] privateInstance = True\n" +
		enter + "[VideoQueueManager] privateInstance = False\n[Behaviour] OnLeftRoom\n[VideoQueueManager] privateInstance = True\n" +
		strings.Replace(enter, "~region", "~group(example)~region", 1) +
		strings.Replace(enter, "2026.08.15", "2026.09.25", 1) +
		"[Behaviour] Entering Room: WannaDanceOther\n2026.09.25 10:30:00 [Behaviour] Successfully joined room\n"
	visits, err := scan(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	data := report(visits, 1)
	for k, want := range map[string]int{"all": 4, "public": 2, "publicWithFlag": 1, "publicBeforeFirstCommit": 1} {
		got := data[k].(map[string]any)["counts"].(map[string][5]int)["visits"][0]
		if got != want {
			t.Errorf("%s visits = %d, want %d", k, got, want)
		}
	}
	buf, err := json.Marshal(data)
	if err != nil || strings.Contains(string(buf), "fixture") || strings.Contains(string(buf), "2026.") || data["excludedPrivateFlag"] != 1 {
		t.Fatal("unexpected disclosure or private flag count")
	}
}

func TestPlaybackResolutionProtocols(t *testing.T) {
	const event = "[Video Playback] Attempting to resolve URL "
	const load = "[String Download] Attempting to load String from URL "
	const enter = "[Behaviour] Entering Room: WannaDance\n2026.08.15 10:00:00 [Behaviour] Successfully joined room\n"
	const retry = event + "'http://api.udon.dance/Api/Songs/play?id=42&node=cf'\n"
	log := retry + enter + retry + retry +
		event + "'http://api.udon.dance/Api/Songs/play?id=7'\n" +
		event + "'https://API.UDON.DANCE/Api/Songs/play?node=nya&id=42'\n" +
		event + "'https://other.example/Api/Songs/play?id=42'\n" +
		event + "'http://api.udon.dance/Api/Songs/list'\n" +
		event + "unrecognized\n" +
		"[Video Playback] URL 'http://api.udon.dance/Api/Songs/play?id=42' resolved to 'https://other.example/file'\n" +
		load + "'https://api.udon.dance/Api/Songs/list'\n" +
		load + "'http://api.udon.dance/Api/Songs/list'\n" +
		load + "'https://other.example/Api/Songs/list'\n" +
		"[String Download] A web request exception occurred while loading string from URL 'https://api.udon.dance/Api/Songs/list'\n" +
		"[Behaviour] OnLeftRoom\n" + retry
	visits, err := scan(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	counts := report(visits, 1)["all"].(map[string]any)["counts"].(map[string][5]int)
	for key, want := range map[string]int{
		"resolveAttempts": 7, "resolvePlayHTTP": 3, "resolvePlayHTTPS": 1,
		"resolveOtherHTTP": 1, "resolveOtherHTTPS": 1, "resolveUnknown": 1,
		"resolvePlayNoNode": 1, "resolvePlayCF": 2, "resolvePlayNYA": 1,
		"catalogHTTP": 1, "catalogHTTPS": 1, "httpPlayWithHTTPSCatalog": 1,
	} {
		if got := counts[key][0]; got != want {
			t.Errorf("%s = %d, want %d", key, got, want)
		}
	}
}

func TestPreviewAndRoomClock(t *testing.T) {
	v := &visit{count: map[string]int{}}
	send := func(sec int64, kind string, song int64, owner *bool, target float64, current string) {
		t.Helper()
		p := &vrclog.PlaybackEvent{At: time.Unix(sec, 0), Kind: kind, SongID: song, Owner: owner, Position: target}
		if err := v.observe(vrclog.Event{Playback: p}, "current time = "+current); err != nil {
			t.Fatal(err)
		}
	}
	follower := false
	send(0, "room-route", 1, nil, 0, "")
	send(1, "start", 1, &follower, 0, "")
	send(2, "room-sync", 0, nil, 18, "0.0")
	send(4, "preview", 2, nil, 0, "")
	send(6, "start", 2, nil, 0, "")
	send(6, "start", 2, nil, 0, "")
	send(7, "local-sync", 0, nil, 35, "1.0")
	// StopVideo can lack a song ID. The preview ends, but playback and
	// its synchronization, later previews and named end still belong to A.
	send(7, "stop", 0, nil, 0, "")
	send(7, "end", 2, nil, 0, "")
	send(8, "room-sync", 0, nil, 26, "24.5")
	send(9, "room-sync", 0, nil, 27, "25.5")
	send(10, "preview", 5, nil, 0, "")
	send(13, "start", 5, nil, 0, "")
	send(14, "preview", 3, nil, 0, "")
	send(15, "stop", 3, nil, 0, "")
	send(17, "start", 3, nil, 0, "")
	send(20, "room-end", 1, nil, 0, "")
	send(22, "preview", 4, nil, 0, "")
	send(23, "room-route", 4, nil, 0, "")
	send(24, "start", 4, &follower, 0, "")
	v.summarize()
	for k, want := range map[string]int{
		"roomStarts": 2, "preview": 4, "previewStart": 2, "overlapRequests": 3,
		"overlap": 2, "overlapWithEnd": 2, "roomStartsWithPreview": 1, "forward1": 1, "forward5": 0,
		"ignoredAnonymousStops": 1, "ignoredNamedEnds": 0,
	} {
		if v.count[k] != want {
			t.Errorf("%s = %d, want %d", k, v.count[k], want)
		}
	}
	if !slices.Equal(v.plays[0].previews, []preview{{2, 6, 2}, {5, 13, 3}}) {
		t.Error("preview identity or delay mismatch")
	}
}

func TestSameSongPreviewEndNeedsRoomConfirmation(t *testing.T) {
	v := &visit{count: map[string]int{}}
	for i, kind := range []string{"room-route", "start", "room-sync", "preview", "end", "room-end"} {
		p := &vrclog.PlaybackEvent{At: time.Unix(int64(i), 0), Kind: kind, SongID: 1}
		if err := v.observe(vrclog.Event{Playback: p}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.plays) != 1 || v.plays[0].end != 5 || v.active != nil || v.count["ignoredNamedEnds"] != 1 {
		t.Fatal("a local callback ended room playback before its confirmed end")
	}
}

func TestRoomStopStillTerminatesObservation(t *testing.T) {
	for _, kind := range []string{"stop", "room-stop", "room-stop-request", "room-end"} {
		t.Run(kind, func(t *testing.T) {
			v := &visit{count: map[string]int{}}
			send := func(k string, song int64) {
				p := &vrclog.PlaybackEvent{At: time.Unix(1, 0), Kind: k, SongID: song}
				if err := v.observe(vrclog.Event{Playback: p}, ""); err != nil {
					t.Fatal(err)
				}
			}
			send("room-route", 1)
			send("start", 1)
			send("room-sync", 0)
			if kind != "stop" {
				send("preview", 2)
			}
			send(kind, 0)
			if v.active != nil {
				t.Fatal("room playback still counted after stop")
			}
		})
	}
}

func TestQueueMovement(t *testing.T) {
	for _, tt := range []struct {
		name                string
		orders              [][]int64
		wantPass, wantStart int
	}{
		{"pass", [][]int64{{1, 2, 3}, {3, 1, 2}, {1, 2}}, 1, 1},
		{"predecessors leave", [][]int64{{1, 2, 3}, {3}, {}}, 0, 1},
		{"reentry", [][]int64{{1, 3}, {3, 1}, {1}, {1, 3}}, 1, 0},
		{"duplicate", [][]int64{{1, 3, 3}, {3, 1}, {1}}, 0, 0},
		{"ambiguous while waiting", [][]int64{{1, 3}, {3, 1}, {3, 3, 1}, {}}, 1, 0},
		{"external", [][]int64{{1, -1}, {-1, 1}, {1}}, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := &visit{count: map[string]int{}, plays: []*play{{id: 3, selected: 2, start: 5}}}
			for i, ids := range tt.orders {
				v.queue = append(v.queue, snapshot{int64(i), ids})
			}
			v.summarize()
			if v.count["passToHead"] != tt.wantPass || len(v.quickStarts) != tt.wantStart {
				t.Errorf("counts = %v, starts = %v", v.count, v.quickStarts)
			}
		})
	}
}

func TestLastSnapshotPerSecond(t *testing.T) {
	v := &visit{count: map[string]int{}}
	for i, ids := range [][]int64{{1, 2}, {2, 1}, {1, 2}, {2}} {
		at := fmt.Sprintf("2026.05.01 10:00:%02d", []int{0, 5, 5, 10}[i])
		e := vrclog.Event{}
		for _, id := range ids {
			e.Songs = append(e.Songs, vrclog.Song{ID: id})
		}
		if err := v.observe(e, at); err != nil {
			t.Fatal(err)
		}
	}
	start := v.queue[0].at
	v.plays = []*play{{id: 9, start: start, end: start + 15}}
	v.summarize()
	if v.count["snapshots"] != 4 || v.count["passToHead"] != 0 || v.count["advancedWhilePlaying"] != 1 || v.count["playingAndTwoQueued"] != 1 {
		t.Fatalf("counts = %v", v.count)
	}
}
