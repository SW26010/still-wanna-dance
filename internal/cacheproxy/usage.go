package cacheproxy

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// RepeatDemand compares one song's timestamps in milliseconds. Skipped
// observations never advance the anchor.
func RepeatDemand(last, at int64) bool {
	return at-last < (30 * time.Second).Milliseconds()
}

const requestCleanupBatch = 500

type usageEvent struct {
	sources                           *ResponseSources
	songID                            string
	firstBodyNS                       int64
	responseBytes                     *int64
	firstBodyBlocking                 *bool
	completedAt                       int64
	barrier                           chan struct{}
	importUsage                       *usageImport
	at                                int64
	key, method, rangeHeader, outcome string
	bytes, elapsedMS                  int64
	status                            int
	summaryOnly                       bool
}

type usageStore struct {
	retention time.Duration
	unlimited bool
	db        *sql.DB
	log       *slog.Logger
	mu        sync.RWMutex // Worker lifecycle; concurrent senders may share it.
	orderMu   sync.Mutex   // Timestamp and enqueue ordinary observations together.
	closed    bool
	started   bool
	running   bool
	onError   func(error)
	failure   error // Written by the worker; read after done closes.
	events    chan usageEvent
	space     chan struct{}
	cleanup   chan struct{}
	done      chan struct{}
	now       func() time.Time

	onHistoryChange func(getChanged bool)
}

func newUsage(db *sql.DB, log *slog.Logger) *usageStore {
	return &usageStore{db: db, log: log, events: make(chan usageEvent, 1024), space: make(chan struct{}), cleanup: make(chan struct{}, 1), done: make(chan struct{}), now: time.Now}
}

// Opening a library or importing usage does not begin request collection.
// Only an engine observing traffic activates collection and pruning.
func (u *usageStore) start(retentionDays int, unlimited bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return fmt.Errorf("request observation is closed")
	}
	if u.started {
		return nil
	}
	u.retention = time.Duration(retentionDays) * 24 * time.Hour
	u.unlimited = unlimited
	u.started = true
	u.startWorkerLocked()
	u.cleanup <- struct{}{}
	return nil
}

func (u *usageStore) startWorkerLocked() {
	if !u.running {
		u.running = true
		go u.run()
	}
}

// Timestamp and enqueue under the same lock: response completion cannot reorder
// demand observations. The database worker remains off the HTTP request path.
func (u *usageStore) startGET(id, key string) int64 {
	if u == nil {
		return time.Now().UnixMilli()
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	u.orderMu.Lock()
	defer u.orderMu.Unlock()
	at := u.now().UnixMilli()
	u.enqueueLocked(usageEvent{songID: id, key: key, at: at, summaryOnly: true})
	return at
}

func (u *usageStore) record(e usageEvent) {
	if u == nil {
		return
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	u.orderMu.Lock()
	defer u.orderMu.Unlock()
	// Completion observations and their enqueue order share one boundary.
	// Request start timestamps remain unchanged for demand/usage history.
	e.completedAt = u.now().UnixMilli()
	u.enqueueLocked(e)
}

// Drain observations already accepted before ranking eviction candidates.
func (u *usageStore) flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u == nil {
		return nil
	}
	u.mu.RLock()
	if u.closed {
		u.mu.RUnlock()
		return fmt.Errorf("存储已关闭，请重新打开应用")
	}
	if !u.running {
		u.mu.RUnlock()
		return nil
	}
	u.mu.RUnlock()
	done := make(chan struct{})
	if err := u.enqueueControl(ctx, usageEvent{barrier: done}); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Reliable commands share observation order, but waiting for queue space must
// never hold the lock used by GET registration or response completion.
func (u *usageStore) enqueueControl(ctx context.Context, e usageEvent) error {
	for {
		u.mu.Lock()
		if err := ctx.Err(); err != nil {
			u.mu.Unlock()
			return err
		}
		if u.closed {
			u.mu.Unlock()
			return context.Canceled
		}
		select {
		case u.events <- e:
			u.mu.Unlock()
			return nil
		default:
		}
		space := u.space
		u.mu.Unlock()
		select {
		case <-space:
		case <-u.done:
			return context.Canceled
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (u *usageStore) notifySpace() {
	u.mu.Lock()
	close(u.space)
	u.space = make(chan struct{})
	u.mu.Unlock()
}

func (u *usageStore) enqueueLocked(e usageEvent) {
	if u.closed || !u.started {
		return
	}
	select {
	case u.events <- e:
	default:
		u.log.Warn("请求历史记录未能接收", "event_name", "usage_dropped", "resource_key", e.key, "song_id", e.songID)
	}
}

func (u *usageStore) close() error {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	if !u.closed {
		u.closed = true
		if u.running {
			close(u.events)
		} else {
			close(u.done)
		}
	}
	u.mu.Unlock()
	<-u.done
	return u.failure
}

func (u *usageStore) run() {
	defer close(u.done)
	// Importing into an idle Store does not activate collection or pruning.
	timer := time.NewTimer(time.Minute)
	timer.Stop()
	defer timer.Stop()
	for {
		var event usageEvent
		select {
		case <-u.cleanup:
			timer.Reset(0)
			continue
		case <-timer.C:
			deleted, err := u.prune(time.Now())
			delay := time.Minute
			if err != nil {
				if u.failure == nil {
					u.failure = err
				}
				u.log.Warn("请求历史清理失败", "event_name", "usage_cleanup_failed", "error", err)
				if u.onError != nil {
					u.onError(err)
				}
			} else if deleted == requestCleanupBatch {
				delay = time.Second
			}
			timer.Reset(delay)
			continue
		case e, ok := <-u.events:
			if !ok {
				return
			}
			event = e
		}
		batch := []usageEvent{event}
		// Drain an immediately available batch without delaying the request path.
		// A synchronization point ends the batch before later observations.
		for len(batch) < 128 && batch[len(batch)-1].barrier == nil && batch[len(batch)-1].importUsage == nil {
			select {
			case e, ok := <-u.events:
				if !ok {
					goto write
				}
				batch = append(batch, e)
			default:
				goto write
			}
		}
	write:
		u.notifySpace()
		// An import ends its batch. Earlier observations commit first; later
		// observations remain queued until replacement commits or rolls back.
		command := batch[len(batch)-1].importUsage
		if command != nil {
			batch = batch[:len(batch)-1]
		}
		if err := u.writeBatch(batch); err != nil {
			if u.failure == nil {
				u.failure = err
			}
			u.log.Error("请求历史保存失败", "event_name", "usage_write_failed", "count", len(batch), "error", err)
			if u.onError != nil {
				u.onError(err)
			}
		}
		for _, e := range batch {
			if e.barrier != nil {
				close(e.barrier)
			}
		}
		if command != nil {
			close(command.started)
			err := replaceSongUsage(command.ctx, u.db, command.history, command.overwrite)
			if err != nil && u.onError != nil {
				u.onError(err)
			}
			command.done <- err
		}
	}
}

// Keep the accepted batch in order until it commits or exhausts three attempts.
// Each attempt owns a fresh transaction with the existing two-second budget;
// only SQLite lock conflicts are safe to replay after rollback/discard.
func (u *usageStore) writeBatch(batch []usageEvent) error {
	if len(batch) == 0 {
		return nil
	}
	for attempt := 1; ; attempt++ {
		err := u.write(batch)
		if !isStorageBusy(err) || attempt == 3 {
			return err
		}
		u.log.Warn("请求历史写入遇到锁冲突，正在重试", "event_name", "usage_write_retry", "attempt", attempt, "count", len(batch), "error", err)
		time.Sleep(time.Duration(attempt) * 50 * time.Millisecond)
	}
}

func (u *usageStore) write(batch []usageEvent) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := beginStorageWrite(ctx, u.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	historyChanged := false
	getChanged := false
	for _, e := range batch {
		if e.barrier != nil {
			continue
		}
		var id int64
		if e.songID != "" {
			var parseErr error
			id, parseErr = strconv.ParseInt(e.songID, 10, 64)
			if parseErr != nil || id <= 0 {
				return fmt.Errorf("invalid request song ID: %q", e.songID)
			}
		}
		if !e.summaryOnly {
			var download, cache, local any
			if e.sources != nil {
				download, cache, local = e.sources.DownloadBytes, e.sources.CacheBytes, e.sources.LocalBytes
			}
			if !u.unlimited && u.retention == 0 {
				continue
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO request_events
(resource_md5, requested_at, method, range_header, outcome,
 transferred_bytes, elapsed_ms, status, song_id, completed_at, response_bytes, first_body_ns, first_body_blocking, download_bytes, cache_bytes, local_bytes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				nullString(e.key), e.at, e.method, e.rangeHeader, e.outcome,
				e.bytes, e.elapsedMS, e.status, nullPositive(id), nullPositive(e.completedAt), e.responseBytes, nullFirstBody(e), e.firstBodyBlocking, download, cache, local)
			if err != nil {
				return err
			}
			historyChanged = true // HEAD also changes exports and retained sources.
			getChanged = getChanged || e.method == "GET"
			continue
		}
		// Access history supports the cache list, independently of song scoring
		// and the retention period for request details.
		if e.key != "" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO media_access(md5,last_requested_at) VALUES (?,?)
 ON CONFLICT(md5) DO UPDATE SET last_requested_at=max(last_requested_at,excluded.last_requested_at)`, e.key, e.at); err != nil {
				return err
			}
		}
		if id == 0 {
			continue
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO songs(id) VALUES (?) ON CONFLICT DO NOTHING", id); err != nil {
			return err
		}
		var score float64
		var last int64
		err = tx.QueryRowContext(ctx, "SELECT demand_score,last_demand_at FROM song_usage WHERE song_id=?", id).Scan(&score, &last)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		score, counted := countedDemand(score, last, e.at, err == nil)
		if !counted {
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO song_usage(song_id,demand_count,demand_score,last_demand_at)
          VALUES (?,1,?,?) ON CONFLICT(song_id) DO UPDATE SET demand_count=demand_count+1,
          demand_score=excluded.demand_score,last_demand_at=excluded.last_demand_at`, id, score, e.at)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if historyChanged && u.onHistoryChange != nil {
		u.onHistoryChange(getChanged)
	}
	return nil
}

// Delete only details in a bounded transaction using the time index.
// SQLite reuses freed pages; avoid a blocking full VACUUM during service use.
func (u *usageStore) prune(now time.Time) (int64, error) {
	if u.unlimited {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := beginStorageWrite(ctx, u.db)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cutoff := now.Add(-u.retention).UnixMilli()
	query := `DELETE FROM request_events WHERE event_id IN (
 SELECT event_id FROM request_events WHERE requested_at < ? ORDER BY requested_at LIMIT ?
)`
	args := []any{cutoff, requestCleanupBatch}
	if u.retention == 0 {
		// No retention also removes timestamps ahead of the current clock.
		query = `DELETE FROM request_events WHERE event_id IN (
 SELECT event_id FROM request_events ORDER BY requested_at LIMIT ?
)`
		args = []any{requestCleanupBatch}
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if count > 0 && u.onHistoryChange != nil {
		u.onHistoryChange(true)
	}
	return count, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func nullPositive(n int64) any {
	if n <= 0 {
		return nil
	}
	return n
}
func nullFirstBody(e usageEvent) any {
	if e.firstBodyBlocking == nil || e.bytes <= 0 {
		return nil
	}
	return e.firstBodyNS
}
