package upstreamcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"still-wanna-dance/internal/catalogmeta"
)

func TestValidatedCatalogReportsOversizeAndTriesNextPath(t *testing.T) {
	var body *countingBody
	oversized := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		body = &countingBody{}
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	}))
	ctx := t.Context()
	policy := DefaultPolicy()
	unavailable := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusServiceUnavailable, ""), nil
	}))
	offline := requestClient(transportFunc(func(*http.Request) (*http.Response, error) { return nil, io.EOF }))
	for _, clients := range [][]*http.Client{{oversized}, {oversized, unavailable}, {oversized, offline}} {
		result, id, catalog := ReadValidatedCatalog(ctx, clients, policy, catalogmeta.UdonURL)
		if result.State != "invalid" || !errors.Is(result.Err, ErrCatalogTooLarge) || id != 0 || !errors.Is(catalog.Err, ErrCatalogTooLarge) {
			t.Fatalf("unexpected oversized catalog observation: %+v, response error: %v", result, catalog.Err)
		}
		if got := body.read.Load(); got != MaxCatalogBytes+1 {
			t.Fatalf("read %d bytes, want %d", got, MaxCatalogBytes+1)
		}
	}
	valid := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, catalogFixture), nil
	}))
	result, id, catalog := ReadValidatedCatalog(ctx, []*http.Client{oversized, valid}, policy, catalogmeta.UdonURL)
	if result.State != "available" || result.Err != nil || id != 42 || catalog.Err != nil {
		t.Fatalf("valid fallback did not supersede the oversized response: %+v", result)
	}
}

func TestValidatedCatalogKeepsFieldErrorAfterFailedFallback(t *testing.T) {
	bad := strings.Replace(catalogFixture, `"id":42`, `"id":42,"volume":"bad"`, 1)
	invalid := requestClient(transportFunc(func(*http.Request) (*http.Response, error) { return response(200, bad), nil }))
	offline := requestClient(transportFunc(func(*http.Request) (*http.Response, error) { return nil, io.EOF }))
	feedback := 0
	CheckConnectivity(t.Context(), ConnectivityAccess{
		Catalog: func(ctx context.Context) (Result, int64, CatalogResponse) {
			return ReadValidatedCatalog(ctx, []*http.Client{invalid, offline}, DefaultPolicy(), catalogmeta.UdonURL)
		},
	}, ConnectivityBusiness{OnCatalog: func(_ context.Context, response CatalogResponse) (bool, error) {
		feedback++
		if response.Err == nil || !strings.Contains(response.Err.Error(), "volume") {
			t.Fatal("lost invalid catalog response")
		}
		return false, response.Err
	}}, Catalog, func(Result) {})
	if feedback != 1 {
		t.Fatalf("got %d sync feedback calls", feedback)
	}
}

// Exercise the parsing stages of a successful probe and sync,
// without including network latency or database writes in the measurement.
func BenchmarkCatalogDetectionParsing(b *testing.B) {
	var body strings.Builder
	body.WriteString(`{"time":"20261115000000","groups":{"contents":[{"groupName":"group","major":"major","songInfos":[`)
	for i := 1; i <= 10575; i++ {
		if i > 1 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id":%d,"name":"synthetic song","artist":"artist","dancer":"dancer","playerCount":2,"volume":0.35,"start":0,"end":180,"flip":false,"rpe":5,"tag":["tag"]`, i)
		body.WriteString(`,"double_width":false,"skip_random":0,"disable_public":0,"shader_motion":[]}`)
	}
	body.WriteString(`]}]}}`)
	fixture := body.String()
	client := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		return response(200, fixture), nil
	}))
	b.SetBytes(int64(len(fixture)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		o, id, result := probeCatalogDataAt(context.Background(), client, DefaultPolicy(), catalogmeta.UdonURL)
		if o.state != "available" || id == 0 {
			b.Fatal(o, id)
		}
		if result.Err != nil || len(result.Catalog.Songs) != 10575 {
			b.Fatal(len(result.Catalog.Songs), result.Err)
		}
	}
}
