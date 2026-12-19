package console

import (
	"context"
	"fmt"
	"log/slog"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamcheck"
)

// Fetching only feeds synchronization. Business operations read the database
// after this attempt, including when the remote endpoint is unavailable.
func (c *Console) refreshLocalCatalog(ctx context.Context, store *cacheproxy.Store) (resultErr error) {
	defer func() {
		if ctx.Err() == nil {
			c.catalogChecked(resultErr)
		}
	}()
	catalog, err := c.fetchCatalogSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("在线曲库更新失败：%w", err)
	}
	return store.SyncCatalog(ctx, catalog)
}

func (c *Console) fetchCatalogSnapshot(ctx context.Context) (cacheproxy.Catalog, error) {
	r, _, response := c.readCatalog(ctx)
	if err := ctx.Err(); err != nil {
		return cacheproxy.Catalog{}, err
	}
	if r.State != "available" {
		c.mu.Lock()
		mode := c.settings.effectiveUpstream()
		c.mu.Unlock()
		return cacheproxy.Catalog{}, r.LogCatalogFailure(mode)
	}
	return response.Catalog, nil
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
		return false, fmt.Errorf("在线曲库更新失败：%w", response.Err)
	}
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.Lock()
	if c.closing || ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	store, err := c.businessStore()
	c.mu.Unlock()
	if err == nil {
		err = store.SyncCatalog(ctx, response.Catalog)
	}
	if err != nil {
		slog.Warn("曲库清单保存失败", "event_name", "catalog_sync_sync_failed", "revision", response.Catalog.Revision, "error", err)
		return false, err
	}
	return true, ctx.Err()
}
