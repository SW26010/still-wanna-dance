package cacheproxy

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestPlaybackOutOfOrderResolversKeepSongIdentity(t *testing.T) {
	const api = "http://api.udon.dance/Api/Songs/play?id="
	const old, next = "previous song", "new song"
	songs := map[string]string{"1": old, "2": next}
	waiting, release := make(chan struct{}), make(chan struct{})
	start := sync.OnceFunc(func() { close(waiting) })
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	s, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("e") == videoKey(old) {
			start()
			select {
			case <-release:
				serveFixtureContent(w, r, old)
			case <-r.Context().Done():
			}
			return
		}
		serveFixtureContent(w, r, next)
	}, func(cfg *Config) {
		cfg.ResolvePlayback = func(_ context.Context, id string) (string, error) {
			return videoURL(songs[id]), nil
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	probe := map[string]string{"User-Agent": "Mozilla/5.0"}
	player := map[string]string{"User-Agent": "NSPlayer/12", "Range": "bytes=0-"}
	// The first probe finishes after the second song is already streaming.
	// Each subsequent player request must still read the ID in its own URL.
	late := make(chan *responseRecorder, 1)
	go func() { late <- requestContext(ctx, s, "GET", api+"1", probe) }()
	receiveDemandEvent(t, waiting)
	assertResponse(t, requestContext(ctx, s, "GET", api+"2", probe), 200, next)
	assertResponse(t, requestContext(ctx, s, "GET", api+"2", player), 206, next)
	unblock()
	assertResponse(t, receiveDemandEvent(t, late), 200, old)
	assertResponse(t, requestContext(ctx, s, "GET", api+"1", player), 206, old)
	player["Range"] = "bytes=2-"
	assertResponse(t, requestContext(ctx, s, "GET", api+"2", player), 206, next[2:])
}

func assertPlaybackSong(t *testing.T, s *Server, id, body string) {
	t.Helper()
	v := parsedVideo(t, s, body)
	var key string
	if err := s.Store.usage.db.QueryRow(`SELECT md5 FROM song_media WHERE song_id=?`, id).Scan(&key); err != nil || key != v.key {
		t.Fatalf("song %s: key=%s error=%v", id, key, err)
	}
	var count int
	if err := s.Store.usage.db.QueryRow(`SELECT COUNT(*) FROM song_media WHERE song_id=? AND md5=?`, id, v.key).Scan(&count); err != nil || count != 1 {
		t.Fatalf("missing song resource reference: %d %v", count, err)
	}
}
