package upstreamstate

import (
	"context"

	"still-wanna-dance/internal/upstreamcheck"
)

// CatalogResponse is transient probe data, never included in status snapshots.
type CatalogResponse = upstreamcheck.CatalogResponse

func (m *Monitor) deliverCatalog(ctx context.Context, revision uint64, response CatalogResponse) {
	if m.onCatalog == nil || !response.Received() || ctx.Err() != nil || m.channel.Snapshot().Revision != revision {
		return
	}
	m.onCatalog(ctx, response)
}
