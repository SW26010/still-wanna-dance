package cacheproxy

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func completeCatalogStore(b *testing.B) (*Store, Catalog) {
	b.Helper()
	store, err := createEmptyFixtureStore(filepath.Join(b.TempDir(), "storage.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := store.Close(); err != nil {
			b.Error(err)
		}
	})
	c := Catalog{Revision: "20261115000000", Songs: make([]CatalogSong, 10575)}
	for i := range c.Songs {
		c.Songs[i] = CatalogSong{ID: int64(i + 1)}
	}
	if err := store.SyncCatalog(b.Context(), c); err != nil {
		b.Fatal(err)
	}
	return store, c
}

func BenchmarkSyncCatalogComplete(b *testing.B) {
	for _, older := range []bool{false, true} {
		b.Run(fmt.Sprintf("older_%t", older), func(b *testing.B) {
			store, c := completeCatalogStore(b)
			if older {
				c.Revision = "20261114000000"
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := store.SyncCatalog(b.Context(), c); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSyncCatalogNewRevision(b *testing.B) {
	store, c := completeCatalogStore(b)
	revision, err := ParseCatalogTime(c.Revision)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		revision = revision.Add(time.Second)
		c.Revision = revision.Format("20060102150405")
		if err := store.SyncCatalog(b.Context(), c); err != nil {
			b.Fatal(err)
		}
	}
}

// Pause SyncCatalog at connection acquisition, after it holds the mapping and
// retention locks. A real favorite write then competes for that same exclusion.
// Normalization and fixture setup are excluded from favorite_wait_ns/op.
func BenchmarkSyncCatalogFavoriteWait(b *testing.B) {
	store, c := completeCatalogStore(b)
	store.db.SetMaxOpenConns(1)
	var waited time.Duration
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ctx, cancel := context.WithTimeout(b.Context(), 10*time.Second)
		conn, err := store.db.Conn(ctx)
		if err != nil {
			cancel()
			b.Fatal(err)
		}
		before := store.db.Stats().WaitCount
		synced := make(chan error, 1)
		go func() { synced <- store.SyncCatalog(ctx, c) }()
		for store.db.Stats().WaitCount == before && ctx.Err() == nil {
			runtime.Gosched()
		}
		if err := ctx.Err(); err != nil {
			conn.Close()
			cancel()
			b.Fatal(err)
		}
		favorited := make(chan error, 1)
		started := make(chan struct{})
		go func() {
			close(started)
			favorited <- store.SetSongPolicy(ctx, 1, SongFavorite)
		}()
		<-started
		b.StartTimer()
		start := time.Now()
		if err := conn.Close(); err != nil {
			cancel()
			b.Fatal(err)
		}
		if err := <-favorited; err != nil {
			cancel()
			b.Fatal(err)
		}
		waited += time.Since(start)
		if err := <-synced; err != nil {
			cancel()
			b.Fatal(err)
		}
		b.StopTimer()
		cancel()
	}
	b.ReportMetric(float64(waited.Nanoseconds())/float64(b.N), "favorite_wait_ns/op")
}

// Exercise the full validation path, including both empty and populated arrays.
func BenchmarkParseCatalog(b *testing.B) {
	var buf bytes.Buffer
	buf.WriteString(`{"time":"20261201000000","groups":{"contents":[{"songInfos":[`)
	for id := 1; id <= 12000; id++ {
		if id > 1 {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf, `{"id":%d,"name":"Song","artist":"Artist","volume":0.8,"skip_random":0,"tag":["dance",1],"shader_motion":[]}`, id)
	}
	buf.WriteString(`]}]}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c, err := ParseCatalog(buf.Bytes())
		if err != nil || len(c.Songs) != 12000 {
			b.Fatal(err)
		}
	}
}
