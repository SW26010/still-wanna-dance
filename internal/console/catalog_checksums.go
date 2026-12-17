package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

// Fetching only feeds synchronization. Business operations read the database
// after this attempt, including when the remote endpoint is unavailable.
func (c *Console) refreshLocalCatalog(ctx context.Context, store *cacheproxy.Store) (resultErr error) {
	defer func() {
		if ctx.Err() == nil {
			c.catalogChecked(resultErr)
		}
	}()
	sources := []string{c.checksumURL}
	if cacheproxy.IsPrimaryCatalog(c.checksumURL) {
		for _, route := range catalogmeta.SourceIDs()[1:] {
			sources = append(sources, catalogmeta.SourceURL(route))
		}
	}
	err := upstreamcheck.FetchCatalog(ctx, sources, func(ctx context.Context, source string) (cacheproxy.Catalog, error) {
		candidate, err := c.fetchCatalogSource(ctx, source)
		if err != nil && ctx.Err() == nil {
			c.mu.Lock()
			mode := c.settings.effectiveUpstream()
			c.mu.Unlock()
			slog.Warn("曲库清单读取失败", "event_name", "catalog_source_failed", "source", source, "error", applog.SafeError(err),
				upstreamrequest.FailureFields(mode, upstreamrequest.AtStage("unknown", nil, err)))
			err = catalogSourceError(source, err)
		}
		return candidate, err
	}, func(candidate cacheproxy.Catalog) error {
		err := store.SyncCatalog(ctx, candidate)
		if errors.Is(err, cacheproxy.ErrCatalogOlder) {
			return nil
		}
		return err
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && !errors.Is(err, cacheproxy.ErrLocalStorage) {
		return catalogRefreshError([]error{err})
	}
	return err
}

func (c *Console) fetchCatalogSnapshot(ctx context.Context) (cacheproxy.Catalog, error) {
	return c.fetchCatalogSource(ctx, c.checksumURL)
}

func (c *Console) fetchCatalogSource(ctx context.Context, source string) (cacheproxy.Catalog, error) {
	if cacheproxy.IsPrimaryCatalog(source) {
		r, _, response := c.readPrimaryCatalog(ctx)
		stage := r.Stage
		if r.State == "invalid" {
			// The probe times the body through validation. Logs distinguish a
			// rejected catalog from a failed read, just as for backup sources.
			stage = "validate"
		}
		if r.Err != nil {
			return cacheproxy.Catalog{}, upstreamrequest.AtStage(stage, nil, applog.SafeError(r.Err))
		}
		if r.State != "available" {
			if r.HTTP != 0 && r.HTTP != http.StatusOK {
				return cacheproxy.Catalog{}, upstreamrequest.AtStage("headers", nil, fmt.Errorf("清单接口返回 %d", r.HTTP))
			}
			return cacheproxy.Catalog{}, upstreamrequest.AtStage(stage, nil, fmt.Errorf("清单读取失败（%s）", r.State))
		}
		candidate, err := response.Parse()
		return candidate, upstreamrequest.AtStage("validate", nil, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	clients := c.operationClients(ctx, upstreamstate.Catalog, upstreamstate.Constraints{Entry: source})
	return upstreamrequest.Fetch(ctx, source, clients, 30*time.Second, func(ctx context.Context, client *http.Client, target string) (cacheproxy.Catalog, error) {
		return fetchCatalogResponse(ctx, client, target, source)
	})
}

func (c *Console) fetchCatalogWithClient(ctx context.Context, client *http.Client, target string) (cacheproxy.Catalog, error) {
	return fetchCatalogResponse(ctx, client, target, c.checksumURL)
}

func fetchCatalogResponse(ctx context.Context, client *http.Client, target, source string) (cacheproxy.Catalog, error) {
	var trace upstreamrequest.RequestTrace
	req, err := http.NewRequestWithContext(trace.Watch(ctx, nil), "GET", target, nil)
	if err != nil {
		return cacheproxy.Catalog{}, applog.SafeError(err)
	}
	resp, err := upstreamrequest.Do(client, req)
	if err != nil {
		return cacheproxy.Catalog{}, trace.Failure("", applog.SafeError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cacheproxy.Catalog{}, trace.Failure("headers", fmt.Errorf("清单接口返回 %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, upstreamcheck.MaxCatalogBytes+1))
	if err != nil {
		return cacheproxy.Catalog{}, trace.Failure("body", err)
	}
	if int64(len(body)) > upstreamcheck.MaxCatalogBytes {
		return cacheproxy.Catalog{}, trace.Failure("validate", upstreamcheck.ErrCatalogTooLarge)
	}
	candidate, err := cacheproxy.ParseCatalog(body, source)
	if err != nil {
		return candidate, trace.Failure("validate", err)
	}
	return candidate, nil
}
