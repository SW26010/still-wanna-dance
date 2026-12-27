package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

type coldBusinessChannels struct {
	http.RoundTripper
	channels []upstreamrequest.Candidate
	ready    atomic.Bool
}

// Presets are visible immediately. Discovery adds the leased DNS path.
type playbackDNSChannels struct{ coldBusinessChannels }

func (p *playbackDNSChannels) Current(string) []upstreamrequest.Candidate {
	if !p.ready.Load() {
		return p.channels[1:]
	}
	return p.channels
}

func TestPlaybackUsesDNSAlongsideUnreachablePresets(t *testing.T) {
	for _, dnsIP := range []string{"192.0.2.100", "2001:db8::1"} {
		t.Run(dnsIP, func(t *testing.T) {
			c := testConsole(t)
			p := &playbackDNSChannels{}
			var attempts atomic.Int32
			var offline atomic.Bool
			p.channels = append(p.channels, upstreamrequest.Candidate{
				ID: "dns", IP: dnsIP, Mode: "direct", ValidUntil: time.Now().Add(time.Minute),
				Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
					attempts.Add(1)
					if offline.Load() {
						return nil, io.EOF
					}
					return automaticConnectivityResponse(r), nil
				}),
			})
			for i := range 7 {
				ip := fmt.Sprintf("192.0.2.%d", i+1)
				p.channels = append(p.channels, upstreamrequest.Candidate{
					ID: ip, IP: ip, Mode: "direct", Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
						attempts.Add(1)
						return nil, io.EOF
					}),
				})
			}
			c.client.Transport = p
			for i := range 64 {
				attempts.Store(0)
				if _, err := c.resolvePlayback(t.Context(), "42"); err != nil || !p.ready.Load() || attempts.Load() != 1 {
					t.Fatalf("query %d: discovered=%t attempts=%d err=%v", i, p.ready.Load(), attempts.Load(), err)
				}
			}
			offline.Store(true)
			attempts.Store(0)
			if _, err := c.resolvePlayback(t.Context(), "42"); err == nil || attempts.Load() != upstreamrequest.MaxOperationCandidates {
				t.Fatalf("all failed: attempts=%d err=%v", attempts.Load(), err)
			}
		})
	}
}

func TestColdCatalogUpdateCanUseAnotherMeasuredPath(t *testing.T) {
	for _, tc := range []struct {
		name      string
		firstErr  error
		republish bool
		wantState string
	}{
		{"invalid metadata", nil, false, "available"},
		{"expired DNS path", upstreamrequest.ErrUnavailable, false, "available"},
		{"replaced channel", upstreamrequest.ErrUnavailable, true, "channel_unavailable"},
		{"retired runtime", upstreamrequest.ErrRetired, false, "runtime_retired"},
		{"local capacity", upstreamrequest.ErrCapacity, false, "local_capacity"},
		{"canceled", context.Canceled, false, "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const body = `{"time":"20261123000000","groups":{"contents":[{"songInfos":[{"id":42}]}]}}`
				var calls [2]int
				p := &coldBusinessChannels{}
				channel := upstreamrequest.NewChannel()
				for i := range calls {
					p.channels = append(p.channels, upstreamrequest.Candidate{ID: fmt.Sprint(i), Mode: "direct", Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
						calls[i]++
						data := body
						if calls[i] == 1 {
							time.Sleep(time.Duration(i+1) * time.Second)
						} else if i == 0 {
							// The other path becomes healthy during the second read.
							time.Sleep(2 * time.Second)
							if tc.republish {
								// Same candidates, but the old read no longer owns the channel.
								channel.Publish(p)
							}
							if tc.firstErr != nil {
								return nil, tc.firstErr
							}
							data = strings.Replace(body, `"id":42`, `"id":0`, 1)
						}
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
					})})
				}
				channel.Publish(p)
				m, err := upstreamstate.NewMonitor(upstreamstate.Options{Channel: channel})
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				c := &Console{client: &http.Client{Transport: p}, monitor: m}
				c.settings.UpstreamMode = "direct"
				r, id, update := c.connectivityAccess().Catalog(t.Context())
				synctest.Wait() // A stopped read need not join the other probe.
				if tc.wantState != "available" {
					if r.State != tc.wantState || !errors.Is(r.Err, tc.firstErr) || calls != [2]int{2, 1} {
						t.Fatalf("unexpected fallback: calls=%v state=%s err=%v", calls, r.State, r.Err)
					}
					return
				}
				if r.State != "available" || update.Err != nil || id != 42 || calls != [2]int{2, 2} {
					t.Fatalf("cold update did not use measured fallback: calls=%v state=%s id=%d err=%v", calls, r.State, id, update.Err)
				}
				if r.Latency != 3*time.Second || r.Duration != 3*time.Second {
					t.Fatalf("business observation lost earlier attempts: latency %v, duration %v", r.Latency, r.Duration)
				}
			})
		})
	}
}

func TestPrimaryCatalogSharesFirstMeasuredPath(t *testing.T) {
	for _, winnerIsDNS := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			const body = `{"time":"20261123000000","groups":{"contents":[{"songInfos":[{"id":42}]}]}}`
			release := make(chan struct{})
			var calls atomic.Int32
			var warm atomic.Bool
			var firstWarmPath atomic.Int32
			var allFailed atomic.Bool
			p := &coldBusinessChannels{}
			for i := range 2 {
				path := upstreamrequest.Candidate{ID: []string{"winner", "challenger"}[i], Mode: "direct"}
				if (i == 0) == winnerIsDNS {
					path.ValidUntil = time.Now().Add(time.Hour)
				}
				path.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
					calls.Add(1)
					if allFailed.Load() {
						return nil, io.EOF
					}
					if !warm.Load() {
						if i == 1 {
							select {
							case <-r.Context().Done():
								return nil, r.Context().Err()
							case <-time.After(4 * time.Second):
							}
						} else {
							select {
							case <-release:
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
					} else if firstWarmPath.CompareAndSwap(0, int32(i+1)) {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Replace(body, `"id":42`, `"id":42,"volume":"bad"`, 1)))}, nil
					} else if firstWarmPath.Load() == int32(i+1) {
						t.Error("catalog retry repeated the invalid path")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				p.channels = append(p.channels, path)
			}
			channel := upstreamrequest.NewChannel()
			channel.Publish(p)
			m, err := upstreamstate.NewMonitor(upstreamstate.Options{Channel: channel})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			c := &Console{client: &http.Client{Transport: p}, monitor: m}
			c.settings.UpstreamMode = "direct"
			read := make(chan error, 1)
			go func() {
				snapshot := c.fetchCatalogSnapshot(t.Context())
				err := snapshot.Err
				if err == nil && len(snapshot.Catalog.Songs) != 1 {
					err = errors.New("missing song")
				}
				read <- err
			}()
			diagnostic := make(chan bool, 1)
			go func() {
				r, id, _ := c.connectivityAccess().Catalog(t.Context())
				diagnostic <- r.State == "available" && id == 42
			}()
			ctx, cancel := context.WithCancel(t.Context())
			canceled := make(chan error, 1)
			go func() { canceled <- m.CatalogPaths(ctx).Check.Err }()
			synctest.Wait()
			cancel()
			if err := <-canceled; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			close(release)
			if err := <-read; err != nil {
				t.Fatal(err)
			}
			// The two cold readers share the route check and independently load their snapshots.
			if !<-diagnostic || calls.Load() != 4 || !m.Snapshot().Checking {
				t.Fatalf("cold readers did not share the first path: calls=%d", calls.Load())
			}
			time.Sleep(5 * time.Second)
			synctest.Wait()
			warm.Store(true)
			// An additional unmeasured path must not enter the foreground retry list.
			p.channels = append(p.channels, upstreamrequest.Candidate{ID: "unknown", Mode: "direct", Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
				t.Error("foreground tried an unmeasured path")
				return nil, io.EOF
			})})
			if err := c.fetchCatalogSnapshot(t.Context()).Err; err != nil || calls.Load() != 6 {
				t.Fatalf("warm validation fallback: calls=%d err=%v", calls.Load(), err)
			}
			allFailed.Store(true)
			if err := c.fetchCatalogSnapshot(t.Context()).Err; err == nil || calls.Load() != 8 {
				t.Fatalf("failed verified paths: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

// The real Pool sees an empty DNS cache until it requests address discovery.
type coldCandidateDNS struct {
	*fixtureDNS
	answers []string
}

func (d *coldCandidateDNS) Addresses(ctx context.Context, host string) ([]upstreamrequest.Address, error) {
	d.queries.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.seed(host, d.answers...)
	return d.CurrentAddresses(host), nil
}

func TestUnmeasuredOperationClientsRespectModes(t *testing.T) {
	for _, cache := range []string{"cold", "warm"} {
		t.Run(cache, func(t *testing.T) {
			for _, mode := range []string{"direct", "proxy"} {
				t.Run(mode, func(t *testing.T) {
					c := testConsole(t)
					dns := &coldCandidateDNS{fixtureDNS: testDNS(c), answers: []string{"192.0.2.1", "2001:db8::1", "192.0.2.2", "2001:db8::2", "192.0.2.3", "2001:db8::3"}}
					if cache == "warm" {
						dns.seed("catalog.invalid", dns.answers...)
					}
					c.dns = dns
					s := c.settings
					s.UpstreamMode, s.ProxyBackend = mode, "external-socks5"
					s.SOCKS5Address = "127.0.0.1:9" // Selection must not dial the configured proxy.
					_, client, err := c.networkFor(s)
					if err != nil {
						t.Fatal(err)
					}
					c.client.Transport.(interface{ Retire() }).Retire()
					c.client, c.settings = client, s
					clients := c.operationClients(context.Background(), upstreamstate.Catalog, upstreamstate.Constraints{Entry: "https://catalog.invalid/list"})
					if mode == "proxy" {
						if len(clients) != 1 || clients[0] != client || dns.queries.Load() != 0 {
							t.Fatal("proxy must use the active client without DNS or candidate selection")
						}
						return
					}
					var direct, proxy int
					seen := make(map[string]bool)
					for _, client := range clients {
						id := client.Transport.(interface{ ChannelID() string }).ChannelID()
						if seen[id] {
							t.Fatal("duplicate fallback", id)
						}
						seen[id] = true
						if strings.HasPrefix(id, "direct/") {
							direct++
						} else {
							proxy++
						}
					}
					wantDirect, wantProxy := 6, 0
					if mode == "proxy" {
						wantDirect, wantProxy = 0, 1
					}
					if direct != wantDirect || proxy != wantProxy || len(clients) > upstreamrequest.MaxOperationCandidates {
						t.Fatalf("mode=%s direct=%d proxy=%d", mode, direct, proxy)
					}
					if mode == "proxy" && dns.queries.Load() != 0 {
						t.Fatal("forced proxy queried target DNS")
					}
					if cache == "cold" && mode != "proxy" && dns.queries.Load() != 1 {
						t.Fatal("cold direct membership was not discovered")
					}
				})
			}
		})
	}
}

func TestColdCatalogCancellationStopsDiscovery(t *testing.T) {
	c := testConsole(t)
	channels := &coldBusinessChannels{RoundTripper: catalogTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("canceled discovery attempted an HTTP request")
		return nil, nil
	})}
	c.client.Transport, c.catalogURL = channels, "https://catalog.invalid/list"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.fetchCatalogSnapshot(ctx).Err; !errors.Is(err, context.Canceled) || channels.ready.Load() {
		t.Fatalf("ready=%v err=%v", channels.ready.Load(), err)
	}
}

func (p *coldBusinessChannels) Candidates(ctx context.Context, _ string) ([]upstreamrequest.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.ready.Store(true)
	return p.channels, nil
}
func (p *coldBusinessChannels) Current(string) []upstreamrequest.Candidate {
	if !p.ready.Load() {
		return nil
	}
	return p.channels
}
func (*coldBusinessChannels) Changed() <-chan struct{} { return nil }

func TestColdCatalogFallsBackAfterTLSFailure(t *testing.T) {
	c := testConsole(t)
	var first, second atomic.Int32
	good := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		writeTestCatalog(w, map[int]string{42: "video"})
	}))
	defer good.Close()
	// Accept TCP, then close during the TLS handshake, matching the real EOF.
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
			first.Add(1)
			conn.Close()
		}
	}()
	failed := good.Client().Transport.(*http.Transport).Clone()
	failed.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, bad.Addr().String())
	}
	defer failed.CloseIdleConnections()
	c.catalogURL = good.URL
	c.client = good.Client()
	c.client.Transport = &coldBusinessChannels{RoundTripper: failed, channels: []upstreamrequest.Candidate{
		{ID: "direct/fixture/::1", Mode: "direct", Transport: failed},
		{ID: "direct/fixture/127.0.0.1", Mode: "direct", Transport: good.Client().Transport},
	}}
	snapshot := c.fetchCatalogSnapshot(context.Background())
	// A failed TLS candidate advances to the next candidate without downgrading.
	if snapshot.Err != nil || len(snapshot.Catalog.Songs) != 1 || first.Load() != 1 || second.Load() != 1 {
		t.Fatalf("songs=%d first=%d second=%d err=%v", len(snapshot.Catalog.Songs), first.Load(), second.Load(), snapshot.Err)
	}
}

func TestColdDirectBusinessDiscoversPath(t *testing.T) {
	for _, operation := range []string{"catalog", "playback"} {
		t.Run(operation, func(t *testing.T) {
			c := testConsole(t)
			var requests atomic.Int32
			const playback = "https://play.udon.dance/files/1/42-video.mp4?e=0123456789abcdef0123456789abcdef&s=12"
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if operation == "catalog" {
					writeTestCatalog(w, map[int]string{42: "video"})
				} else {
					http.Redirect(w, r, playback, http.StatusFound)
				}
			}))
			defer origin.Close()
			dns := &coldCandidateDNS{fixtureDNS: testDNS(c), answers: []string{"127.0.0.1"}}
			c.dns = dns
			s := c.settings
			s.UpstreamMode = "direct"
			_, client, err := c.networkFor(s)
			if err != nil {
				t.Fatal(err)
			}
			c.client.Transport.(interface{ Retire() }).Retire()
			c.client, c.settings = client, s
			c.apiBase = strings.Replace(origin.URL, "127.0.0.1", "catalog.invalid", 1)
			c.catalogURL = c.apiBase + "/catalog"
			current := client.Transport.(upstreamrequest.Candidates).Current(c.catalogURL)
			if len(current) != 0 || dns.queries.Load() != 0 || c.monitor != nil {
				t.Fatal("fixture is not cold direct")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if operation == "catalog" {
				snapshot := c.fetchCatalogSnapshot(ctx)
				if snapshot.Err != nil || len(snapshot.Catalog.Songs) != 1 {
					t.Fatalf("songs=%d err=%v", len(snapshot.Catalog.Songs), snapshot.Err)
				}
			} else {
				target, err := c.resolveSongURL(ctx, 42)
				if err != nil || target != playback {
					t.Fatalf("target=%q err=%v", target, err)
				}
			}
			if requests.Load() != 1 || dns.queries.Load() != 1 {
				t.Fatalf("direct requests=%d DNS queries=%d", requests.Load(), dns.queries.Load())
			}
		})
	}
}
