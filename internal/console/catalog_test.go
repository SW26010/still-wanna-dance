package console

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func (f catalogTransport) Changed() <-chan struct{}                          { return nil }
func (f catalogTransport) Candidates(_ context.Context, target string) ([]upstreamrequest.Candidate, error) {
	return f.Current(target), nil
}
func (f catalogTransport) Current(target string) []upstreamrequest.Candidate {
	u, _ := url.Parse(target)
	return []upstreamrequest.Candidate{{ID: "direct/" + u.Hostname() + "/192.0.2.1", Host: u.Hostname(), Mode: "direct", IP: "192.0.2.1", Transport: f}}
}

func TestProxyCatalogReportsOversizedResponse(t *testing.T) {
	c := &Console{catalogURL: catalogmeta.UdonURL}
	c.settings.UpstreamMode = "proxy"
	c.client = &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != catalogmeta.UdonURL {
			t.Fatalf("unexpected catalog URL: %s", r.URL)
		}
		body := strings.NewReader(strings.Repeat(" ", int(upstreamcheck.MaxCatalogBytes)+1))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})}
	if err := c.fetchCatalogSnapshot(t.Context()).Err; err == nil || err.Error() != "清单过大" {
		t.Fatalf("unexpected refresh error: %v", err)
	}
}

func TestCatalogFailureStages(t *testing.T) {
	for _, tc := range []struct{ name, stage string }{
		{"503", "headers"}, {"truncated", "body"}, {"oversized", "validate"}, {"malformed", "validate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := automaticTestConsole(t)
			c.catalogURL = catalogmeta.UdonURL
			c.settings.ProxyBackend = "external-socks5"
			good := monitorSong("20261101000000", "local")
			if _, err := c.syncCatalog(t.Context(), good); err != nil {
				t.Fatal(err)
			}
			c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
				resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("invalid catalog")), Request: r}
				switch tc.name {
				case "503":
					resp.StatusCode = http.StatusServiceUnavailable
				case "truncated":
					resp.Body = truncatedCatalogBody{}
				case "oversized":
					resp.Body = io.NopCloser(strings.NewReader(strings.Repeat(" ", int(upstreamcheck.MaxCatalogBytes)+1)))
				}
				return resp, nil
			})}
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(applog.New(&logs, applog.Info))
			defer slog.SetDefault(previous)

			if err := c.controlNetworkConnectivityOperation(false, upstreamcheck.Catalog); err != nil {
				t.Fatal(err)
			}
			<-connectivityDoneForTest(c.networkDiagnostics)
			rows := connectivitySnapshot(c).Results
			warning := c.metadata.CatalogError()
			if len(rows) != 1 || rows[0].State != "failed" || warning == "" {
				t.Fatalf("diagnostics=%+v catalog error=%q", rows, warning)
			}
			if err := c.refreshLocalCatalog(t.Context()); err == nil || warning != err.Error() {
				t.Fatalf("diagnostics=%q manual=%v", warning, err)
			}
			for _, field := range []string{"event_name=catalog_source_failed", "upstream_mode=external-socks5", "upstream_stage=" + tc.stage, "upstream_reason=failed"} {
				if strings.Count(logs.String(), field) != 2 {
					t.Fatalf("expected %s once per check: %s", field, logs.String())
				}
			}
			if status, err := c.store.CatalogStatus(t.Context()); err != nil || status.Revision != good.Catalog.Revision {
				t.Fatal("failed checks changed local catalog", status, err)
			}
		})
	}
}

type truncatedCatalogBody struct{}

func (truncatedCatalogBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (truncatedCatalogBody) Close() error             { return nil }

func TestCatalogTruncatedBodyDoesNotDowngrade(t *testing.T) {
	var schemes []string
	c := &Console{settings: Settings{UpstreamMode: "proxy"}, catalogURL: catalogmeta.UdonURL}
	c.client = &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		schemes = append(schemes, r.URL.Scheme)
		body := io.ReadCloser(io.NopCloser(strings.NewReader(testCatalogBody("20261004235822", map[int]string{1: "body"}))))
		if r.URL.Scheme == "https" {
			body = truncatedCatalogBody{}
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: body, Request: r}, nil
	})}
	snapshot := c.fetchCatalogSnapshot(context.Background())
	if !errors.Is(snapshot.Err, io.ErrUnexpectedEOF) || len(snapshot.Catalog.Songs) != 0 || len(schemes) != 1 || schemes[0] != "https" {
		t.Fatal(snapshot.Catalog, schemes, snapshot.Err)
	}
}

func TestCatalogBodyRespectsTimeout(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"time":`)
		w.(http.Flusher).Flush()
		time.Sleep(60 * time.Millisecond)
		fmt.Fprint(w, strings.TrimPrefix(testCatalogBody("20261004235822", map[int]string{1: "body"}), `{"time":`))
	}))
	defer s.Close()
	c := testConsole(t)
	c.catalogURL = s.URL
	c.client = s.Client()
	c.client.Timeout = 20 * time.Millisecond
	snapshot := c.fetchCatalogSnapshot(context.Background())
	if !errors.Is(snapshot.Err, context.DeadlineExceeded) || len(snapshot.Catalog.Songs) != 0 {
		t.Fatalf("songs=%v error=%v", snapshot.Catalog.Songs, snapshot.Err)
	}
	if c.client.Timeout != 20*time.Millisecond {
		t.Fatal("changed shared timeout")
	}
}

func TestCatalogBodyCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"time":`)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	}))
	defer s.Close()
	c := testConsole(t)
	c.catalogURL = s.URL
	c.client = s.Client()
	err := c.fetchCatalogSnapshot(ctx).Err
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}

func TestCatalogTruncatedBodyIsNotFormatError(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		fmt.Fprint(w, `{"time":`)
	}))
	defer s.Close()
	c := testConsole(t)
	c.catalogURL = s.URL
	c.client = s.Client()
	err := c.fetchCatalogSnapshot(context.Background()).Err
	if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%v", err)
	}
}

func TestLiveCatalogCompleteBody(t *testing.T) {
	if os.Getenv("SWD_LIVE_CATALOG") != "1" {
		t.Skip("opt-in live catalog request")
	}
	c := testConsole(t)
	c.catalogURL = catalogmeta.UdonURL
	started := time.Now()
	snapshot := c.fetchCatalogSnapshot(context.Background())
	if snapshot.Err != nil {
		t.Fatal(snapshot.Err)
	}
	t.Logf("catalog songs=%d elapsed=%s", len(snapshot.Catalog.Songs), time.Since(started))
}
