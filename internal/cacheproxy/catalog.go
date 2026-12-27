package cacheproxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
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
		if err := writeCatalogSongs(ctx, tx, c.Songs); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_state(catalog_key,revision,source) VALUES ('songs_list',?,?)
 ON CONFLICT(catalog_key) DO UPDATE SET revision=excluded.revision,source=excluded.source`, c.Revision, UdonCatalogURL)
		return err
	})
}

// Batch the statements, keeping all songs and memberships in the caller's transaction.
func writeCatalogSongs(ctx context.Context, tx *sql.Tx, songs []CatalogSong) error {
	const batchSize = 32
	columns := strings.Split(songColumns, ",")
	assignments := make([]string, 0, len(columns)-1)
	for _, col := range columns[1:] {
		assignments = append(assignments, col+"=excluded."+col)
	}
	row := "(" + strings.Repeat("?,", len(columns)-1) + "?)"
	var upsert, members string
	ids := make([]any, 0, min(batchSize, len(songs)))
	args := make([]any, 0, cap(ids)*len(columns))
	for batch := range slices.Chunk(songs, batchSize) {
		// Only the last batch can need a different number of placeholders.
		if len(batch) != len(ids) {
			ids = ids[:len(batch)]
			upsert = "INSERT INTO songs(" + songColumns + ") VALUES " + strings.TrimSuffix(strings.Repeat(row+",", len(batch)), ",") +
				" ON CONFLICT(id) DO UPDATE SET " + strings.Join(assignments, ",")
			members = "INSERT INTO catalog_members(song_id) VALUES " + strings.TrimSuffix(strings.Repeat("(?),", len(batch)), ",")
		}
		args = args[:0]
		for i, song := range batch {
			ids[i] = song.ID
			args = append(args, ids[i], song.Name, song.Artist, song.Dancer, song.PlayerCount,
				song.Volume, song.Start, song.End, song.Flip, song.DoubleWidth, song.SkipRandom,
				song.DisablePublic, song.RPE, song.Major, song.GroupName, nullableJSON(song.Tags), nullableJSON(song.ShaderMotion))
		}
		if _, err := tx.ExecContext(ctx, upsert, args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, members, ids...); err != nil {
			return err
		}
	}
	return nil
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
