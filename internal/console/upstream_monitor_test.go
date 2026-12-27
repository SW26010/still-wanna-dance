package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

type monitorTestChannels struct{ http.RoundTripper }

func fixedPlaybackSong(id int64) func(context.Context, int64) int64 {
	return func(context.Context, int64) int64 { return id }
}

type statusReadChannels struct {
	monitorTestChannels
	onRead func()
}

func (p statusReadChannels) Current(target string) []upstreamrequest.Candidate {
	p.onRead()
	return p.monitorTestChannels.Current(target)
}

func TestStatusReadsMonitorOutsideConsoleLock(t *testing.T) {
	c := testConsole(t)
	reads := 0
	ch := upstreamrequest.NewChannel()
	ch.Publish(statusReadChannels{onRead: func() {
		reads++
		if !c.mu.TryLock() {
			t.Error("status held the console lock while reading candidates")
			return
		}
		c.mu.Unlock()
	}})
	m, err := upstreamstate.NewMonitor(upstreamstate.Options{Channel: ch})
	if err != nil {
		t.Fatal(err)
	}
	c.monitor = m
	summary := httptest.NewRecorder()
	c.ServeHTTP(summary, httptest.NewRequest("GET", "http://"+c.address+"/api/status?view=summary", nil))
	var fields map[string]json.RawMessage
	if summary.Code != http.StatusOK || json.Unmarshal(summary.Body.Bytes(), &fields) != nil ||
		fields["settings"] == nil || fields["upstreamMonitor"] != nil || fields["downloadRoutes"] != nil || reads != 0 {
		t.Fatalf("summary status=%d candidate reads=%d", summary.Code, reads)
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
	if w.Code != http.StatusOK || reads == 0 {
		t.Fatalf("status=%d candidate reads=%d", w.Code, reads)
	}
}

func TestNetworkStatusGroupsSourcesByOperationAndRoute(t *testing.T) {
	shared := []upstreamrequest.ResourceSource{{API: "first", ResourceURL: "private-url"}, {API: "second"}}
	s := networkStatus{Status: upstreamstate.Status{Results: []upstreamstate.Result{
		{Operation: upstreamstate.PlaybackURL, Route: "a", ChannelID: "one", Sources: shared},
		{Operation: upstreamstate.PlaybackURL, Route: "a", ChannelID: "two", Sources: shared},
		{Operation: upstreamstate.Resource, Route: "a", Sources: shared[:1]},
		{Operation: upstreamstate.PlaybackURL, Route: "b", Sources: shared[1:]},
		{Operation: upstreamstate.Catalog, Route: "a"},
	}}}
	s.groupSources()
	data, err := json.Marshal(s)
	if err != nil || strings.Contains(string(data), "private-url") || strings.Contains(string(data), `"sources":`) {
		t.Fatal("unexpected inline source or signed URL", err)
	}
	if len(s.Results) != 5 || len(s.SourcesByRoute) != 3 ||
		len(s.SourcesByRoute["playback_url/a"]) != 2 || s.SourcesByRoute["playback_url/a"][1].API != "second" ||
		len(s.SourcesByRoute["resource/a"]) != 1 || s.SourcesByRoute["playback_url/b"][0].API != "second" {
		t.Fatal("source groups changed across routes or operations")
	}
}

func (p monitorTestChannels) Changed() <-chan struct{} { return nil }
func (p monitorTestChannels) Candidates(_ context.Context, target string) ([]upstreamrequest.Candidate, error) {
	return p.Current(target), nil
}
func (p monitorTestChannels) Current(target string) []upstreamrequest.Candidate {
	u, _ := url.Parse(target)
	return []upstreamrequest.Candidate{
		{ID: "direct/" + u.Host, Host: u.Host, Mode: "direct", IP: "192.0.2.1", Transport: p.RoundTripper},
		{ID: "direct/" + u.Host + "/192.0.2.2", Host: u.Host, Mode: "direct", IP: "192.0.2.2", Transport: p.RoundTripper},
	}
}

func waitMonitor(t *testing.T, c *Console) upstreamstate.Status {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		s := monitorSnapshot(c.monitor, c.monitorManual)
		c.mu.Unlock()
		if !s.Checking && !s.Finished.IsZero() {
			return s
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("monitor did not finish")
	return upstreamstate.Status{}
}

func TestMonitorLifecycleConsentAndStatus(t *testing.T) {
	c := testConsole(t)
	c.terms = termsReceipt{}
	var calls atomic.Int32
	transport := catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		// Ensure a measurable elapsed duration on Windows' coarse clock.
		time.Sleep(time.Millisecond)
		response := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
		switch r.URL.Path {
		case "/Api/Songs/list":
			response.Body = io.NopCloser(strings.NewReader(`{"time":"20261004235822","groups":{"contents":[{"songInfos":[{"id":42}]}]}}`))
		case "/Api/Songs/play":
			if r.URL.Query().Get("id") != "42" {
				t.Error("missing sample song")
			}
			host := "play.udon.dance"
			if r.URL.Query().Get("node") == "nya" {
				host = "nya.xin.moe"
			}
			response.StatusCode = 302
			response.Header.Set("Location", "https://"+host+"/files/123/42-abc.mp4?e=0123456789abcdef0123456789abcdef&s=131072")
		default:
			if r.Header.Get("Range") == "bytes=0-0" {
				response.StatusCode = 206
				response.Header.Set("Content-Range", "bytes 0-0/131072")
				response.Body = io.NopCloser(strings.NewReader("x"))
				break
			}
			if r.Header.Get("Range") != "bytes=0-131071" {
				t.Error("unbounded resource request")
			}
			response.StatusCode = 206
			response.Header.Set("Content-Range", "bytes 0-131071/131072")
			response.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", 131072)))
		}
		return response, nil
	})
	c.client.Transport = transport
	c.requestRevision = c.requestChannel.Publish(monitorTestChannels{transport})
	if err := c.StartUpstreamServices(); err != nil {
		t.Fatal(err)
	}
	if c.monitor != nil || calls.Load() != 0 {
		t.Fatal("probed before consent")
	}
	r := httptest.NewRequest("POST", "http://"+c.address+"/api/upstream/check", nil)
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 428 {
		t.Fatal("terms bypass", w.Code)
	}
	if err := c.acceptTerms(); err != nil {
		t.Fatal(err)
	}
	m := c.monitor
	if m.Snapshot().Policy.ThroughputInterval != 20*time.Minute {
		t.Fatal("running monitor did not use the fixed default interval")
	}
	if err := c.StartUpstreamServices(); err != nil || c.monitor != m {
		t.Fatal("not idempotent", err)
	}
	s := waitMonitor(t, c)
	waitCatalogSync(t, c)
	db, err := sql.Open("sqlite", filepath.Join(testStorageRoot(c.settings), "storage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var md5 string
	if err := db.QueryRow("SELECT md5 FROM song_media WHERE song_id=42").Scan(&md5); err != nil || md5 != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("monitor response not saved: %q, %v", md5, err)
	}
	var size int64
	if err := db.QueryRow("SELECT byte_size FROM media WHERE md5=?", md5).Scan(&size); err != nil || size != 131072 {
		t.Fatalf("monitor did not fill resource size: %d, %v", size, err)
	}
	for _, node := range []string{"cf"} {
		urls, err := c.store.SongURLs(context.Background(), 42, node)
		if err != nil || len(urls) != 1 || urls[0].Node != node || urls[0].MD5 != md5 || urls[0].Size != size {
			t.Fatalf("monitor URL not reusable for %s: %+v, %v", node, urls, err)
		}
	}
	for table, want := range map[string]int{"media_urls": 1, "media": 1, "song_usage": 0, "request_events": 0} {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != want {
			t.Fatalf("%s count=%d, want %d: %v", table, count, want, err)
		}
	}
	// Both paths probe the catalog. The business check initializes the
	// database and uses its first song for playback and a video check.
	// The Monitor can finish before that commit and have no local sample.
	if !s.Scheduled || len(s.Results) != 4 || (calls.Load() != 5 && calls.Load() != 7) {
		t.Fatalf("bad startup snapshot: %+v, calls %d", s, calls.Load())
	}
	if err := m.CheckSelected(t.Context(), upstreamstate.CheckPlayback); err != nil {
		t.Fatal(err)
	}
	s = m.Snapshot()
	if len(s.Results) != 4 {
		t.Fatalf("bad snapshot: %+v, calls %d", s, calls.Load())
	}
	for _, result := range s.Results {
		if result.Operation == upstreamstate.Resource {
			if result.EstimatedSpeedBPS != nil || result.State == "available" {
				t.Fatalf("automatic monitor measured a resource: %+v", result)
			}
		} else if result.State != "available" {
			t.Fatal(result)
		}
	}
	before := calls.Load()
	r = httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil)
	w = httptest.NewRecorder()
	c.ServeHTTP(w, r)
	var status struct {
		Monitor upstreamstate.Status `json:"upstreamMonitor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.Monitor.Results) != 4 || calls.Load() != before || strings.Contains(w.Body.String(), "upstreamHealth") {
		t.Fatal("status not a pure canonical snapshot", w.Body.String())
	}
	w = httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status?view=network", nil))
	var network consoleStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &network); err != nil {
		t.Fatal(err)
	}
	h := network.UpstreamMonitor
	if h == nil || len(h.Results) != len(status.Monitor.Results) || calls.Load() != before {
		t.Fatal("network view changed candidate count or triggered a probe")
	}
	groups := 0
	for i, row := range h.Results {
		full := status.Monitor.Results[i]
		sources := h.SourcesByRoute[string(row.Operation)+"/"+row.Route]
		if row.ChannelID != full.ChannelID || len(row.Sources) != 0 || len(sources) != len(full.Sources) {
			t.Fatalf("network view lost source association for %s", row.ChannelID)
		}
		if len(sources) > 0 {
			groups++
		}
	}
	if groups < 2 || len(h.SourcesByRoute) != 1 {
		t.Fatal("expected a single shared playback source group")
	}
	if err := c.requestMonitorCheck(); err == nil {
		t.Fatal("missing cooldown")
	}
	r = httptest.NewRequest("POST", "http://"+c.address+"/api/upstream/check", nil)
	w = httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("missing token gate", w.Code)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if !m.Snapshot().Closed {
		t.Fatal("monitor not closed")
	}
}

func TestMonitorConfigChangeCancelsAndRestarts(t *testing.T) {
	c := testConsole(t)
	stubNetworkDiagnostics(t, c)
	var err error
	c.monitor, err = c.newUpstreamMonitor(upstreamstate.Options{Policy: upstreamstate.Policy{Interval: 20 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 1)
	c.requestRevision = c.requestChannel.Publish(catalogTransport(func(r *http.Request) (*http.Response, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	if err := c.StartUpstreamServices(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("did not start")
	}
	c.requestRevision = c.requestChannel.Publish(catalogTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	}))
	s := waitMonitor(t, c)
	if s.Results[0].HTTP != 503 {
		t.Fatalf("old configuration leaked: %+v", s)
	}
	deadline := time.Now().Add(time.Second)
	for !c.monitor.Snapshot().Finished.After(s.Finished) {
		if time.Now().After(deadline) {
			t.Fatal("periodic check did not run")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSelectedMonitorEndpointsRequireTokenAndDispatch(t *testing.T) {
	for _, kind := range []upstreamstate.CheckKind{upstreamstate.CheckCatalog, upstreamstate.CheckPlayback} {
		t.Run(string(kind), func(t *testing.T) {
			c := testConsole(t)
			if err := c.store.SyncCatalog(t.Context(), monitorSong("20261101000000", "local").Catalog); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			c.requestRevision = c.requestChannel.Publish(catalogTransport(func(r *http.Request) (*http.Response, error) {
				if (r.URL.Path == "/Api/Songs/list") != (kind == upstreamstate.CheckCatalog) {
					t.Error("wrong request", r.URL.Path)
				}
				calls.Add(1)
				return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			}))
			var err error
			c.monitor, err = c.newUpstreamMonitor(upstreamstate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			path := "http://" + c.address + "/api/upstream/check/" + string(kind)
			r := httptest.NewRequest("POST", path, nil)
			w := httptest.NewRecorder()
			c.ServeHTTP(w, r)
			if w.Code != 403 || calls.Load() != 0 {
				t.Fatal("unauthenticated check", w.Code)
			}
			r = httptest.NewRequest("POST", path, nil)
			r.Header.Set("X-SWD-Token", c.token)
			w = httptest.NewRecorder()
			c.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			s := waitMonitor(t, c)
			if s.CheckKind != kind || calls.Load() == 0 {
				t.Fatal("wrong selected check", s.CheckKind, calls.Load())
			}
		})
	}
}

func TestObsoleteThroughputIntervalSettingIsIgnored(t *testing.T) {
	for _, value := range []string{"35", "-1", "1441", "null", `"obsolete"`} {
		t.Run(value, func(t *testing.T) {
			c := testConsole(t)
			if err := c.editor.save(c.settings); err != nil {
				t.Fatal(err)
			}
			_, fields, err := readConfigFile(c.configPath)
			if err != nil {
				t.Fatal(err)
			}
			fields["throughputIntervalMinutes"] = json.RawMessage(value)
			fields["THROUGHPUTINTERVALMINUTES"] = json.RawMessage(value)
			fields["futureSetting"] = json.RawMessage(`{"keep":true}`)
			data, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(c.configPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			loaded, err := newConsoleWithWorkForTest(t, c.configPath, "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer loaded.Close()
			if loaded.settings != c.settings || monitorSnapshot(loaded.monitor, loaded.monitorManual).Policy.ThroughputInterval != 20*time.Minute {
				t.Fatal("obsolete interval changed settings or monitor policy")
			}
			afterLoad, err := os.ReadFile(c.configPath)
			if err != nil || string(afterLoad) != string(data) {
				t.Fatal("loading rewrote the configuration", err)
			}
			input, err := decodeSettingsRequest([]byte(`{"throughputIntervalMinutes":`+value+`}`), loaded.settings)
			if err != nil || input.Settings != loaded.settings {
				t.Fatal("obsolete request field changed settings", err)
			}
			if err := loaded.editor.save(input.Settings); err != nil {
				t.Fatal(err)
			}
			_, fields, err = readConfigFile(c.configPath)
			if err != nil {
				t.Fatal(err)
			}
			for key := range fields {
				if strings.EqualFold(key, "throughputIntervalMinutes") {
					t.Fatal("obsolete field persisted", key)
				}
			}
			var unknown struct{ Keep bool }
			if err := json.Unmarshal(fields["futureSetting"], &unknown); err != nil || !unknown.Keep {
				t.Fatal("unrelated unknown field was not preserved", err)
			}
		})
	}
}

func TestManualMonitorCheckCanceledOnClose(t *testing.T) {
	c := testConsole(t)
	entered := make(chan struct{}, 1)
	c.requestRevision = c.requestChannel.Publish(catalogTransport(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	var err error
	c.monitor, err = upstreamstate.NewMonitor(upstreamstate.Options{Channel: c.requestChannel})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://"+c.address+"/api/upstream/check", nil)
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("manual check did not start")
	}
	if err := c.requestMonitorCheck(); err != nil {
		t.Fatal("duplicate should join", err)
	}
	done := make(chan struct{})
	go func() { c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close did not cancel manual check")
	}
	if c.monitorManual || !c.monitor.Snapshot().Closed {
		t.Fatal("manual worker survived close")
	}
	select {
	case <-c.monitorManualDone:
	default:
		t.Fatal("manual worker not joined")
	}
}
