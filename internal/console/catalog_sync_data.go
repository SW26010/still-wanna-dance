package console

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamcheck"
)

// Fetching only feeds synchronization. Business operations read the database
// after this attempt, including when the remote endpoint is unavailable.
func (c *Console) refreshLocalCatalog(ctx context.Context) error {
	_, err := c.syncCatalog(ctx, c.fetchCatalogSnapshot(ctx))
	return err
}

func (c *Console) fetchCatalogSnapshot(ctx context.Context) upstreamcheck.CatalogResponse {
	r, _, response := c.readCatalog(ctx)
	if err := ctx.Err(); err != nil {
		return upstreamcheck.CatalogResponse{Err: err}
	}
	if r.State != "available" {
		c.mu.Lock()
		mode := c.settings.effectiveUpstream()
		c.mu.Unlock()
		return upstreamcheck.CatalogResponse{Err: r.LogCatalogFailure(mode)}
	}
	return response
}

func (c *Console) syncCatalog(ctx context.Context, response upstreamcheck.CatalogResponse) (usable bool, resultErr error) {
	if ctx.Err() != nil || !response.Received() {
		return false, ctx.Err()
	}
	defer func() {
		if ctx.Err() == nil && (usable || resultErr != nil) {
			c.catalogChecked(resultErr)
		}
	}()
	if response.Err != nil {
		if errors.Is(response.Err, cacheproxy.ErrLocalStorage) {
			return false, response.Err
		}
		// A failed request must not mask a storage fault from the other workers.
		return false, errors.Join(fmt.Errorf("在线曲库更新失败：%w", response.Err), c.store.Error())
	}
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.Lock()
	if c.closing || ctx.Err() != nil {
		c.mu.Unlock()
		return false, ctx.Err()
	}
	store, err := c.businessStore()
	c.mu.Unlock()
	if err == nil && !response.Unchanged {
		err = store.SyncCatalog(ctx, response.Catalog)
	}
	if err != nil {
		slog.Warn("曲库清单保存失败", "event_name", "catalog_sync_sync_failed", "revision", response.Catalog.Revision, "error", err)
		return false, err
	}
	return true, ctx.Err()
}
