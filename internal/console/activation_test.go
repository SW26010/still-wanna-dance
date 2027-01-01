package console

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
)

func TestActivationWithBlockedPublicationInZeroRetentionMode(t *testing.T) {
	c := testConsole(t)
	if c.settings.VideoStorageMode != "none" {
		t.Fatal("expected zero retention in this fixture")
	}
	stage := filepath.Join(c.settings.VideoDir, ".swd-tmp")
	const keep = "existing file blocking publication"
	if err := os.WriteFile(stage, []byte(keep), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} }, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !c.DesktopState().CDN || c.activation.Phase != "waiting" {
		t.Fatal("gateway did not start", c.activation)
	}
	if content, err := os.ReadFile(stage); err != nil || string(content) != keep {
		t.Fatal("gateway startup changed the blocked stage", err)
	}
}

func TestActivationRecordsPlaybackArrivalOnResolutionFailure(t *testing.T) {
	c := testConsole(t)
	cfg := fixtureCacheConfig()
	var logs bytes.Buffer
	cfg.Logger = applog.New(&logs, applog.Info)
	cfg.Store, cfg.Work, cfg.VideoDir = c.store, c.work, libraryPaths(c.settings).VideoDir
	cfg.BeginVideoRequest = c.beginVideoRequest
	cfg.ResolvePlayback = func(context.Context, string) (string, error) {
		c.mu.Lock()
		received := !c.activation.FirstRequest.IsZero()
		c.mu.Unlock()
		if !received {
			t.Error("activation still waiting when upstream resolution begins")
		}
		return "", errors.New("isolated upstream unavailable")
	}
	var err error
	c.service, err = cacheproxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} },
		func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c.service.ServeHTTP(w, httptest.NewRequest("GET", "http://api.udon.dance/Api/Songs/play?id=1", nil))
	if w.Code != 502 || c.activation.FirstRequest.IsZero() {
		t.Fatalf("resolution status=%d, arrival=%v", w.Code, c.activation.FirstRequest)
	}
	c.service.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("HEAD", "http://api.udon.dance/Api/Songs/play?id=1", nil))
	if err := c.service.Close(); err != nil {
		t.Fatal(err)
	}
	text := logs.String()
	if strings.Count(text, "event_name=first_playback_request") != 1 || strings.Count(text, "event_name=request_finished") != 2 ||
		strings.Index(text, "event_name=first_playback_request") > strings.Index(text, "event_name=playback_check_failed") ||
		!strings.Contains(text, "arrived_at=") || strings.Contains(text, "?id=") {
		t.Fatal(text)
	}
}

func TestMissingGameRequestStatusWithoutNotifier(t *testing.T) {
	c := testConsole(t)
	c.SetAccelerationNotifier(func(_, _ string) { t.Fatal("unexpected notification") })
	c.SetAccelerationNotifier(nil)
	if c.queue.observePlayback == nil {
		t.Fatal("missing playback observer without desktop notifications")
	}
	check := func(want bool) {
		t.Helper()
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status?view=summary", nil))
		var status struct{ MissingGameRequest bool }
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != http.StatusOK || status.MissingGameRequest != want {
			t.Fatalf("status=%d missingGameRequest=%v, want %v, err=%v", w.Code, status.MissingGameRequest, want, err)
		}
	}
	for round := range 2 {
		if err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} }, nil); err != nil {
			t.Fatal(err)
		}
		ready := c.activation.ReadyAt
		c.queue.observePlayback(ready, true)
		c.queue.observePlayback(ready.Add(14*time.Second), false)
		check(false)
		c.queue.observePlayback(ready.Add(15*time.Second), false)
		check(true)
		if round == 0 {
			if err := c.stop(); err != nil {
				t.Fatal(err)
			}
		} else {
			c.beginVideoRequest(ready.Add(16 * time.Second))()
			c.queue.observePlayback(ready.Add(time.Minute), true)
		}
		check(false)
	}
}

func TestMissingRequestWarningPerActivation(t *testing.T) {
	c := testConsole(t)
	var sent atomic.Int32
	c.SetAccelerationNotifier(func(_, _ string) { sent.Add(1) })
	start := func() time.Time {
		t.Helper()
		if err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} }, nil); err != nil {
			t.Fatal(err)
		}
		return c.activation.ReadyAt
	}
	for _, delay := range []time.Duration{0, 14 * time.Second} {
		ready := start()
		if delay != 0 {
			c.observePlayback(ready, true)
		}
		c.beginVideoRequest(ready.Add(delay))()
		c.observePlayback(ready.Add(15*time.Second), true)
		c.observePlayback(ready.Add(time.Minute), false)
	}
	ready := start()
	late := c.beginVideoRequest(ready)
	c.observePlayback(ready, true)
	if err := c.stop(); err != nil {
		t.Fatal(err)
	}
	c.observePlayback(ready.Add(time.Minute), false)
	ready = start()
	late()
	c.observePlayback(ready.Add(time.Minute), false)
	if sent.Load() != 0 {
		t.Fatal("unexpected warning with traffic, after stop or without a fresh load")
	}
	c.observePlayback(ready.Add(time.Minute), true)
	c.observePlayback(ready.Add(75*time.Second), false)
	if sent.Load() != 1 {
		t.Fatal("missing warning after restart")
	}
}

func TestAccelerationConfirmedByGatewayVideoBody(t *testing.T) {
	c := testConsole(t)
	c.settings.VideoStorageMode = "unlimited"
	observeTestResources(t, c.resources)
	const body = "local video"
	key := fmt.Sprintf("%x", md5.Sum([]byte(body)))
	seedTestMedia(t, c, map[int]string{1: body})
	if err := os.WriteFile(filepath.Join(c.settings.VideoDir, key+".mp4"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	c.SetAccelerationNotifier(func(_, _ string) { sent.Add(1) })
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for cycle := range 2 {
		if err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} }, nil); err != nil {
			t.Fatal(err)
		}
		target := fmt.Sprintf("http://%s/files/1/1-video.mp4?e=%s&s=%d", c.videoListener.Addr(), key, len(body))
		for _, tc := range []struct {
			method, span string
			status       int
			want         int32
		}{
			{"HEAD", "", 200, 0},
			{"GET", "bytes=0-1,4-5", 416, 0},
			{"GET", "bytes=2-4", 206, 1},
			{"GET", "", 200, 1},
		} {
			req, err := http.NewRequestWithContext(t.Context(), tc.method, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = "play.udon.dance"
			if tc.span != "" {
				req.Header.Set("Range", tc.span)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != tc.status || sent.Load() != int32(cycle)+tc.want ||
				tc.status == 206 && string(got) != body[2:5] {
				t.Fatalf("cycle %d %s %q: status=%d body=%q err=%v notifications=%d", cycle, tc.method, tc.span, resp.StatusCode, got, err, sent.Load())
			}
		}
		if err := c.stop(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccelerationConfirmedOnceAcrossConcurrentAndStaleRequests(t *testing.T) {
	c := testConsole(t)
	sent := 0
	c.SetAccelerationNotifier(func(_, _ string) { sent++ })
	if err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: true} }, nil); err != nil {
		t.Fatal(err)
	}
	ready := c.activation.ReadyAt
	c.confirmAcceleration(ready.Add(-time.Second))
	if sent != 0 {
		t.Fatal("old request confirmed a new activation")
	}
	var writes sync.WaitGroup
	for range 2 {
		writes.Go(func() { c.confirmAcceleration(ready.Add(time.Second)) })
	}
	writes.Wait()
	if sent != 1 {
		t.Fatalf("concurrent notifications: %d", sent)
	}
}

func TestActivationFailuresAndRetry(t *testing.T) {
	c := testConsole(t)
	hosts := HostsStatus{Conflict: true, Message: "conflict"}
	inspect := func() HostsStatus { return hosts }
	calls := 0
	change := func(action string) error {
		if action == "rollback" {
			return nil
		}
		calls++
		return errors.New("UAC canceled")
	}
	if c.enableAcceleration(inspect, change) == nil || c.DesktopState().CDN || calls != 0 {
		t.Fatal("conflict must fail before startup/elevation")
	}
	if !strings.Contains(c.activation.ConnectionError, "conflict") || c.cdnError != "" {
		t.Fatal("hosts conflict was not scoped to the connection", c.activation, c.cdnError)
	}
	hosts = HostsStatus{}
	if c.enableAcceleration(inspect, change) == nil || c.DesktopState().CDN || c.activation.Phase != "failed" {
		t.Fatal("UAC refusal must leave the stopped service unchanged")
	}
	if !strings.Contains(c.activation.ConnectionError, "UAC canceled") || c.cdnError != "" {
		t.Fatal("UAC failure was not scoped to the connection", c.activation, c.cdnError)
	}
	request := httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil)
	request.Header.Set("X-SWD-Token", c.token)
	response := httptest.NewRecorder()
	c.ServeHTTP(response, request)
	var status struct {
		Activation map[string]any `json:"activation"`
		CDNError   string         `json:"cdnError"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || response.Code != 200 ||
		status.Activation["connectionError"] != c.activation.ConnectionError || status.CDNError != "" {
		t.Fatal("status API lost the scoped connection reason", response.Code, err, status)
	}
	if c.enableAcceleration(inspect, func(string) error { return nil }) == nil {
		t.Fatal("helper success without ready hosts must fail")
	}
	if !strings.Contains(c.activation.ConnectionError, "hosts 接入检查未通过") {
		t.Fatal("verification failure has no connection reason", c.activation)
	}
	hosts.Ready = true
	if err := c.enableAcceleration(inspect, func(string) error { return nil }); err != nil || calls != 1 || c.httpServer == nil {
		t.Fatal("retry did not start service", err)
	}
	if c.activation.ConnectionError != "" || c.activation.Error != "" {
		t.Fatal("retry retained connection failure", c.activation)
	}
	old := c.activation.ReadyAt.Add(-time.Nanosecond)
	if c.beginVideoRequest(old)() || !c.activation.FirstRequest.IsZero() {
		t.Fatal("old in-flight request counted")
	}
	earlier := c.beginVideoRequest(c.activation.ReadyAt)
	if !c.beginVideoRequest(time.Now())() {
		t.Fatal("first valid arrival missing")
	}
	first := c.activation.FirstRequest
	if c.beginVideoRequest(time.Now())() || first.IsZero() || !c.activation.FirstRequest.Equal(first) {
		t.Fatal("first arrival not retained")
	}
	if earlier() || !c.activation.FirstRequest.Equal(c.activation.ReadyAt) {
		t.Fatal("out-of-order validation must correct the timestamp without another event")
	}
	late := c.beginVideoRequest(time.Now())
	if err := c.enableAcceleration(inspect, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if late() || !c.activation.FirstRequest.IsZero() {
		t.Fatal("retry retained old observation")
	}
	if !c.beginVideoRequest(time.Now())() {
		t.Fatal("new activation lost its first request")
	}
	if err := c.stop(); err != nil {
		t.Fatal(err)
	}
	c.beginVideoRequest(time.Now())()
	if c.activation.Phase != "stopped" || !c.activation.FirstRequest.IsZero() {
		t.Fatal("stop did not end detection")
	}
}

func TestActivationRejectsKnownBlockCacheFailureBeforeHosts(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(fmt.Sprint("hosts-ready-", ready), func(t *testing.T) {
			c := testConsole(t)
			workErr := errors.New("临时缓存盘不可用")
			c.workOpenError = workErr
			var actions []string
			err := c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: ready} }, func(action string) error {
				actions = append(actions, action)
				return nil
			})
			if !errors.Is(err, workErr) || len(actions) != 0 {
				t.Fatalf("known cache failure touched hosts: error=%v actions=%v", err, actions)
			}
			if c.activation.Phase != "failed" || c.activation.ConnectionError != "" || !strings.Contains(c.activation.Error, workErr.Error()) || c.cdnError != workErr.Error() {
				t.Fatal("cache failure was attributed to the connection", c.activation, c.cdnError)
			}
		})
	}
}

func TestActivationPortFailurePrecedesHosts(t *testing.T) {
	for _, https := range []bool{false, true} {
		t.Run(map[bool]string{false: "http", true: "https"}[https], func(t *testing.T) {
			c := testConsole(t)
			l, err := net.Listen("tcp4", gatewayIP+":0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if https {
				c.httpsPort = listenerPort(l)
			} else {
				c.videoPort = listenerPort(l)
			}
			ready := false
			var actions []string
			err = c.enableAcceleration(func() HostsStatus { return HostsStatus{Ready: ready} }, func(action string) error {
				actions = append(actions, action)
				ready = action == "enable"
				return nil
			})
			if err == nil || c.DesktopState().CDN || c.activation.Phase != "failed" || ready || len(actions) != 0 {
				t.Fatal("port conflict must fail without touching hosts", err, actions)
			}
			if c.cdnError == "" || c.activation.ConnectionError != "" {
				t.Fatal("port conflict was attributed to hosts", c.activation, c.cdnError)
			}
			// This unrelated listener belongs to the same process. Only the
			// gateway's own listeners may be treated as available, not every PID match.
			w := httptest.NewRecorder()
			c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
			var status struct {
				Running, PortOK, HTTPSPortOK bool
				CDNError                     string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != 200 ||
				status.Running || status.PortOK != https || status.HTTPSPortOK == https || status.CDNError == "" {
				t.Fatalf("real port conflict was hidden: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestActivationGatewayReadyBeforeHosts(t *testing.T) {
	c := testConsole(t)
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	c.videoPort = listenerPort(other)
	h := c.editor.hosts
	change := func(action string) error {
		if action == "enable" {
			if c.httpServer == nil || c.videoListener == nil || c.https == nil || c.queueDesired || h.status().Ready {
				t.Fatal("expected both listeners before routing traffic or starting the queue")
			}
			for _, l := range []net.Listener{c.videoListener, c.https.listener} {
				if ip := l.Addr().(*net.TCPAddr).IP.String(); ip != "127.115.119.100" {
					t.Fatalf("gateway IP = %s", ip)
				}
			}
			// A non-playback request gets a local redirect. Do not follow it.
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, "http://"+c.videoListener.Addr().String()+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = "api.udon.dance"
			resp, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != "https://api.udon.dance/" {
				t.Fatal("gateway wasn't serving the API before hosts activation", resp.Status)
			}
		}
		return c.changeHostsLocked(action)
	}
	if err := c.enableAcceleration(h.status, change); err != nil {
		t.Fatal(err)
	}
	if got := readHostsFixture(t, h.path); got != hostsBaseline+"\r\n127.115.119.100 api.udon.dance # SWD managed\r\n" || !c.queueDesired {
		t.Fatal("unexpected activation result", got)
	}
}

func TestHostsStatusDistinguishesReadFailureFromMissingMapping(t *testing.T) {
	c := testConsole(t)
	h := c.editor.hosts
	if err := os.WriteFile(h.path, []byte(hostsBaseline+"127.0.0.1 api.udon.dance\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.start(); err != nil {
		t.Fatal(err)
	}
	check := func(readFailed bool) {
		t.Helper()
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
		var status struct {
			Running bool
			Hosts   struct{ Ready, Conflict, ReadFailed bool }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if !status.Running || !c.DesktopState().CDN || status.Hosts.Ready || status.Hosts.Conflict || status.Hosts.ReadFailed != readFailed {
			t.Fatalf("readFailed=%v: %+v", readFailed, status)
		}
	}
	if err := os.Remove(h.path); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := os.WriteFile(h.path, []byte(hostsBaseline), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestActivationRejectsChangedGatewayAddress(t *testing.T) {
	c := testConsole(t)
	h := c.editor.hosts
	const edit = hostsBaseline + "127.0.0.1 api.udon.dance # external\r\n"
	change := func(action string) error {
		if action == "enable" {
			// Another tool installs a valid but different mapping while we start.
			if err := os.WriteFile(h.path, []byte(edit), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return c.changeHostsLocked(action)
	}
	if err := c.enableAcceleration(h.status, change); err == nil || c.httpServer != nil || c.activation.ConnectionError == "" {
		t.Fatal("different address accepted at verification", err)
	}
	if readHostsFixture(t, h.path) != edit {
		t.Fatal("external mapping overwritten")
	}
	if err := c.enableAcceleration(h.status, c.changeHostsLocked); err != nil || !c.DesktopState().CDN || !h.status().Ready {
		t.Fatal("failed to reuse external mapping", err)
	}
	server := c.httpServer
	if err := os.WriteFile(h.path, []byte(strings.Replace(edit, "127.0.0.1 api", gatewayIP+" api", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
	var status struct {
		Running bool
		Hosts   HostsStatus
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.Running || !c.DesktopState().CDN || status.Hosts.Ready || !status.Hosts.Conflict {
		t.Fatal("expected a running gateway with a conflicting address", err, status)
	}
	if err := c.enableAcceleration(h.status, c.changeHostsLocked); err == nil || c.httpServer != server {
		t.Fatal("retry incorrectly reused or stopped the existing gateway", err)
	}
}

func TestActivationDuplicateAndProgress(t *testing.T) {
	c := testConsole(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ready := false
	inspect := func() HostsStatus { return HostsStatus{Ready: ready} }
	go func() {
		done <- c.enableAcceleration(inspect, func(string) error {
			close(entered)
			<-release
			ready = true
			return nil
		})
	}()
	<-entered
	c.mu.Lock()
	phase := c.activation.Phase
	c.mu.Unlock()
	beforeReady := c.beginVideoRequest(time.Now())
	err := c.enableAcceleration(func() HostsStatus { t.Error("duplicate ran"); return HostsStatus{} }, nil)
	stopErr := c.disableAcceleration()
	close(release)
	if finish := <-done; finish != nil || err == nil || stopErr == nil || phase != "hosts" {
		t.Fatal(phase, err, stopErr, finish)
	}
	beforeReady()
	if !c.activation.FirstRequest.IsZero() {
		t.Fatal("request arriving during setup counted")
	}
	c.beginVideoRequest(time.Now())()
	c.failCDN(c.httpServer, errors.New("listener failed"))
	if c.activation.Phase != "stopped" || !c.activation.FirstRequest.IsZero() {
		t.Fatal("listener failure retained evidence")
	}
}

func TestActivationEndpointUsesExistingAuthorization(t *testing.T) {
	c := testConsole(t)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("POST", "http://"+c.address+"/api/activation/enable", nil))
	if w.Code != 403 || !c.activation.Started.IsZero() {
		t.Fatal("unauthenticated activation", w.Code)
	}
}

func TestAutoAccelerationUsesOwnedHosts(t *testing.T) {
	c := testConsole(t)
	c.settings.AutoAccelerate = true
	data := "\r\n127.0.0.1 api.udon.dance " + marker + "\r\n"
	c.editor.hosts, _ = fixtureHostsController(t, data)

	c.AutoStart()
	if !c.DesktopState().CDN || c.activation.Phase != "waiting" || !c.editor.hosts.status().Ready {
		t.Fatal(c.activation)
	}
	for _, l := range []net.Listener{c.videoListener, c.https.listener} {
		if ip := l.Addr().(*net.TCPAddr).IP.String(); ip != "127.0.0.1" {
			t.Fatalf("legacy hosts mapping served on %s", ip)
		}
	}
}
