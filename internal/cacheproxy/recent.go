package cacheproxy

import (
	"context"
	"database/sql"
	"regexp"
	"time"
)

const MaxRecentRequests = 500

type RecentRequest struct {
	Sources           *ResponseSources `json:"sources"`
	SongID            string           `json:"songID"`
	SongTitle         string           `json:"songTitle"` // Current catalog name for the recorded SongID, not a historical snapshot.
	CompletedAt       *int64           `json:"completedAt"`
	ResponseBytes     *int64           `json:"responseBytes"`
	FirstBodyNS       *int64           `json:"firstBodyNS"`
	FirstBodyBlocking *bool            `json:"firstBodyBlocking"`
	ID                int64            `json:"id"`
	At                int64            `json:"at"`
	Resource          string           `json:"resource"`
	Method            string           `json:"method"`
	Range             string           `json:"range"`
	Outcome           string           `json:"outcome"`
	Bytes             int64            `json:"bytes"`
	ElapsedMS         int64            `json:"elapsedMS"`
	Status            int              `json:"status"`
}

type RecentRequests struct {
	NextCursor string          `json:"nextCursor"`
	StorageID  string          `json:"storageID"`
	Requests   []RecentRequest `json:"requests"`
	HasMore    bool            `json:"hasMore"`
}

var safeRequestRange = regexp.MustCompile(`^bytes=[0-9 ,\-]{1,200}$`)

// HasVideoTransfers stops at the requested number of successful, nonempty
// video responses in the inclusive time window. No history copy is needed.
func (h *RequestHistory) HasVideoTransfers(ctx context.Context, fromMS, throughMS int64, minimum int) (bool, error) {
	if minimum <= 0 {
		return true, nil
	}
	db, err := readDatabaseFile(h.path)
	if err != nil {
		return false, err
	}
	defer db.Close()
	var enough bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM request_events WHERE requested_at BETWEEN ? AND ?
		AND method='GET' AND status IN (200,206) AND transferred_bytes>0
		LIMIT 1 OFFSET ?)`, fromMS, throughMS, minimum-1).Scan(&enough)
	return enough, err
}

// ReadRecentRequests reads a bounded, expanding recent window through the time
// index. It never starts the engine, creates a database, or reads signed URLs.
// The history contains HTTP video requests only; preparation uses diagnostics.
func ReadRecentRequests(ctx context.Context, databasePath string, limit int) (RecentRequests, error) {
	return readRequestPage(ctx, databasePath, RequestQuery{Limit: limit}, false)
}
func ReadRequestHistory(ctx context.Context, databasePath string, query RequestQuery) (RecentRequests, error) {
	history := NewRequestHistory(databasePath)
	defer history.Close()
	return history.Page(ctx, query)
}
func readRequestPage(ctx context.Context, databasePath string, query RequestQuery, getOnly bool) (RecentRequests, error) {
	result := RecentRequests{Requests: []RecentRequest{}}
	if err := query.Validate(); err != nil {
		return result, err
	}
	result.StorageID = DatabaseID(databasePath)
	db, err := readDatabaseFile(databasePath)
	if err != nil {
		return result, err
	}
	defer db.Close()
	return readRequestPageDB(ctx, db, databasePath, query, getOnly)
}

func readRequestPageDB(ctx context.Context, db *sql.DB, databasePath string, query RequestQuery, getOnly bool) (RecentRequests, error) {
	limit := query.Limit
	result := RecentRequests{StorageID: DatabaseID(databasePath), Requests: []RecentRequest{}}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	window, args := query.window(getOnly)
	rows, err := tx.QueryContext(ctx, `SELECT event_id, requested_at, COALESCE(resource_md5,''), method, range_header,
 outcome, transferred_bytes, elapsed_ms, status, COALESCE(CAST(song_id AS TEXT),''), COALESCE(s.name,''), completed_at, response_bytes, first_body_ns, first_body_blocking, download_bytes, cache_bytes, local_bytes
 FROM (`+window+`) e LEFT JOIN songs s ON s.id=e.song_id
 ORDER BY `+query.order(), args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var r RecentRequest
		var download, cache, local *int64
		if err = rows.Scan(&r.ID, &r.At, &r.Resource, &r.Method, &r.Range, &r.Outcome, &r.Bytes, &r.ElapsedMS, &r.Status, &r.SongID, &r.SongTitle, &r.CompletedAt, &r.ResponseBytes, &r.FirstBodyNS, &r.FirstBodyBlocking, &download, &cache, &local); err != nil {
			return result, err
		}
		if download != nil && cache != nil && local != nil {
			r.Sources = &ResponseSources{DownloadBytes: *download, CacheBytes: *cache, LocalBytes: *local}
		}
		count++
		if count > limit {
			result.HasMore = true
			break
		}
		if r.Range != "" && !safeRequestRange.MatchString(r.Range) {
			r.Range = "非标准 Range"
		}
		result.Requests = append(result.Requests, r)
	}
	if result.HasMore {
		last := result.Requests[len(result.Requests)-1]
		result.NextCursor = query.nextCursor(last)
	}
	return result, rows.Err()
}
