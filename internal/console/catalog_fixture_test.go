package console

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
)

func testCatalogBody(revision string, songs map[int]string) string {
	entries := make([]map[string]any, 0, len(songs))
	for id := range songs {
		entries = append(entries, map[string]any{"id": id, "name": fmt.Sprint(id)})
	}
	body, _ := json.Marshal(entries)
	return fmt.Sprintf(`{"time":%q,"groups":{"contents":[{"songInfos":%s}]}}`, revision, body)
}

func writeTestCatalog(w http.ResponseWriter, songs map[int]string) {
	fmt.Fprint(w, testCatalogBody("20261004235822", songs))
}

// Media fixtures represent local knowledge independent of the online catalog.
func seedTestMedia(t *testing.T, c *Console, bodies map[int]string) {
	t.Helper()
	var songs []cacheproxy.CatalogSong
	for id, body := range bodies {
		songs = append(songs, cacheproxy.CatalogSong{ID: int64(id), MD5: fmt.Sprintf("%x", md5.Sum([]byte(body)))})
	}
	if err := c.seedTestMappings(t.Context(), songs); err != nil {
		t.Fatal(err)
	}
}

func (c *Console) seedTestMappings(ctx context.Context, songs []cacheproxy.CatalogSong) error {
	db, err := sql.Open("sqlite", c.settings.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, song := range songs {
		if song.MD5 == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO songs(id) VALUES (?)", song.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO media(md5) VALUES (?)", song.MD5); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO song_media(song_id,md5) VALUES (?,?)", song.ID, song.MD5); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *Console) seedTestCatalog(ctx context.Context, catalog cacheproxy.Catalog) error {
	if err := c.seedTestMappings(ctx, catalog.Songs); err != nil {
		return err
	}
	return c.store.SyncCatalog(ctx, catalog)
}

func syncTestCatalog(c *Console, s *cacheproxy.Server, ctx context.Context, refs map[string]string) error {
	catalog := cacheproxy.Catalog{Revision: "20000101000000"}
	for id, key := range refs {
		n, _ := strconv.ParseInt(id, 10, 64)
		catalog.Songs = append(catalog.Songs, cacheproxy.CatalogSong{ID: n, MD5: key})
	}
	if err := c.seedTestMappings(ctx, catalog.Songs); err != nil {
		return err
	}
	return s.Store.SyncCatalog(ctx, catalog)
}
