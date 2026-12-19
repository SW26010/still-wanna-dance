package upstreamcheck

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
	"still-wanna-dance/internal/upstreamrequest"
)

// ConnectivityAccess is assembled by the application. Each operation owns its
// bounded candidate retries; the check never discovers channels.
type ConnectivityAccess struct {
	UpstreamMode string
	Catalog      func(context.Context) (Result, int64, CatalogResponse)
	Playback     func(context.Context, int64, playbacksource.Entry) (Result, *Sample, PlaybackURLResponse)
	Resource     func(context.Context, int64, Sample) Result
}

// ConnectivityBusiness consumes the same responses that produced observations.
// Selection and persistence are business decisions, not network health signals.
type ConnectivityBusiness struct {
	// OnCatalog reports acceptance separately from a local execution failure.
	// It receives the validated catalog or the final read or validation error.
	// Storage/cancellation errors stop the run.
	OnCatalog      func(context.Context, CatalogResponse) (bool, error)
	RememberSample func(context.Context, int64)
	SelectSong     func(context.Context, int64) int64
	OnPlaybackURL  func(context.Context, PlaybackURLResponse)
	CachedSong     func(context.Context) int64
	CachedResource func(context.Context) string
}

// CheckConnectivity shares one flow across automatic, full and scoped checks.
// Full checks start independently when local samples are available; otherwise
// playback and resource checks wait only for the samples they need.
func CheckConnectivity(ctx context.Context, access ConnectivityAccess, business ConnectivityBusiness, operation Operation, publish func(Result)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var publishMu sync.Mutex
	emit := func(result Result) {
		publishMu.Lock()
		defer publishMu.Unlock()
		if ctx.Err() == nil {
			publish(result)
		}
	}
	checking := func(op Operation, route string) { emit(Result{Operation: op, Route: route, State: "checking"}) }
	checkCatalog := func() (int64, error) { return checkUdon(ctx, access, business, emit) }
	if operation == Catalog {
		_, _ = checkCatalog()
		return
	}

	type catalogResult struct {
		id  int64
		err error
	}
	type resourceSample struct {
		id     int64
		sample Sample
	}
	full := operation == ""
	wantPlayback := full || operation == PlaybackURL
	wantResource := full || operation == Resource

	type attemptedResource struct {
		url       string
		available bool
	}
	seen := make(map[string]attemptedResource)
	checkResource := func(id int64, sample Sample) bool {
		if prior, ok := seen[sample.Host]; ok && (prior.available || prior.url == sample.URL) {
			return prior.available
		}
		if ctx.Err() != nil {
			return false
		}
		checking(Resource, sample.Host)
		result := access.Resource(ctx, id, sample)
		if ctx.Err() != nil {
			return false
		}
		emit(result)
		available := result.State == "available"
		seen[sample.Host] = attemptedResource{sample.URL, available}
		return available
	}
	checkCachedResource := func() bool {
		if business.CachedResource == nil || ctx.Err() != nil {
			return false
		}
		saved, err := parseSample(business.CachedResource(ctx))
		return err == nil && checkResource(0, saved.sample())
	}
	// In a resource-only check, resolving a song is a fallback. The full check
	// still resolves playback independently while the saved address is tested.
	if operation == Resource && (checkCachedResource() || ctx.Err() != nil) {
		return
	}

	catalogDone := make(chan catalogResult, 1)
	samples := make(chan resourceSample, len(playbacksource.Entries()))
	var workers sync.WaitGroup
	if full {
		workers.Go(func() {
			id, err := checkCatalog()
			if err != nil {
				cancel()
			}
			catalogDone <- catalogResult{id, err}
		})
	}
	if wantResource {
		workers.Go(func() {
			if full {
				checkCachedResource()
			}
			for sample := range samples {
				checkResource(sample.id, sample.sample)
			}
			if len(seen) == 0 && ctx.Err() == nil {
				emit(Result{Operation: Resource, State: "skipped"})
			}
		})
	}
	workers.Go(func() {
		defer close(samples)
		var fallback int64
		if full && business.CachedSong != nil {
			fallback = business.CachedSong(ctx)
		}
		id := business.SelectSong(ctx, fallback)
		if id <= 0 && full {
			select {
			case catalog := <-catalogDone:
				if catalog.err != nil {
					return
				}
				if catalog.id > 0 {
					id = business.SelectSong(ctx, catalog.id)
				}
			case <-ctx.Done():
				return
			}
		}
		if id <= 0 {
			if wantPlayback && ctx.Err() == nil {
				emit(Result{Operation: PlaybackURL, State: "skipped"})
			}
			return
		}
		for _, route := range playbacksource.Entries() {
			if ctx.Err() != nil {
				return
			}
			if wantPlayback {
				checking(PlaybackURL, route.ID)
			}
			result, sample, response := access.Playback(ctx, id, route)
			if ctx.Err() != nil {
				return
			}
			if wantPlayback {
				emit(result)
			}
			if wantResource && sample != nil {
				select {
				case samples <- resourceSample{id, *sample}:
				case <-ctx.Done():
					return
				}
			}
			if response.URL != "" && ctx.Err() == nil {
				business.OnPlaybackURL(ctx, response)
			}
		}
	})
	workers.Wait()
}

// LogCatalogFailure reports the final outcome after all candidate retries.
// The caller also uses the classified error for catalog sync feedback.
func (r Result) LogCatalogFailure(mode string) error {
	stage, err := r.Stage, applog.SafeError(r.Err)
	if r.State == "invalid" {
		stage = "validate"
	}
	if err == nil {
		if r.HTTP != 0 && r.HTTP != http.StatusOK {
			stage, err = "headers", fmt.Errorf("清单接口返回 %d", r.HTTP)
		} else {
			err = fmt.Errorf("清单读取失败（%s）", r.State)
		}
	}
	err = upstreamrequest.AtStage(stage, nil, err)
	slog.Warn("曲库清单读取失败", "event_name", "catalog_source_failed", "source", catalogmeta.UdonURL,
		"state", r.State, "http", r.HTTP, "error", err, upstreamrequest.FailureFields(mode, err))
	return err
}

// Network failures leave independent playback checks running.
func checkUdon(ctx context.Context, access ConnectivityAccess, business ConnectivityBusiness, publish func(Result)) (int64, error) {
	publish(Result{Operation: Catalog, Route: catalogmeta.UdonRoute, State: "checking"})
	result, id, response := access.Catalog(ctx)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	publish(result)
	if result.State == "" || result.State == "canceled" || result.State == "runtime_retired" {
		return 0, nil
	}
	if result.State != "available" {
		response = CatalogResponse{Err: result.LogCatalogFailure(access.UpstreamMode)}
	}
	accepted, err := business.OnCatalog(ctx, response)
	if ctx.Err() != nil || errors.Is(err, cacheproxy.ErrLocalStorage) {
		return 0, errors.Join(err, ctx.Err())
	}
	if err != nil || !accepted || result.State != "available" {
		return 0, nil
	}
	if id > 0 && business.RememberSample != nil {
		business.RememberSample(ctx, id)
	}
	return id, nil
}
