package console

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamstate"
)

func monitorSongBody(revision, name string) string {
	return fmt.Sprintf(`{"time":%q,"groups":{"contents":[{"songInfos":[{"id":1,"name":%q,"artist":"artist"}]}]}}`, revision, name)
}

func monitorSong(revision, name string) upstreamstate.CatalogResponse {
	response, _ := upstreamcheck.ParseCatalogResponse([]byte(monitorSongBody(revision, name)))
	return response
}

func monitorNames(revision, name string) upstreamstate.CatalogResponse {
	response, _ := upstreamcheck.ParseCatalogResponse([]byte(fmt.Sprintf(`{"time":%q,"groups":{"contents":[{"songInfos":[{"id":1,"name":%q},{"id":2,"name":"new song"}]}]}}`, revision, name)))
	return response
}

func TestMonitorCommitsUdonMetadataWithoutMedia(t *testing.T) {
	c := testConsole(t)
	ctx := t.Context()
	newer := monitorNames("20261003000000", "canonical")
	if ok, err := c.syncCatalog(ctx, newer); !ok || err != nil {
		t.Fatal(ok, err)
	}
	status, err := c.store.CatalogStatus(ctx)
	if err != nil || status.Source != catalogmeta.UdonURL || status.Revision != "20261003000000" {
		t.Fatal(status, err)
	}
	media, err := c.store.KnownMedia(ctx)
	if err != nil || len(media) != 0 {
		t.Fatal("catalog created media", len(media), err)
	}
}

func TestMonitorCatalogUsesCurrentStorageAfterSwitch(t *testing.T) {
	c := testConsole(t)
	ctx := context.Background()
	c.syncCatalog(ctx, monitorSong("20261001000000", "original"))
	oldRoot := testStorageRoot(c.settings)
	next := c.settings
	setTestLibraryPaths(&next, filepath.Join(t.TempDir(), "replacement"))
	created, err := cacheproxy.CreateStore(libraryPaths(next).DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.editor.save(next); err != nil {
		t.Fatal(err)
	}
	c = restartTestConsole(t, c)
	c.syncCatalog(ctx, monitorSong("20261002000000", "replacement"))
	for root, want := range map[string]string{oldRoot: "original", testStorageRoot(c.settings): "replacement"} {
		db, err := sql.Open("sqlite", filepath.Join(root, "storage.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		var got string
		err = db.QueryRow("SELECT name FROM songs WHERE id=1").Scan(&got)
		db.Close()
		if err != nil || got != want {
			t.Fatalf("%s: name=%q, error=%v", root, got, err)
		}
	}
}

func TestMonitorCatalogCanceledOrClosingDoesNotOpenStorage(t *testing.T) {
	for _, closing := range []bool{false, true} {
		c := testConsole(t)
		ctx, cancel := context.WithCancel(context.Background())
		if closing {
			c.closing = true
		} else {
			cancel()
		}
		c.syncCatalog(ctx, monitorSong("20261003000000", "name"))
		cancel()
		if c.service != nil {
			t.Fatal("opened storage for canceled/closing update")
		}
		c.closing = false
	}
}

func TestMonitorUdonUpdatesStoreWithoutStartingEngine(t *testing.T) {
	c := testConsole(t)
	c.syncCatalog(context.Background(), monitorNames("20990101000000", "canonical"))
	if c.service != nil {
		t.Fatal("Udon opened database")
	}
	if status, err := c.store.CatalogStatus(context.Background()); err != nil || status.Revision != "20990101000000" {
		t.Fatal("Udon catalog not accepted", status, err)
	}
}

func TestMonitorCatalogFailureStatus(t *testing.T) {
	c := testConsole(t)
	ctx := context.Background()
	good := monitorSong("20261002000000", "good")
	c.syncCatalog(ctx, good)
	before := c.localInventory().Catalog
	conflict, _ := upstreamcheck.ParseCatalogResponse([]byte(`{}`))
	c.syncCatalog(ctx, conflict)
	after := c.localInventory().Catalog
	if c.metadata.CatalogError() == "" || after != before {
		t.Fatal(before, after)
	}
	old := monitorSong("20261001000000", "old")
	if usable, err := c.syncCatalog(ctx, old); !usable || err != nil || c.metadata.CatalogError() != "" || c.localInventory().Catalog != before {
		t.Fatal("valid older catalog should quietly retain the current catalog", usable, err)
	}
	c.syncCatalog(ctx, good)
	if c.metadata.CatalogError() != "" {
		t.Fatal("successful retry did not clear error")
	}
	c.syncCatalog(ctx, conflict)
	if c.metadata.CatalogError() == "" {
		t.Fatal("validation error not recorded")
	}
}

func TestInventoryLoadsCatalogStatusWithoutEngine(t *testing.T) {
	c := testConsole(t)
	if err := c.editor.save(c.settings); err != nil {
		t.Fatal(err)
	}
	c.syncCatalog(context.Background(), monitorSong("20261002000000", "good"))
	c.syncCatalog(context.Background(), monitorSong("20261002000000", "conflict"))
	want := c.localInventory().Catalog
	if err := c.editor.save(c.settings); err != nil {
		t.Fatal(err)
	}
	if c.service != nil || c.store == nil {
		t.Fatal("catalog save changed database/engine lifetime")
	}
	if got := c.localInventory().Catalog; got != want {
		t.Fatal(got, want)
	}
	reopened, err := newConsoleWithWorkForTest(t, c.configPath, c.address)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.localInventory().Catalog; got != want {
		t.Fatal(got, want)
	}
	if reopened.service != nil {
		t.Fatal("status read started engine")
	}
	next := c.settings
	setTestLibraryPaths(&next, t.TempDir())
	createTestDatabase(t, next.DatabasePath)
	if err := c.editor.save(next); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(next.DatabasePath); err != nil {
		t.Fatal(err)
	}
	c = restartTestConsole(t, c)
	c.inventory.Catalog = want // A stale snapshot must never supply current status.
	if got := c.localInventory(); got.Catalog.Revision != "" || got.Error == "" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(testStorageRoot(next), "storage.sqlite")); !os.IsNotExist(err) {
		t.Fatal("read created database", err)
	}
	if err := os.WriteFile(filepath.Join(testStorageRoot(next), "storage.sqlite"), []byte("invalid database"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := c.localInventory(); got.Catalog.Revision != "" || !strings.Contains(got.Error, "无法读取本地清单状态") {
		t.Fatal("database failure reused stale status", got)
	}
}
