package console

import (
	"context"
	"log/slog"
	"net/url"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

func (c *Console) connectivityCatalogMembers(ctx context.Context) map[int64]bool {
	store, err := c.businessStore()
	var members map[int64]bool
	if err == nil {
		members, err = store.CatalogMembers(ctx)
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("连通性检测的清单成员读取失败", "event_name", "connectivity_catalog_members_failed", "error", applog.SafeError(err))
		}
		return nil
	}
	return members
}

func (c *Console) connectivityCatalogHasSong(ctx context.Context, id int64) bool {
	store, err := c.businessStore()
	var present bool
	if err == nil {
		present, err = store.CatalogHasSong(ctx, id)
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("连通性检测的清单成员读取失败", "event_name", "connectivity_catalog_members_failed", "error", applog.SafeError(err))
	}
	return present
}

func (c *Console) connectivityCachedSong(ctx context.Context, previous int64) int64 {
	store, err := c.businessStore()
	var id int64
	if err == nil {
		id, err = store.CatalogSampleSong(ctx, previous)
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("连通性检测的清单样本读取失败", "event_name", "connectivity_catalog_sample_failed", "error", applog.SafeError(err))
	}
	return id
}

func (c *Console) connectivityCachedResource(ctx context.Context) string {
	return c.cachedResourceForHost(ctx, "", cacheproxy.MediaURL{}).URL
}

func (c *Console) cachedResourceForHost(ctx context.Context, host string, after cacheproxy.MediaURL) cacheproxy.MediaURL {
	store, err := c.businessStore()
	if err == nil {
		var ok bool
		var sample cacheproxy.MediaURL
		sample, ok, err = store.NextAvailableMediaURL(ctx, after, func(target string) bool {
			if host != "" {
				u, err := url.Parse(target)
				if err != nil || u.Hostname() != host {
					return false
				}
			}
			return upstreamcheck.ValidResourceSampleURL(target)
		})
		if ok {
			return sample
		}
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("连通性检测的资源样本读取失败", "event_name", "connectivity_resource_sample_failed", "error", applog.SafeError(err))
	}
	return cacheproxy.MediaURL{}
}

// readCatalog only loads song metadata for an update. Both reads, including
// discovery and any path retries, share the caller's deadline.
func (c *Console) readCatalog(ctx context.Context) (upstreamcheck.Result, int64, upstreamcheck.CatalogResponse) {
	p := upstreamcheck.DefaultPolicy()
	ctx, cancel := context.WithTimeout(ctx, p.RequestTimeout)
	defer cancel()
	target := c.catalogURL
	var paths upstreamcheck.CatalogPaths
	if target == "" || target == catalogmeta.UdonURL {
		target = catalogmeta.UdonURL
		monitor, err := c.directCatalogMonitor()
		if err != nil {
			return upstreamcheck.CatalogFailure(err), 0, upstreamcheck.CatalogResponse{}
		}
		if monitor != nil {
			paths = monitor.CatalogPaths(ctx)
			if len(paths.Clients) == 0 {
				return paths.Check, 0, upstreamcheck.CatalogResponse{}
			}
		}
	}
	if len(paths.Clients) == 0 {
		paths.Clients = c.operationClients(ctx, upstreamstate.Catalog, upstreamstate.Constraints{Entry: target})
	}
	var local cacheproxy.CatalogStatus
	var err error
	if c.store != nil {
		local, err = c.store.CatalogStatus(ctx)
	}
	if err == nil && local.Revision == "" {
		return paths.ReadValidated(ctx, p, target)
	}
	// A storage error must not turn a healthy network path into a failed one.
	if paths.Check.State == "" {
		paths.Check, paths.Clients = upstreamcheck.ProbeCatalog(ctx, paths.Clients, p, target)
		if paths.Check.State != "available" {
			return paths.Check, 0, upstreamcheck.CatalogResponse{}
		}
	}
	if err != nil {
		return paths.Check, 0, upstreamcheck.CatalogResponse{Err: err}
	}
	if covered, err := local.Covers(paths.Check.CatalogTime); covered || err != nil {
		return paths.Check, 0, upstreamcheck.CatalogResponse{Unchanged: covered, Err: err}
	}
	return paths.ReadValidated(ctx, p, target)
}

// Both triggers receive the same active access policy. Direct paths retain the
// existing fallback; proxy requests receive only the configured proxy client.
func (c *Console) connectivityAccess() upstreamcheck.ConnectivityAccess {
	p := upstreamcheck.DefaultPolicy()
	return upstreamcheck.ConnectivityAccess{
		UpstreamMode: c.settings.effectiveUpstream(),
		Catalog:      c.readCatalog,
		Playback: func(ctx context.Context, id int64, route playbacksource.Entry) (upstreamcheck.Result, *upstreamcheck.Sample, upstreamcheck.PlaybackURLResponse) {
			ctx, cancel := context.WithTimeout(ctx, p.RequestTimeout)
			defer cancel()
			clients := c.operationClients(ctx, upstreamstate.PlaybackURL, upstreamstate.Constraints{Entry: route.Endpoint(playbacksource.DefaultBaseURL)})
			return upstreamcheck.ProbePlayback(ctx, clients, p, id, route)
		},
		Resource: func(ctx context.Context, id int64, sample upstreamcheck.Sample) upstreamcheck.Result {
			ctx, cancel := context.WithTimeout(ctx, p.RequestTimeout+p.ResourceTimeout)
			defer cancel()
			clients := c.operationClients(ctx, upstreamstate.Resource, upstreamstate.Constraints{Entry: upstreamrequest.ResourceScheme + "://" + sample.Host, Target: sample.URL})
			return upstreamcheck.ProbeResourcePaths(ctx, clients, p, id, sample)
		},
	}
}
