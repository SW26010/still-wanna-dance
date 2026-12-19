package cacheproxy

import (
	"context"
	"database/sql"
	"strconv"
	"sync/atomic"
	"time"
)

var catalogTestRevision atomic.Int64

func syncTestCatalog(s *Server, ctx context.Context, refs map[string]string) error {
	c := Catalog{Revision: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(catalogTestRevision.Add(1)) * time.Second).Format("20060102150405")}
	for id, key := range refs {
		n, _ := strconv.ParseInt(id, 10, 64)
		c.Songs = append(c.Songs, CatalogSong{ID: n, MD5: key})
	}
	return s.Store.seedTestCatalog(ctx, c)
}

func (s *Store) seedTestCatalog(ctx context.Context, c Catalog) error {
	if err := s.SyncCatalog(ctx, c); err != nil {
		return err
	}
	return s.writeMapping(ctx, nil, func(tx *sql.Tx) error {
		for _, song := range c.Songs {
			if song.MD5 == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO media(md5) VALUES (?) ON CONFLICT DO NOTHING", song.MD5); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO song_media(song_id,md5) VALUES (?,?) ON CONFLICT DO NOTHING", song.ID, song.MD5); err != nil {
				return err
			}
		}
		return nil
	})
}
