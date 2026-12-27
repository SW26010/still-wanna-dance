package console

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamcheck"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

func TestMonitorChecksCatalogStructureWithoutSynchronizing(t *testing.T) {
	c := testConsole(t)
	body := `{"time":"20261123000000","groups":{"contents":[{"songInfos":[{"id":0,"volume":"bad"},{"id":0}]}]}}`
	c.requestChannel.Publish(monitorTestChannels{catalogTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	m, err := c.newUpstreamMonitor(upstreamstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.CheckSelected(t.Context(), upstreamstate.CheckCatalog); err != nil {
		t.Fatal(err)
	}
	if path, ok := m.Recommended(upstreamstate.Catalog); !ok || path.Result.CatalogTime != "20261123000000" {
		t.Fatal("structurally readable catalog did not supply a route", path.Result)
	}
	if status := c.catalogSyncSnapshotLocked(); status.Error != "" {
		t.Fatalf("route check changed sync status: %q", status.Error)
	}
	body = monitorSongBody("20261124000000", "valid")
	if err := m.CheckSelected(t.Context(), upstreamstate.CheckCatalog); err != nil {
		t.Fatal(err)
	}
	if status, err := c.store.CatalogStatus(t.Context()); err != nil || status.Revision != "" {
		t.Fatal("route check wrote a catalog", status, err)
	}
}

func TestMonitorSamplesCurrentLocalCatalogWithoutFetchingIt(t *testing.T) {
	c := testConsole(t)
	ctx := t.Context()
	var ids []string
	c.requestChannel.Publish(catalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/Api/Songs/play" {
			t.Error("unexpected prerequisite", r.URL.Path)
		}
		ids = append(ids, r.URL.Query().Get("id"))
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	}))
	m, err := c.newUpstreamMonitor(upstreamstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	check := func() {
		t.Helper()
		if err := m.CheckSelected(ctx, upstreamstate.CheckPlayback); err != nil {
			t.Fatal(err)
		}
	}
	check() // No local songs.
	if err := c.store.SyncCatalog(ctx, monitorNames("20261101000000", "local").Catalog); err != nil {
		t.Fatal(err)
	}
	check()
	check()
	check()
	if err := c.store.SyncCatalog(ctx, monitorSong("20261102000000", "only").Catalog); err != nil {
		t.Fatal(err)
	}
	check()
	if got := strings.Join(ids, ","); got != "1,2,1,1" {
		t.Fatal("expected rotation over current members even after 404s", got)
	}
}

func TestCatalogCheckSkipsSongValidationOnlyForAcceptedRevisions(t *testing.T) {
	c := testConsole(t)
	ctx := t.Context()
	c.settings.UpstreamMode = "proxy"
	var calls int
	var body string
	c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	check := func(revision, song, wantState, wantLocal string, wantCalls int) {
		t.Helper()
		body = fmt.Sprintf(`{"time":%q,"groups":{"contents":[{"songInfos":[%s]}]}}`, revision, song)
		calls = 0
		var last upstreamcheck.Result
		upstreamcheck.CheckConnectivity(ctx, c.connectivityAccess(), upstreamcheck.ConnectivityBusiness{OnCatalog: c.syncCatalog}, upstreamcheck.Catalog, func(r upstreamcheck.Result) { last = r })
		status, err := c.store.CatalogStatus(ctx)
		if err != nil || status.Revision != wantLocal || last.State != wantState || last.CatalogTime != revision || calls != wantCalls {
			t.Fatalf("remote %s: %+v local %+v, %v, requests %d", revision, last, status, err, calls)
		}
		if warning := c.metadata.CatalogError(); (warning == "") != (wantState == "available") {
			t.Fatalf("remote %s: unexpected warning %q", revision, warning)
		}
	}
	const current, next = "20261101000000", "20261102000000"
	check(current, `{"id":0}`, "invalid", "", 1)
	check(current, `{"id":1}`, "available", current, 1)
	check(next, `{"id":2,"volume":"bad"}`, "invalid", current, 2)
	check(current, `{"id":0}`, "available", current, 1)
	check("20261031000000", `{}`, "available", current, 1)
	check(next, `{"id":2}`, "available", next, 2)
	check(next, `{"id":0}`, "available", next, 1)
	if id, err := c.store.CatalogSampleSong(ctx, 0); err != nil || id != 2 {
		t.Fatal("unchanged response replaced accepted members", id, err)
	}
}

func TestCatalogSyncDirectFallbackPreservesMissingSong(t *testing.T) {
	const missing int64 = 900001
	for _, failure := range []string{"disconnect", "http_status", "invalid_body"} {
		t.Run(failure, func(t *testing.T) {
			c := testConsole(t)
			ctx := t.Context()
			if err := c.store.SyncCatalog(ctx, cacheproxy.Catalog{Revision: "20251031000000", Songs: []cacheproxy.CatalogSong{{ID: 42}, {ID: missing}}}); err != nil {
				t.Fatal(err)
			}
			address := func(id int64) string {
				return fmt.Sprintf("https://play.udon.dance/files/1/%d-video.mp4?e=%032x&s=1234", id, id)
			}
			if err := c.store.ObserveSongURL(ctx, cacheproxy.PlaybackObservation{SongID: 42, URL: address(42), Node: "cf"}); err != nil {
				t.Fatal(err)
			}
			var rejected, catalogs, playback, resources atomic.Int32
			good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/Api/Songs/play":
					playback.Add(1)
					if r.URL.Query().Get("id") != fmt.Sprint(missing) {
						t.Error("retried a sampled song instead of the missing metadata", r.URL.Query())
					}
					w.Header().Set("Location", address(missing))
					w.WriteHeader(http.StatusFound)
				case "/Api/Songs/list":
					catalogs.Add(1)
					// Selection and sync run concurrently. Keep the missing song eligible in both revisions.
					fmt.Fprintf(w, `{"time":"20261031000000","groups":{"contents":[{"songInfos":[{"id":42},{"id":%d}]}]}}`, missing)
				default:
					resources.Add(1)
					if r.Header.Get("Range") != "bytes=0-0" {
						t.Error("resource check exceeded lightweight scope", r.Header)
					}
					w.Header().Set("Content-Range", "bytes 0-0/1234")
					w.WriteHeader(http.StatusPartialContent)
					io.WriteString(w, "x")
				}
			}))
			defer good.Close()
			goodHTTPS := httptest.NewTLSServer(good.Config.Handler)
			defer goodHTTPS.Close()
			healthy := good.Client().Transport.(*http.Transport).Clone()
			healthy.TLSClientConfig = goodHTTPS.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			healthy.TLSClientConfig.ServerName = "127.0.0.1"
			healthy.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				target := good.Listener.Addr().String()
				if strings.HasSuffix(address, ":443") {
					target = goodHTTPS.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, network, target)
			}
			defer healthy.CloseIdleConnections()
			failed := healthy.Clone()
			defer failed.CloseIdleConnections()
			if failure == "disconnect" {
				// TCP succeeds, then the peer closes during TLS or HTTP exchange.
				bad, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer bad.Close()
				go func() {
					for {
						conn, err := bad.Accept()
						if err != nil {
							return
						}
						rejected.Add(1)
						conn.Close()
					}
				}()
				failed.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, bad.Addr().String())
				}
			} else {
				bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					rejected.Add(1)
					if failure == "http_status" {
						w.WriteHeader(http.StatusServiceUnavailable)
					} else if r.URL.Path == "/Api/Songs/play" {
						w.Header().Set("Location", "https://play.udon.dance/not-a-video")
						w.WriteHeader(http.StatusFound)
					} else {
						io.WriteString(w, `{"invalid":true}`)
					}
				}))
				defer bad.Close()
				badHTTPS := httptest.NewTLSServer(bad.Config.Handler)
				defer badHTTPS.Close()
				failed.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					target := bad.Listener.Addr().String()
					if strings.HasSuffix(address, ":443") {
						target = badHTTPS.Listener.Addr().String()
					}
					return (&net.Dialer{}).DialContext(ctx, network, target)
				}
			}
			c.client.Transport = &coldBusinessChannels{RoundTripper: failed, channels: []upstreamrequest.Candidate{
				{ID: "direct/fixture/::1", Mode: "direct", Transport: failed},
				{ID: "direct/fixture/127.0.0.1", Mode: "direct", Transport: healthy},
			}}
			c.requestRevision = c.requestChannel.Publish(c.client.Transport.(upstreamrequest.Candidates))
			// Only the catalog may sample. No periodic checks or playback probes.
			c.mu.Lock()
			n, err := c.networkDiagnosticsLocked()
			if err == nil {
				err = n.startAutomatic()
			}
			c.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			waitCatalogSync(t, c)
			// The first valid catalog unblocks sync before slower route probes finish.
			monitor := waitMonitor(t, c)
			urls, err := c.store.SongURLs(ctx, missing, "cf")
			if err != nil || len(urls) != 1 || urls[0].URL != address(missing) {
				t.Fatalf("missing metadata was not stored: urls=%v err=%v", urls, err)
			}
			status, err := c.store.CatalogStatus(ctx)
			// The healthy path supplies a revision and a full update. Catalog,
			// playback and resource each try the failed path only once.
			if err != nil || status.Source != cacheproxy.UdonCatalogURL || status.Revision != "20261031000000" || catalogs.Load() != 2 || playback.Load() != 1 || rejected.Load() != 3 {
				t.Fatalf("catalog=%+v err=%v catalog requests=%d playback=%d rejected=%d", status, err, catalogs.Load(), playback.Load(), rejected.Load())
			}
			if resources.Load() != 1 {
				t.Fatal("resource check did not reuse the resolved URL", resources.Load())
			}
			if monitor.Scheduled || c.service != nil {
				t.Fatal("metadata synchronization started periodic checks or the media engine")
			}
		})
	}
}
