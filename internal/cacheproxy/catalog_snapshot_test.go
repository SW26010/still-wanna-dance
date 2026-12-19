package cacheproxy

import (
	"context"

	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogSampleSongUsesCurrentAcceptedMembers(t *testing.T) {
	s, _ := setup(t, nil)
	ctx := t.Context()
	if id, err := s.Store.CatalogSampleSong(ctx, 0); err != nil || id != 0 {
		t.Fatal("empty catalog returned a sample", id, err)
	}
	if err := s.Store.SyncCatalog(ctx, testCandidate("20261031000000", CatalogSong{ID: 10}, CatalogSong{ID: 20})); err != nil {
		t.Fatal(err)
	}
	if id, err := s.Store.CatalogSampleSong(ctx, 0); err != nil || id != 10 {
		t.Fatal("sample is not a current member", id, err)
	}
	if id, err := s.Store.CatalogSampleSong(ctx, 10); err != nil || id != 20 {
		t.Fatal("sample did not advance", id, err)
	}
	if id, err := s.Store.CatalogSampleSong(ctx, 20); err != nil || id != 10 {
		t.Fatal("sample did not wrap", id, err)
	}
	if err := s.Store.SyncCatalog(ctx, testCandidate("20261101000000", CatalogSong{ID: 20})); err != nil {
		t.Fatal(err)
	}
	if id, err := s.Store.CatalogSampleSong(ctx, 10); err != nil || id != 20 {
		t.Fatal("sample followed a removed historical song", id, err)
	}
}

func TestStoreCatalogInspectionKeepsConcurrentSnapshotsCoherent(t *testing.T) {
	s, cfg := setup(t, nil)
	key := strings.Repeat("a", 32)
	writeTestFile(t, cfg.videoFile(key), "existing video")
	for id := 1; id <= 30; id++ {
		if err := s.Store.recordMediaSize(t.Context(), key, 0); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.recordSongMapping(t.Context(), fmt.Sprint(id), key, s.Store.log); err != nil {
			t.Fatal(err)
		}
	}
	candidate := func(id int64) Catalog {
		return testCandidate(fmt.Sprintf("202610290000%02d", id), CatalogSong{ID: id})
	}
	if err := s.Store.SyncCatalog(t.Context(), candidate(1)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for id := int64(2); id <= 30; id++ {
			if err := s.Store.SyncCatalog(t.Context(), candidate(id)); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	defer func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for range 50 {
		v, err := s.Store.InspectLocalCatalog(t.Context(), cfg.VideoDir)
		if err != nil || len(v.Songs) != 1 {
			t.Fatal(v, err)
		}
		id := v.Songs[0].ID
		if v.Status.Revision != candidate(id).Revision || !v.Current[fmt.Sprint(id)] || v.Files.References[fmt.Sprint(id)] != key || !v.Files.Present[key] {
			t.Fatal("coverage mixed members, mappings or watermark across commits", v)
		}
	}
}

func TestStoreCatalogSyncSurvivesActiveEngineVideoFailure(t *testing.T) {
	s, cfg := setup(t, nil)
	s.storageError(os.ErrNotExist) // Inject a video I/O fault without damaging the database.
	candidate := testCandidate("20261029000000", CatalogSong{ID: 1})
	if err := s.Store.SyncCatalog(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "offline-videos")
	v, err := s.Store.InspectLocalCatalog(t.Context(), missing)
	if !os.IsNotExist(err) || v.Status.Revision != candidate.Revision || len(v.Songs) != 1 {
		t.Fatal("video error lost metadata or was reported as missing files", v, err)
	}
	if s.Store.Error() != nil || s.StorageError() == nil {
		t.Fatal("database and engine faults were conflated")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("inspection created video directory", err)
	}
	if _, err := s.Store.InspectLocalCatalog(t.Context(), cfg.VideoDir); err != nil {
		t.Fatal(err)
	}
	if s.StorageError() == nil {
		t.Fatal("inspection cleared the engine failure")
	}
}

func TestCatalogVersionAndMembersSurviveRestart(t *testing.T) {
	s, cfg := setup(t, nil)
	ctx := context.Background()
	if err := s.Store.SyncCatalog(ctx, testCandidate("20261001000000", CatalogSong{ID: 1})); err != nil {
		t.Fatal(err)
	}
	before, err := s.Store.CatalogStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopenFixtureStore(t, &cfg)
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.Store.CatalogStatus(ctx)
	if err != nil || after.Revision != before.Revision {
		t.Fatal(before, after, err)
	}
	local, release, err := reopened.ReadLocalCatalog(ctx)
	defer release()
	if err != nil || !local.Current["1"] || len(local.Songs) != 1 {
		t.Fatal(local, err)
	}
}

func TestLoadCatalogStatusRejectsMissingTrackingSchema(t *testing.T) {
	s, cfg := setup(t, nil)
	ctx := context.Background()
	c := testCandidate("20261001000000", CatalogSong{ID: 1})
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.usage.db.Exec("DROP TABLE catalog_state"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCatalogStatus(ctx, cfg.Store.path)
	if err == nil {
		t.Fatal(got, err)
	}
}
