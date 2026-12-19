package console

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/cacheproxy"
)

func TestCoverageRecomputesFromDatabaseWhenRemoteFails(t *testing.T) {
	c := testConsole(t)
	if err := c.editor.save(c.settings); err != nil {
		t.Fatal(err)
	}
	initializeTestLibrary(t, c)
	if err := os.MkdirAll(filepath.Join(testStorageRoot(c.settings), "videos"), 0700); err != nil {
		t.Fatal(err)
	}
	// a is shared by two songs, b is an old version, c is missing, d truncated.
	for _, ch := range []string{"a", "b", "c", "d"} {
		key := strings.Repeat(ch, 32)
		if ch != "c" {
			body := "test"
			if ch == "d" {
				body = "x"
			}
			if err := os.WriteFile(filepath.Join(testStorageRoot(c.settings), "videos", key+".mp4"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := c.seedTestMappings(t.Context(), []cacheproxy.CatalogSong{{ID: 1, MD5: strings.Repeat("a", 32)}, {ID: 2, MD5: strings.Repeat("a", 32)}, {ID: 3, MD5: strings.Repeat("e", 32)}, {ID: 4, MD5: strings.Repeat("c", 32)}, {ID: 5, MD5: strings.Repeat("d", 32)}}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var fail atomic.Bool
	var timeout atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if timeout.Load() {
			<-r.Context().Done()
			return
		}
		if fail.Load() {
			http.Error(w, "offline", 503)
			return
		}
		fmt.Fprint(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[{"id":1},{"id":2,"disable_public":true},{"id":3},{"id":4},{"id":5}]}]}}`)
	}))
	defer api.Close()
	c.catalogURL, c.client.Transport = api.URL, http.DefaultTransport
	c.startInventoryScan()
	v := waitInventory(t, c)
	if v.Error != "" || !v.CoverageKnown || v.TotalSongs != 5 || v.CoveredSongs != 3 || calls.Load() != 1 {
		t.Fatalf("%+v calls=%d", v, calls.Load())
	}
	// A restart must retain the coverage, and a failed refresh must not turn it into zero.
	reopened, err := newConsoleWithWorkForTest(t, c.configPath, c.address)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.localInventory(); got.CoveredSongs != 3 || !got.CoverageKnown {
		t.Fatalf("lost snapshot: %+v", got)
	}
	fail.Store(true)
	if err := os.Remove(filepath.Join(testStorageRoot(c.settings), "videos", strings.Repeat("a", 32)+".mp4")); err != nil {
		t.Fatal(err)
	}
	c.startInventoryScan()
	after := waitInventory(t, c)
	if after.Error != "" || after.CoveredSongs != 1 || !after.Updated.After(v.Updated) || !after.CoverageKnown {
		t.Fatalf("did not recompute local coverage: %+v", after)
	}
	if warning := c.metadata.CatalogError(); !strings.Contains(warning, "503") {
		t.Fatal("current sync result lost the HTTP failure", warning)
	}
	timeout.Store(true)
	c.client.Timeout = 20 * time.Millisecond
	c.startInventoryScan()
	after = waitInventory(t, c)
	if after.Error != "" || after.CoveredSongs != 1 || !after.CoverageKnown {
		t.Fatal(after)
	}
	if warning := c.metadata.CatalogError(); warning == "" || strings.Contains(warning, "503") {
		t.Fatal("timeout did not replace the previous sync error", warning)
	}
}

func TestCoverageOnlineStillUsesDatabaseSnapshot(t *testing.T) {
	c := testConsole(t)
	cfg := fixtureCacheConfig()
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
	engine, err := cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.service = engine
	key := strings.Repeat("a", 32)
	if err := syncTestCatalog(c, engine, context.Background(), map[string]string{"1": key, "2": key}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.VideoDir, key+".mp4"), []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[{"id":1}]}]}}`)
	}))
	defer api.Close()
	c.catalogURL, c.client.Transport = api.URL, http.DefaultTransport
	c.startInventoryScan()
	v := waitInventory(t, c)
	// ID 2 remains in the library but no longer belongs to the accepted catalog.
	if v.Error != "" || v.TotalSongs != 1 || v.CoveredSongs != 1 || v.CatalogRevision != "20261001000000" {
		t.Fatal(v)
	}
}

func TestCoverageSeedIsUnknownAndUnresolvedMembersStayInDenominator(t *testing.T) {
	c := testConsoleWithSeed(t, true)
	cfg := fixtureCacheConfig()
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
	engine, err := cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.service = engine
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "offline", 503) }))
	defer api.Close()
	c.catalogURL, c.client.Transport = api.URL, http.DefaultTransport
	var seeded Inventory
	c.addInventoryCoverage(t.Context(), &seeded)
	if seeded.CoverageKnown || seeded.TotalSongs != 0 || seeded.Error == "" || !strings.Contains(c.metadata.CatalogError(), "503") {
		t.Fatal(seeded)
	}
	key := strings.Repeat("a", 32)
	if err := c.seedTestCatalog(t.Context(), cacheproxy.Catalog{Revision: "20261028000000", Songs: []cacheproxy.CatalogSong{{ID: 9000001, MD5: key}, {ID: 9000002, MD5: key}}}); err != nil {
		t.Fatal(err)
	}
	if err := engine.Store.SyncCatalog(t.Context(), cacheproxy.Catalog{Revision: "20261029000000", Songs: []cacheproxy.CatalogSong{{ID: 9000002}, {ID: 9000003}, {ID: 9000004}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.VideoDir, key+".mp4"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	var current Inventory
	c.addInventoryCoverage(t.Context(), &current)
	if current.Error != "" || !current.CoverageKnown || current.TotalSongs != 3 || current.CoveredSongs != 1 || current.UnresolvedSongs != 2 || !strings.Contains(c.metadata.CatalogError(), "503") {
		t.Fatal(current)
	}
}
