package upstreamcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"still-wanna-dance/internal/catalogmeta"
)

func TestCatalogProbeRequiresCompleteStructure(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"empty group and unchecked fields", `{"time":"20261004235822","groups":{"contents":[{"songInfos":[]},{"major":false,"songInfos":[{},{"id":0,"volume":"bad"}]}]}}`, "available"},
		{"legacy field matching", `{"time":"old","time":"20261004235822","GROUPS":{"Contents":[{"SongInfos":[{}]}]}}`, "available"},
		{"missing second array", `{"time":"20261004235822","groups":{"contents":[{"songInfos":[{}]},{}]}}`, "invalid"},
		{"empty library", `{"time":"20261004235822","groups":{"contents":[{"songInfos":[]}]}}`, "invalid"},
		{"impossible date", strings.Replace(catalogFixture, "20261004", "20260230", 1), "invalid"},
		{"truncated", strings.TrimSuffix(catalogFixture, "}"), "invalid"},
		{"trailing value", catalogFixture + " {}", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
				return response(200, tc.body), nil
			}))
			r, paths := ProbeCatalog(t.Context(), []*http.Client{client}, DefaultPolicy(), catalogmeta.UdonURL)
			if r.State != tc.want || r.Bytes != int64(len(tc.body)) || (len(paths) == 1) != (tc.want == "available") {
				t.Fatal(r, len(paths))
			}
		})
	}
}

func TestCatalogProbeKeepsReadFailuresAndResumesAtSuccessfulPath(t *testing.T) {
	broken := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		body := io.MultiReader(strings.NewReader(catalogFixture), iotest.ErrReader(io.ErrUnexpectedEOF))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	}))
	r, _ := ProbeCatalog(t.Context(), []*http.Client{broken}, DefaultPolicy(), catalogmeta.UdonURL)
	if r.State != "network_error" || r.Stage != "body" || !errors.Is(r.Err, io.ErrUnexpectedEOF) {
		t.Fatal("a complete JSON value must not mask a failed response", r)
	}
	oversized := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: &countingBody{}}, nil
	}))
	r, _ = ProbeCatalog(t.Context(), []*http.Client{oversized}, DefaultPolicy(), catalogmeta.UdonURL)
	if r.State != "invalid" || !errors.Is(r.Err, ErrCatalogTooLarge) || r.Bytes != MaxCatalogBytes+1 {
		t.Fatal(r)
	}
	valid := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
		return response(200, catalogFixture), nil
	}))
	r, paths := ProbeCatalog(t.Context(), []*http.Client{oversized, valid, broken}, DefaultPolicy(), catalogmeta.UdonURL)
	if r.State != "available" || r.Err != nil || len(paths) != 2 || paths[0] != valid || paths[1] != broken {
		t.Fatal(r, paths)
	}
}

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
		result, id, catalog := CatalogPaths{Clients: clients}.ReadValidated(ctx, policy, catalogmeta.UdonURL)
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
	result, id, catalog := CatalogPaths{Clients: []*http.Client{oversized, valid}}.ReadValidated(ctx, policy, catalogmeta.UdonURL)
	if result.State != "available" || result.Err != nil || id != 42 || catalog.Err != nil {
		t.Fatalf("valid fallback did not supersede the oversized response: %+v", result)
	}
}

func TestValidatedCatalogRejectsIncompleteOrInvalidResponses(t *testing.T) {
	const revision = "20261004235822"
	for _, tc := range []struct{ name, body, wantTime string }{
		{"truncated", strings.TrimSuffix(catalogFixture, "}"), ""},
		{"trailing value", catalogFixture + " {}", ""},
		{"group type before time", `{"groups":{"contents":[{"major":false,"songInfos":[{"id":42}]}]},"TIME":"20261004235822"}`, revision},
		{"group type after time", `{"time":"20261004235822","groups":[]}`, revision},
		{"nested time", `{"groups":false,"other":{"time":"20261004235822"}}`, ""},
		{"invalid tail after type error", `{"time":"20261004235822","groups":[]`, ""},
		{"duplicate ID", strings.Replace(catalogFixture, `{"id":42}`, `{"id":42},{"id":42}`, 1), revision},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.OneByteReader(strings.NewReader(tc.body)))}, nil
			}))
			r, id, result := CatalogPaths{Clients: []*http.Client{client}}.ReadValidated(t.Context(), DefaultPolicy(), catalogmeta.UdonURL)
			if r.State != "invalid" || r.Bytes != int64(len(tc.body)) || r.CatalogTime != tc.wantTime || id != 0 ||
				result.Err == nil || result.Catalog.Revision != "" || len(result.Catalog.Songs) != 0 {
				t.Fatalf("observation=%+v id=%d response=%+v", r, id, result)
			}
		})
	}
}

func TestValidatedCatalogPreservesBodyErrors(t *testing.T) {
	for _, prefix := range []string{catalogFixture, `{"groups":false}`, "!"} {
		client := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
			body := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(io.ErrUnexpectedEOF))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
		}))
		r, id, result := CatalogPaths{Clients: []*http.Client{client}}.ReadValidated(t.Context(), DefaultPolicy(), catalogmeta.UdonURL)
		if r.State != "network_error" || r.Stage != "body" || !errors.Is(r.Err, io.ErrUnexpectedEOF) ||
			r.CatalogTime != "" || r.Bytes != int64(len(prefix)) || id != 0 || result.Received() {
			t.Fatalf("prefix=%q observation=%+v id=%d response=%+v", prefix, r, id, result)
		}
	}
}

func TestValidatedCatalogChecksSizeIncludingTrailingSpace(t *testing.T) {
	body := catalogFixture + strings.Repeat(" ", int(MaxCatalogBytes)+1-len(catalogFixture))
	for _, n := range []int64{MaxCatalogBytes, MaxCatalogBytes + 1} {
		client := requestClient(transportFunc(func(*http.Request) (*http.Response, error) {
			return response(200, body[:n]), nil
		}))
		r, id, result := CatalogPaths{Clients: []*http.Client{client}}.ReadValidated(t.Context(), DefaultPolicy(), catalogmeta.UdonURL)
		if r.Bytes != n {
			t.Fatalf("read %d bytes, want %d", r.Bytes, n)
		}
		if n == MaxCatalogBytes {
			if r.State != "available" || id != 42 || len(result.Catalog.Songs) != 1 {
				t.Fatal(r, id, result)
			}
		} else if !errors.Is(result.Err, ErrCatalogTooLarge) || r.CatalogTime != "" || id != 0 || len(result.Catalog.Songs) != 0 {
			t.Fatal(r, id, result)
		}
	}
}

func TestValidatedCatalogKeepsFieldErrorAfterFailedFallback(t *testing.T) {
	bad := strings.Replace(catalogFixture, `"id":42`, `"id":42,"volume":"bad"`, 1)
	invalid := requestClient(transportFunc(func(*http.Request) (*http.Response, error) { return response(200, bad), nil }))
	offline := requestClient(transportFunc(func(*http.Request) (*http.Response, error) { return nil, io.EOF }))
	feedback := 0
	CheckConnectivity(t.Context(), ConnectivityAccess{
		Catalog: func(ctx context.Context) (Result, int64, CatalogResponse) {
			return CatalogPaths{Clients: []*http.Client{invalid, offline}}.ReadValidated(ctx, DefaultPolicy(), catalogmeta.UdonURL)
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
	clients := []*http.Client{client}
	b.Run("structure", func(b *testing.B) {
		b.SetBytes(int64(len(fixture)))
		b.ReportAllocs()
		for b.Loop() {
			r, _ := ProbeCatalog(b.Context(), clients, DefaultPolicy(), catalogmeta.UdonURL)
			if r.State != "available" || r.CatalogTime != "20261115000000" {
				b.Fatal(r)
			}
		}
	})
	b.Run("full", func(b *testing.B) {
		b.SetBytes(int64(len(fixture)))
		b.ReportAllocs()
		for b.Loop() {
			r, id, result := CatalogPaths{Clients: clients}.ReadValidated(b.Context(), DefaultPolicy(), catalogmeta.UdonURL)
			if r.State != "available" || id == 0 || len(result.Catalog.Songs) != 10575 {
				b.Fatal(r, id, len(result.Catalog.Songs))
			}
		}
	})
}
