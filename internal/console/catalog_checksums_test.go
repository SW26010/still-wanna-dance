package console

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/cacheproxy"
)

func waitMD5Batch(t *testing.T, c *Console, scan bool) {
	t.Helper()
	if err := c.startBatchMode(scan); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	done := c.batchDone
	c.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("batch stalled")
	}
	if c.batch.Failed != 0 {
		t.Fatalf("%+v", c.batch)
	}
}

func TestMD5BatchTriesSharedSongIDs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current []int
		working string
		want    string
		success bool
	}{
		{"prefer_catalog", []int{1, 2}, "2", "2", true},
		{"fallback_catalog", []int{1, 2}, "1", "2,1", true},
		{"nonmember_mapping_not_used_for_full_batch", []int{1}, "99", "1", false},
		{"all_fail", []int{1, 2}, "", "2,1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConsole(t)
			defer c.Close()
			const body = "shared resource"
			key := fmt.Sprintf("%x", md5.Sum([]byte(body)))
			var downloads atomic.Int32
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				downloads.Add(1)
				serveTestVideo(w, r, body)
			}))
			defer origin.Close()
			var mu sync.Mutex
			var attempts []string
			working := tc.working
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/catalog" {
					var entries []string
					for _, id := range tc.current {
						entries = append(entries, fmt.Sprintf(`{"id":%d}`, id))
					}
					fmt.Fprintf(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[%s]}]}}`, strings.Join(entries, ","))
					return
				}
				id := r.URL.Query().Get("id")
				mu.Lock()
				attempts = append(attempts, id)
				workingID := working
				mu.Unlock()
				if id != workingID {
					http.Error(w, "obsolete song", http.StatusNotFound)
					return
				}
				w.Header().Set("Location", fmt.Sprintf("https://play.udon.dance/files/123/999-version.mp4?e=%s&s=%d", key, len(body)))
				w.WriteHeader(http.StatusFound)
			}))
			defer api.Close()
			c.apiBase, c.catalogURL, c.client.Transport = api.URL, api.URL+"/catalog", http.DefaultTransport
			cfg := fixtureCacheConfig()
			cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
			cfg.ResolvePlayback = c.resolvePlayback
			for host := range cfg.Origins {
				cfg.Origins[host] = strings.TrimPrefix(origin.URL, "http://")
			}
			engine, err := cacheproxy.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			c.service = engine
			if err := syncTestCatalog(c, engine, context.Background(), map[string]string{"1": key, "2": key, "99": key}); err != nil {
				t.Fatal(err)
			}
			if err := c.startBatchMode(false); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			done := c.batchDone
			c.mu.Unlock()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("batch stalled")
			}
			mu.Lock()
			got := strings.Join(attempts, ",")
			mu.Unlock()
			if got != tc.want {
				t.Fatalf("resolution order=%s want=%s", got, tc.want)
			}
			b := c.batch
			total := len(tc.current)
			if b.Total != total || b.Checked != total {
				t.Fatalf("%+v", b)
			}
			if !tc.success {
				if b.Failed != total || len(b.Failures) != total || b.Downloaded != 0 || downloads.Load() != 0 {
					t.Fatalf("batch=%+v downloads=%d", b, downloads.Load())
				}
				seen := map[int64]bool{}
				for _, failure := range b.Failures {
					if seen[failure.ID] || failure.Error == "" {
						t.Fatalf("duplicate or incomplete failure: %+v", b.Failures)
					}
					seen[failure.ID] = true
				}
			} else if b.Failed != 0 || b.Downloaded != total || downloads.Load() != 1 {
				t.Fatalf("batch=%+v downloads=%d", b, downloads.Load())
			}
			if tc.name == "all_fail" {
				saved, err := readSnapshot[Batch](c, "batch-last-attempt")
				if err != nil || saved.ID != b.ID || !reflect.DeepEqual(saved.Failures, b.Failures) {
					t.Fatal("settlement did not persist the complete result", err)
				}
				mu.Lock()
				working = "1"
				mu.Unlock()
				waitMD5Batch(t, c, false)
				if c.batch.ID == b.ID || len(c.batch.Failures) != 0 || c.batch.Downloaded != total || downloads.Load() != 1 {
					t.Fatal("retry changed shared-resource settlement", c.batch)
				}
			}
		})
	}
}

func TestCatalogScanAndFillUseSinglePresenceSnapshot(t *testing.T) {
	c := testConsole(t)
	defer c.Close()
	const a = "existing content"
	const b = "missing content"
	digest := func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	var resolves, downloads, lists atomic.Int32
	var mu sync.Mutex
	mapping := map[int]string{1: a, 2: a, 3: b}
	revision := "20261001000001"
	seedTestMedia(t, c, map[int]string{1: a, 2: a, 3: b, 4: b})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		if r.URL.Query().Get("e") == digest(b) {
			serveTestVideo(w, r, b)
		} else {
			serveTestVideo(w, r, a)
		}
	}))
	defer origin.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/catalog" {
			lists.Add(1)
			var entries []string
			for id := range mapping {
				entries = append(entries, fmt.Sprintf(`{"id":%d,"name":"song"}`, id))
			}
			fmt.Fprintf(w, `{"time":%q,"groups":{"contents":[{"songInfos":[%s]}]}}`, revision, strings.Join(entries, ","))
			return
		}
		resolves.Add(1)
		body := b
		w.Header().Set("Location", fmt.Sprintf("https://play.udon.dance/files/123/999-version.mp4?e=%s&s=%d", digest(body), len(body)))
		w.WriteHeader(302)
	}))
	defer api.Close()
	c.apiBase, c.catalogURL, c.client.Transport = api.URL, api.URL+"/catalog", http.DefaultTransport
	cfg := fixtureCacheConfig()
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
	cfg.ResolvePlayback = c.resolvePlayback
	for host := range cfg.Origins {
		cfg.Origins[host] = strings.TrimPrefix(origin.URL, "http://")
	}
	engine, err := cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.service = engine
	if err := os.WriteFile(filepath.Join(cfg.VideoDir, digest(a)+".mp4"), []byte(a), 0600); err != nil {
		t.Fatal(err)
	}
	waitMD5Batch(t, c, true)
	if c.batch.Total != 3 || c.batch.Hits != 2 || c.batch.Missing != 1 || resolves.Load() != 0 || downloads.Load() != 0 {
		t.Fatalf("batch=%+v resolves=%d downloads=%d", c.batch, resolves.Load(), downloads.Load())
	}
	// A fresh catalog retains old records but replaces the current task scope.
	mu.Lock()
	mapping = map[int]string{2: b, 4: b}
	revision = "20261001000002"
	mu.Unlock()
	waitMD5Batch(t, c, false)
	if c.batch.Total != 2 || c.batch.Hits != 1 || c.batch.Downloaded != 1 || resolves.Load() != 1 || downloads.Load() != 1 {
		t.Fatalf("batch=%+v resolves=%d downloads=%d", c.batch, resolves.Load(), downloads.Load())
	}
	waitMD5Batch(t, c, false)
	// Initial snapshot, version check plus full update, then one unchanged check.
	if c.batch.Hits != 2 || resolves.Load() != 1 || lists.Load() != 4 {
		t.Fatalf("batch=%+v resolves=%d lists=%d", c.batch, resolves.Load(), lists.Load())
	}
	// Unchanged mappings with a missing file still need to be filled again.
	if err := os.Remove(filepath.Join(cfg.VideoDir, digest(b)+".mp4")); err != nil {
		t.Fatal(err)
	}
	waitMD5Batch(t, c, false)
	if downloads.Load() != 2 || c.batch.Downloaded != 1 {
		t.Fatal(downloads.Load(), c.batch)
	}
}

func TestCatalogInvalidSongIDFailsScan(t *testing.T) {
	c := testConsole(t)
	if err := c.editor.save(c.settings); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[{"id":0}]}]}}`)
	}))
	defer api.Close()
	c.catalogURL, c.client.Transport = api.URL, http.DefaultTransport
	if err := c.startBatchMode(true); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	done := c.batchDone
	c.mu.Unlock()
	<-done
	if !strings.Contains(c.batch.CatalogWarning, "无效") || c.batch.Total != 0 {
		t.Fatal(c.batch)
	}
}

func TestCatalogRedirectErrorPrivacy(t *testing.T) {
	const secret = "synthetic-catalog-secret"
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://example.invalid/%zz?token="+secret)
		w.WriteHeader(http.StatusFound)
	}))
	defer origin.Close()
	client := origin.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := testConsole(t)
	cfg := fixtureCacheConfig()
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, c.settings.VideoDir
	cfg.ResolvePlayback = c.resolvePlayback
	engine, err := cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	c.catalogURL, c.client = origin.URL+"/catalog", client
	c.settings.UpstreamMode = "direct"
	c.batch = Batch{Running: true, ScanOnly: true}
	err = c.refreshLocalCatalog(context.Background())
	if err == nil {
		t.Fatal("expected malformed redirect error")
	}
	c.runBatch(context.Background(), engine, make(chan struct{}))
	if closeErr := engine.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	_, readErr := cacheproxy.LoadCatalogStatus(context.Background(), fixtureLibraryPaths(filepath.Dir(cfg.VideoDir)).DatabasePath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	saved, readErr := readSnapshot[Batch](c, "batch-last-attempt")
	if readErr != nil {
		t.Fatal(readErr)
	}
	for name, message := range map[string]string{
		"returned": err.Error(), "current check": c.metadata.CatalogError(),
		"batch": c.batch.CatalogWarning, "snapshot": saved.CatalogWarning,
	} {
		if strings.Contains(message, secret) || strings.Contains(message, "token=") || strings.Contains(message, "example.invalid") {
			t.Errorf("%s retained redirect URL details", name)
		}
		if !strings.Contains(message, "Location") {
			t.Errorf("%s lost the diagnostic category", name)
		}
	}
}

func TestCatalogRequestConstructionErrorPrivacy(t *testing.T) {
	c := &Console{client: &http.Client{}, catalogURL: "https://example.invalid/%zz?token=synthetic-catalog-secret"}
	err := c.fetchCatalogSnapshot(context.Background()).Err
	if err == nil {
		t.Fatal("expected request construction error")
	}
	if strings.Contains(err.Error(), "token=") || strings.Contains(err.Error(), "synthetic-catalog-secret") || strings.Contains(err.Error(), "example.invalid") {
		t.Fatal("request construction error retained URL details")
	}
}

func TestCatalogFailureUsesOnlyLocalFallback(t *testing.T) {
	for _, bad := range []string{"http500", "truncated", "mapping", "metadata"} {
		for _, scan := range []bool{true, false} {
			for _, cached := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/scan=%v/local=%v", bad, scan, cached), func(t *testing.T) {
					c := testConsole(t)
					if err := c.editor.save(c.settings); err != nil {
						t.Fatal(err)
					}
					var forbidden atomic.Int32
					api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path != "/catalog" {
							forbidden.Add(1)
							http.Error(w, "unexpected request", 500)
							return
						}
						switch bad {
						case "http500":
							http.Error(w, "offline", 500)
						case "truncated":
							fmt.Fprint(w, `{"code":200,`)
						case "mapping":
							fmt.Fprint(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[{"id":0}]}]}}`)
						case "metadata":
							fmt.Fprint(w, `{"time":"20261001000000","groups":{"contents":[{"songInfos":[{"id":1,"flip":2}]}]}}`)
						}
					}))
					defer api.Close()
					c.apiBase, c.catalogURL, c.client.Transport = api.URL, api.URL+"/catalog", http.DefaultTransport
					if cached {
						cfg := fixtureCacheConfig()
						cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
						cfg.ResolvePlayback = c.resolvePlayback
						engine, err := cacheproxy.New(cfg)
						if err != nil {
							t.Fatal(err)
						}
						c.service = engine
						key := strings.Repeat("a", 32)
						if err := syncTestCatalog(c, engine, context.Background(), map[string]string{"1": key, "2": key}); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(cfg.VideoDir, key+".mp4"), []byte("trusted"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if err := c.startBatchMode(scan); err != nil {
						t.Fatal(err)
					}
					c.mu.Lock()
					done := c.batchDone
					c.mu.Unlock()
					select {
					case <-done:
					case <-time.After(5 * time.Second):
						t.Fatal("batch stalled")
					}
					if c.batch.CatalogWarning == "" || strings.Contains(c.batch.Phase, c.batch.CatalogWarning) {
						t.Fatal("catalog errors must remain separate from local task phase", c.batch)
					}
					if forbidden.Load() != 0 {
						t.Fatal("queried Udon or resolved a cached resource", forbidden.Load())
					}
					if cached {
						if c.batch.Total != 2 || c.batch.Hits != 2 || c.batch.Failed != 0 || c.batch.CatalogWarning == "" || c.batch.Catalog.Revision == "" || c.lastBatch.Updated.IsZero() {
							t.Fatal(c.batch)
						}
					} else if c.batch.Total != 0 || !strings.Contains(c.batch.Phase, "暂无可用的歌曲清单") {
						t.Fatal(c.batch)
					}
				})
			}
		}
	}
}

func TestCatalogRetryReplacesFallbackWarning(t *testing.T) {
	c := testConsole(t)
	defer c.Close()
	var online atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		writeTestCatalog(w, map[int]string{1: "old song", 2: "new song"})
	}))
	defer api.Close()
	c.catalogURL, c.client.Transport = api.URL, http.DefaultTransport
	cfg := fixtureCacheConfig()
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
	cfg.ResolvePlayback = c.resolvePlayback
	engine, err := cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.service = engine
	if err := syncTestCatalog(c, engine, context.Background(), map[string]string{"1": strings.Repeat("a", 32)}); err != nil {
		t.Fatal(err)
	}
	waitMD5Batch(t, c, true)
	if c.batch.CatalogWarning == "" || c.lastBatch.Total != 1 {
		t.Fatal("expected completed local check using existing catalog", c.batch)
	}
	previous := c.lastBatch.Updated
	online.Store(true)
	waitMD5Batch(t, c, true)
	if c.batch.CatalogWarning != "" || c.batch.Total != 2 || c.batch.Missing != 1 || c.batch.Unresolved != 1 ||
		c.lastBatch.CatalogWarning != "" || !c.lastBatch.Updated.After(previous) || c.batch.Downloaded != 0 {
		t.Fatal("retry did not replace fallback result with fresh catalog check", c.batch)
	}
}
