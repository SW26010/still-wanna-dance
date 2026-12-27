package cacheproxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"still-wanna-dance/internal/catalogmeta"
)

const songColumns = "id,name,artist,dancer,playerCount,volume,start,end,flip,double_width,skip_random,disable_public,rpe,major,groupName,tag,shader_motion"

const UdonCatalogURL = catalogmeta.UdonURL

func nullableJSON(raw json.RawMessage) any {
	if raw == nil {
		return nil
	}
	return string(raw)
}

// SyncCatalog serializes version comparison and the complete catalog commit.
// Catalog omissions never delete accumulated business records or media mappings.
func (s *Store) SyncCatalog(ctx context.Context, c Catalog) (resultErr error) {
	c, err := normalizeCatalog(c)
	if err != nil {
		return err
	}
	if !s.beginRequest() {
		return context.Canceled
	}
	defer s.wg.Done()
	defer func() { resultErr = s.metadataWriteError(ctx, resultErr) }()
	return s.writeMapping(ctx, nil, func(tx *sql.Tx) error {
		current, err := catalogAlreadyCurrent(ctx, tx, c.Revision)
		if err != nil || current {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM catalog_members"); err != nil {
			return err
		}
		columns := strings.Split(songColumns, ",")
		assignments := make([]string, 0, len(columns)-1)
		for _, col := range columns[1:] {
			assignments = append(assignments, col+"=excluded."+col)
		}
		query := "INSERT INTO songs(" + songColumns + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ") ON CONFLICT(id) DO UPDATE SET " + strings.Join(assignments, ",")
		for _, song := range c.Songs {
			_, err = tx.ExecContext(ctx, query, song.ID, song.Name, song.Artist, song.Dancer, song.PlayerCount, song.Volume, song.Start, song.End, song.Flip, song.DoubleWidth, song.SkipRandom, song.DisablePublic, song.RPE, song.Major, song.GroupName, nullableJSON(song.Tags), nullableJSON(song.ShaderMotion))
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO catalog_members(song_id) VALUES (?)", song.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_state(catalog_key,revision,source) VALUES ('songs_list',?,?)
 ON CONFLICT(catalog_key) DO UPDATE SET revision=excluded.revision,source=excluded.source`, c.Revision, UdonCatalogURL)
		return err
	})
}

func catalogAlreadyCurrent(ctx context.Context, tx *sql.Tx, revision string) (bool, error) {
	var previous CatalogStatus
	err := tx.QueryRowContext(ctx, "SELECT revision,source FROM catalog_state WHERE catalog_key='songs_list'").Scan(&previous.Revision, &previous.Source)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return previous.Covers(revision)
}

// Covers compares a validated remote timestamp with the accepted catalog.
// A same-version legacy catalog still needs one HTTPS metadata replacement.
func (s CatalogStatus) Covers(revision string) (bool, error) {
	if _, err := ParseCatalogTime(s.Revision); err != nil {
		return false, err
	}
	return revision < s.Revision || (revision == s.Revision && s.Source == UdonCatalogURL), nil
}
