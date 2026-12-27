package upstreamcheck

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
)

func TestPlaybackDeadlineKeepsCompletedHTTPFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stalled := requestClient(transportFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}))
		restricted := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
			return response(http.StatusTooManyRequests, ""), nil
		}))
		policy := DefaultPolicy()
		policy.RequestTimeout = 10 * time.Second
		start := time.Now()
		r, sample, address := ProbePlayback(t.Context(), []*http.Client{stalled, restricted}, policy, 42, playbacksource.Entries()[0])
		if r.State != "restricted" || r.HTTP != http.StatusTooManyRequests || !r.Responded || r.Latency != 5*time.Second || !r.ObservedAt.Equal(start.Add(r.Latency)) {
			t.Fatalf("lost completed HTTP response: %+v", r)
		}
		if !errors.Is(r.Err, context.DeadlineExceeded) || r.Duration != policy.RequestTimeout || sample != nil || address.URL != "" {
			t.Fatalf("wrong query outcome: %+v", r)
		}
	})
}

func TestConnectivityReadsOnlyHTTPSUdon(t *testing.T) {
	for _, failure := range []error{nil, cacheproxy.ErrLocalStorage} {
		var calls, writes int
		var sample int64
		client := requestClient(transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != catalogmeta.UdonURL {
				t.Fatal(r.URL)
			}
			return response(200, catalogFixture), nil
		}))
		access := ConnectivityAccess{Catalog: func(ctx context.Context) (Result, int64, CatalogResponse) {
			return CatalogPaths{Clients: []*http.Client{client}}.ReadValidated(ctx, DefaultPolicy(), catalogmeta.UdonURL)
		}}
		business := ConnectivityBusiness{
			OnCatalog: func(_ context.Context, response CatalogResponse) (bool, error) {
				writes++
				if len(response.Catalog.Songs) != 1 {
					t.Fatal("expected one validated catalog")
				}
				return failure == nil, failure
			},
			RememberSample: func(_ context.Context, id int64) { sample = id },
		}
		var results []Result
		id, err := checkUdon(t.Context(), access, business, func(r Result) { results = append(results, r) })
		if calls != 1 || writes != 1 || len(results) != 2 || results[0].State != "checking" || results[1].State != "available" || results[1].Route != catalogmeta.UdonRoute {
			t.Fatal(calls, writes, results)
		}
		if !errors.Is(err, failure) || id != sample || (failure == nil && id != 42) || (failure != nil && id != 0) {
			t.Fatal(id, sample, err)
		}
	}
}
