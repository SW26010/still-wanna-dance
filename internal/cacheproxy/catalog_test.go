package cacheproxy

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestCatalogProtocolSampleAndAtomicRoundTrip(t *testing.T) {
	c, err := ParseCatalog([]byte(catalogSample))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := setup(t, nil)
	ctx := context.Background()
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	var name, artist, group, tags, shader string
	var volume, start, end float64
	var flip, width int
	err = s.Store.usage.db.QueryRow("SELECT name,artist,groupName,volume,start,end,flip,double_width,tag,shader_motion FROM songs WHERE id=90000").Scan(&name, &artist, &group, &volume, &start, &end, &flip, &width, &tags, &shader)
	if err != nil {
		t.Fatal(err)
	}
	if name != "测试" || artist != "测试" || group != "Hide" || volume != 1 || start != 0 || end != 8 || flip != 1 || width != 0 || tags != "[]" || shader != "[]" {
		t.Fatal(name, artist, group, volume, start, end, flip, width, tags, shader)
	}
	// Same normalized data despite object formatting is a duplicate, not a write.
	var generic any
	if err := json.Unmarshal([]byte(catalogSample), &generic); err != nil {
		t.Fatal(err)
	}
	formatted, _ := json.MarshalIndent(generic, "", "  ")
	duplicate, err := ParseCatalog(formatted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.usage.db.Exec("CREATE TRIGGER forbid_song_update BEFORE UPDATE ON songs BEGIN SELECT RAISE(ABORT,'duplicate wrote'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SyncCatalog(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
}

func testCandidate(revision string, songs ...CatalogSong) Catalog {
	return Catalog{Revision: revision, Songs: songs}
}

func TestCatalogUpdatesPreserveUsageResourcesAndAbsentSongs(t *testing.T) {
	s, _ := setup(t, nil)
	ctx := context.Background()
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	name := "old"
	c := testCandidate("20261001000000", CatalogSong{ID: 1, MD5: a, Name: &name}, CatalogSong{ID: 2, MD5: a})
	if err := s.Store.seedTestCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVideo(ctx, video{key: a, size: 100, path: "/known"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.usage.write([]usageEvent{{songID: "1", at: time.Now().UnixMilli(), summaryOnly: true}}); err != nil {
		t.Fatal(err)
	}
	name = "new"
	c = testCandidate("20261002000000", CatalogSong{ID: 1, MD5: b, Name: &name})
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	assertSongResource(t, s, "1", a)
	assertSongResource(t, s, "2", a)
	var count, size int
	var got string
	if err := s.Store.usage.db.QueryRow("SELECT name FROM songs WHERE id=1").Scan(&got); err != nil || got != "new" {
		t.Fatal(got, err)
	}
	if err := s.Store.usage.db.QueryRow("SELECT demand_count FROM song_usage WHERE song_id=1").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := s.Store.usage.db.QueryRow("SELECT byte_size FROM media WHERE md5=?", a).Scan(&size); err != nil || size != 100 {
		t.Fatal(size, err)
	}
	if err := s.Store.usage.db.QueryRow("SELECT count(*) FROM song_media WHERE song_id=1").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	// No historical mapping or redundant authoritative column remains.
	if err := s.Store.usage.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('video_versions','current_videos','song_videos','resource_usage')").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	for _, query := range []string{"INSERT INTO song_media VALUES (999,'" + a + "')", "INSERT INTO media(md5) VALUES (NULL)", "UPDATE songs SET flip=2 WHERE id=1", "UPDATE songs SET tag='{}' WHERE id=1"} {
		if _, err := s.Store.usage.db.Exec(query); err == nil {
			t.Fatal("constraint not enforced", query)
		}
	}
}

var catalogCancelSequence atomic.Uint64

func TestCatalogRollbackAndWatermark(t *testing.T) {
	writeCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelFunc := fmt.Sprintf("swd_test_cancel_catalog_%d", catalogCancelSequence.Add(1))
	if err := sqlite.RegisterScalarFunction(cancelFunc, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		cancel()
		return int64(1), nil
	}); err != nil {
		t.Fatal(err)
	}
	s, _ := setup(t, nil)
	ctx := t.Context()
	md5 := strings.Repeat("a", 32)
	before, after := "original", "updated"
	first := testCandidate("20261001000000", CatalogSong{ID: 1, MD5: md5, Name: &before})
	next := testCandidate("20261002000000", CatalogSong{ID: 1, Name: &after})
	// Exercise full batches and a short final batch in the same transaction.
	for id := int64(2); id <= 65; id++ {
		name := fmt.Sprintf("song %d", id)
		next.Songs = append(next.Songs, CatalogSong{ID: id, Name: &name})
	}
	if err := s.Store.seedTestCatalog(ctx, first); err != nil {
		t.Fatal(err)
	}
	db := s.Store.usage.db
	check := func(want Catalog) {
		t.Helper()
		got, release, err := s.ReadLocalCatalog(ctx)
		defer release()
		if err != nil || got.Status.Revision != want.Revision || len(got.Songs) != len(want.Songs) {
			t.Fatalf("revision=%q members=%d err=%v", got.Status.Revision, len(got.Songs), err)
		}
		for i, song := range got.Songs {
			if song.ID != want.Songs[i].ID || song.Name == nil || *song.Name != *want.Songs[i].Name {
				t.Fatalf("unexpected catalog entry at %d: %+v", i, song)
			}
		}
		if got.Songs[0].MD5 != md5 {
			t.Fatal("lost existing media mapping")
		}
	}
	updated := s.Store.MetadataUpdatedAt()
	if _, err := db.Exec("CREATE TRIGGER reject_song BEFORE INSERT ON songs WHEN NEW.id=65 BEGIN SELECT RAISE(ABORT,'injected failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SyncCatalog(ctx, next); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("expected final song to abort the transaction, got %v", err)
	}
	check(first)
	if _, err := db.Exec("DROP TRIGGER reject_song"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER cancel_members AFTER INSERT ON catalog_members WHEN NEW.song_id=64 BEGIN SELECT " + cancelFunc + "(); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SyncCatalog(writeCtx, next); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled catalog write, got %v", err)
	}
	check(first)
	if !s.Store.MetadataUpdatedAt().Equal(updated) {
		t.Fatal("rolled-back writes published a metadata update")
	}
	if _, err := db.Exec("DROP TRIGGER cancel_members"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SyncCatalog(ctx, next); err != nil {
		t.Fatal(err)
	}
	check(next)
	if err := s.Store.SyncCatalog(ctx, first); err != nil {
		t.Fatal(err)
	}
	check(next)
}

func TestCatalogConcurrentOrderingAndPlaybackFill(t *testing.T) {
	s, _ := setup(t, nil)
	ctx := context.Background()
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	if err := s.recordVideo(ctx, video{key: a, size: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.recordSongVideo(ctx, "1", video{key: a}); err != nil {
		t.Fatal(err)
	}
	if err := s.recordVideo(ctx, video{key: b, size: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.recordSongVideo(ctx, "1", video{key: b}); err != nil {
		t.Fatal(err)
	}
	assertSongResource(t, s, "1", a)
	old := testCandidate("20261001000000", CatalogSong{ID: 1, MD5: a})
	newer := testCandidate("20261002000000", CatalogSong{ID: 1, MD5: b})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = s.Store.SyncCatalog(ctx, old) }()
	go func() {
		defer wg.Done()
		if err := s.Store.SyncCatalog(ctx, newer); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	assertSongResource(t, s, "1", a)
	// Simulate an older fetch finishing after the new version has committed.
	if err := s.Store.SyncCatalog(ctx, old); err != nil {
		t.Fatal(err)
	}
	if status, err := s.Store.CatalogStatus(ctx); err != nil || status.Revision != newer.Revision {
		t.Fatal(status, err)
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := s.recordSongVideo(ctx, "1", video{key: a}); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := s.Store.SyncCatalog(ctx, newer); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	assertSongResource(t, s, "1", a)
}

func TestOldStoreRejectedWithoutAnyFileChanges(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "storage.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("PRAGMA user_version=2; CREATE TABLE songs(id TEXT PRIMARY KEY,title TEXT); INSERT INTO songs VALUES ('1','preserve')")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(root, "videos", strings.Repeat("a", 32)+".mp4")
	partial := filepath.Join(root, "tmp", "preserve.part")
	writeTestFile(t, videoPath, "video")
	writeTestFile(t, partial, "partial")
	before := map[string][]byte{}
	for _, p := range []string{dbPath, videoPath, partial} {
		before[p], err = os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
	}
	if store, err := OpenStore(storagePath(root)); err == nil {
		store.Close()
		t.Fatal("opened old store")
	}
	if _, err := DeleteCacheOffline(context.Background(), fixtureLibrary(root), []CacheSelection{{Key: strings.Repeat("a", 32)}}); err == nil {
		t.Fatal("old store deletion accepted")
	}
	if _, err := ReadRecentRequests(context.Background(), storagePath(root), 10); err == nil {
		t.Fatal("old store recent read accepted")
	}
	for p, want := range before {
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("old data modified", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "verification.sqlite")); !os.IsNotExist(err) {
		t.Fatal("created verification database", err)
	}
}
