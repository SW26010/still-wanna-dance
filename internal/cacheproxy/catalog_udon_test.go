package cacheproxy

import (
	"context"
	"strings"
	"testing"
)

func TestCatalogReplacesLegacyMetadataOnlyAtSameOrNewerRevision(t *testing.T) {
	s, _ := setup(t, nil)
	ctx := t.Context()
	key := strings.Repeat("a", 32)
	oldName, newName := "legacy", "canonical"
	c := testCandidate("20261001000000", CatalogSong{ID: 42, Name: &oldName, MD5: key})
	if err := s.Store.seedTestCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.db.Exec("UPDATE catalog_state SET source='legacy'"); err != nil {
		t.Fatal(err)
	}
	c.Songs = []CatalogSong{{ID: 42, Name: &newName}, {ID: 43}}
	c.Revision = "20260930000000"
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	status, err := s.Store.CatalogStatus(ctx)
	if err != nil || status.Source != "legacy" || status.Revision != "20261001000000" {
		t.Fatal(status, err)
	}
	c.Revision = status.Revision
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	status, err = s.Store.CatalogStatus(ctx)
	if err != nil || status.Source != UdonCatalogURL {
		t.Fatal(status, err)
	}
	var name string
	if err := s.Store.db.QueryRow("SELECT name FROM songs WHERE id=42").Scan(&name); err != nil || name != newName {
		t.Fatal(name, err)
	}
	assertSongResource(t, s, "42", key)
}

func TestSongURLCommitOrderSurvivesCatalogRefresh(t *testing.T) {
	s, _ := setup(t, nil)
	ctx := context.Background()

	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	c := Catalog{Revision: "20261001000000", Songs: []CatalogSong{{ID: 42}}}
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	o := PlaybackObservation{SongID: 42, Node: "cf", URL: "https://play.udon.dance/files/1/42-new.mp4?e=" + b + "&s=24"}
	if err := s.ObserveSongURL(ctx, o); err != nil {
		t.Fatal(err)
	}
	late := o
	late.Node = "nya"
	late.URL = strings.Replace(o.URL, b, a, 1)
	if err := s.ObserveSongURL(ctx, late); err != nil {
		t.Fatal(err)
	}
	c.Revision = "20261002000000"
	if err := s.Store.SyncCatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.recordSongVideo(ctx, "42", video{key: a}); err != nil {
		t.Fatal(err)
	}
	assertSongResource(t, s, "42", a)
	var n int
	if err := s.Store.db.QueryRow("SELECT COUNT(*) FROM media_urls").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
