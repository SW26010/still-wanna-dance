package console

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/legal"
	"still-wanna-dance/internal/upstreamstate"
)

// Optional export lets the UI fixture preview the exact first-entry HTML from
// ServeHTTP, rather than an approximation of the accepted console.
func TestFirstEntryUsesModalConsent(t *testing.T) {
	c, err := newConsoleWithWorkForTest(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, tc := range []struct{ path, name string }{{"/", "welcome.html"}, {"/terms", "terms.html"}} {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+tc.path, nil))
		html := w.Body.String()
		if w.Code != 200 || !strings.Contains(html, `id="root"`) || !strings.Contains(html, `"termsGate":{"pageID":`) || !strings.Contains(html, `/assets/webui/app.js`) {
			t.Fatal("first-entry consent layout incomplete", tc.path)
		}
		if strings.Contains(html, "location.replace") || strings.Contains(html, `__TERMS_GATE__`) {
			t.Fatal("first entry still requires another document")
		}
		if dir := os.Getenv("SWD_UI_TERMS_EXPORT_DIR"); dir != "" {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// This is a test-only token. Replace it so the memory fixture can bind
			// its own token without exposing any live application's credentials.
			html = strings.ReplaceAll(html, c.token, "__TOKEN__")
			if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(html), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, path := range []string{"/api/status", "/api/inventory", "/api/downloads"} {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+path, nil))
		if w.Code != 428 {
			t.Fatalf("business read %s bypassed consent: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/assets/webui/app.js", "/assets/webui/app.css", "/assets/logo.svg", "/favicon.ico", "/favicon-light.ico"} {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+path, nil))
		if w.Code != 200 {
			t.Fatalf("consent asset %s unavailable: %d", path, w.Code)
		}
	}
	if _, err := os.Stat(c.files().ChannelKey); !os.IsNotExist(err) {
		t.Fatal("first entry created a business key")
	}
}

func TestTermsPageExitTimeout(t *testing.T) {
	for _, action := range []string{"leave", "reopen", "return", "accept", "accept-after-timeout"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			c, err := newConsoleWithWorkForTest(t, filepath.Join(root, "config.json"), "127.0.0.1:18081")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			synctest.Test(t, func(t *testing.T) {
				defer func() { c.mu.Lock(); c.cancelTermsExitLocked(); c.mu.Unlock() }()
				open := func() {
					c.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://"+c.address+"/terms", nil))
				}
				open()
				oldID := c.termsPageID
				c.termsPagePresence(oldID, true)
				time.Sleep(59 * time.Second)
				select {
				case <-c.ShutdownRequested():
					t.Fatal("exited before grace elapsed")
				default:
				}
				switch action {
				case "reopen":
					open()
					c.termsPagePresence(oldID, true) // delayed unload after refresh
				case "return":
					c.termsPagePresence(oldID, false)
				case "accept":
					if err := c.acceptTerms(); err != nil {
						t.Fatal(err)
					}
					c.termsPagePresence(oldID, true)
				}
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				wantExit := action == "leave" || action == "accept-after-timeout"
				select {
				case <-c.ShutdownRequested():
					if !wantExit {
						t.Fatal("cancelled timeout requested exit")
					}
				default:
					if wantExit {
						t.Fatal("timeout did not request exit")
					}
				}
				if action == "accept-after-timeout" && c.acceptTerms() == nil {
					t.Fatal("accepted after timeout committed shutdown")
				}
			})
		})
	}
}

func TestTermsPresenceAuthentication(t *testing.T) {
	c, err := newConsoleWithWorkForTest(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.termsPageID = "page"
	for _, path := range []string{"/api/terms/leave", "/api/terms/return"} {
		for _, tc := range []struct {
			method, host, token, origin, body string
			code                              int
		}{
			{"GET", c.address, c.token, "", `{"pageID":"page"}`, 405},
			{"POST", "evil.invalid", c.token, "", `{"pageID":"page"}`, 403},
			{"POST", c.address, "", "", `{"pageID":"page"}`, 403},
			{"POST", c.address, c.token, "https://evil.invalid", `{"pageID":"page"}`, 403},
			{"POST", c.address, c.token, "", `{}`, 400},
			{"POST", c.address, c.token, "", `{"pageID":"page"}`, 200},
		} {
			r := httptest.NewRequest(tc.method, "http://"+tc.host+path, strings.NewReader(tc.body))
			r.Header.Set("X-SWD-Token", tc.token)
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			c.ServeHTTP(w, r)
			if w.Code != tc.code {
				t.Fatalf("%s: got %d want %d", path, w.Code, tc.code)
			}
			if tc.code != 200 && c.termsExitTimer != nil {
				t.Fatal("invalid request armed timer")
			}
		}
		c.mu.Lock()
		c.cancelTermsExitLocked()
		c.mu.Unlock()
	}
}

func TestCloseCancelsTermsTimer(t *testing.T) {
	c, err := newConsoleWithWorkForTest(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.termsPageID = "page"
	c.termsPagePresence("page", true)
	if c.termsExitTimer == nil {
		t.Fatal("missing timer")
	}
	c.Close()
	if c.termsExitTimer != nil {
		t.Fatal("timer survived close")
	}
	c.termsPagePresence("page", true)
	if c.termsExitTimer != nil {
		t.Fatal("timer armed after close")
	}
}

func TestTermsGateAndPersistence(t *testing.T) {
	c := newGatewayTestConsole(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081", hostsBaseline)
	started := stubNetworkDiagnostics(t, c)
	request := func(method, path, body, token, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+c.address+path, strings.NewReader(body))
		r.Header.Set("X-SWD-Token", token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/activation/enable", "/api/activation/disable", "/api/hosts/prepare", "/api/batch/start", "/api/settings", "/api/inventory/scan"} {
		if w := request("POST", path, "{}", c.token, ""); w.Code != 428 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	for _, tc := range []struct{ token, origin string }{{"", ""}, {c.token, "https://evil.invalid"}} {
		if w := request("POST", "/api/activation/restore", "{}", tc.token, tc.origin); w.Code != 403 {
			t.Fatalf("restore must require management authorization before consent: %d", w.Code)
		}
	}
	if c.settings.AutoAccelerate {
		t.Fatal("automatic acceleration should default off")
	}
	c.AutoStart()
	if c.httpServer != nil || c.service != nil || c.queue.snapshot().Running || c.queueDesired {
		t.Fatal("started before acceptance")
	}
	if err := c.start(); err == nil {
		t.Fatal("direct start bypass")
	}
	w := request("GET", "/", "", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `/assets/webui/app.js`) || !strings.Contains(w.Body.String(), `"termsGate":{"pageID":`) || strings.Contains(w.Body.String(), "ZgotmplZ") {
		t.Fatal("missing usable consent page")
	}
	w = request("GET", "/api/terms/current", "", "", "")
	var current map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &current); err != nil || w.Code != 200 || current["text"] != legal.Text || current["sha256"] != legal.Hash() || current["version"] != legal.Version || current["accepted"] != false {
		t.Fatal("current terms unavailable before acceptance", err)
	}
	if connectivitySnapshot(c).Running {
		t.Fatal("viewing terms started diagnosis")
	}
	body, _ := json.Marshal(map[string]any{"version": legal.Version, "sha256": legal.Hash(), "agree": true, "contentRights": true})
	for _, tc := range []struct {
		body, token, origin string
		code                int
	}{
		{string(body), "", "", 403}, {string(body), c.token, "https://evil.invalid", 403},
		{`{}`, c.token, "", 400}, {strings.Replace(string(body), legal.Version, "old", 1), c.token, "", 400},
		{strings.Replace(string(body), `"contentRights":true`, `"contentRights":false`, 1), c.token, "", 400},
		{strings.Replace(string(body), legal.Hash(), "wrong-hash", 1), c.token, "", 400},
	} {
		if w := request("POST", "/api/terms/accept", tc.body, tc.token, tc.origin); w.Code != tc.code {
			t.Fatalf("bad acceptance %d", w.Code)
		}
	}
	if c.termsAccepted() || connectivitySnapshot(c).Running {
		t.Fatal("invalid request accepted or started diagnosis")
	}
	if w := request("POST", "/api/terms/accept", string(body), c.token, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	select {
	case <-started:
		t.Fatal("consent must not start manual diagnostics")
	default:
	}
	if c.service != nil || queueHasCancelForTest(&c.queue) {
		t.Fatal("consent started business services")
	}
	reloaded, err := newConsoleWithWorkForTest(t, c.configPath, c.address)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	if !reloaded.termsAccepted() {
		t.Fatal("receipt not persisted")
	}
	assertCurrentTermsAccepted(t, reloaded, true)
	if w := request("GET", "/", "", "", ""); !strings.Contains(w.Body.String(), `"termsGate":null`) {
		t.Fatal("still gated")
	}
	receipt, _ := json.Marshal(c.terms)
	for _, data := range []string{`broken`, `{"version":"old"}`, strings.Replace(string(receipt), legal.Hash(), "old-hash", 1)} {
		if err := os.WriteFile(c.files().Terms, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		stale, err := newConsoleWithWorkForTest(t, c.configPath, c.address)
		if err != nil {
			t.Fatal(err)
		}
		if stale.termsAccepted() {
			t.Fatal("stale or corrupt receipt accepted")
		}
		assertCurrentTermsAccepted(t, stale, false)
		stale.Close()
	}
}

func TestTermsRestoreOnlyManagedHostsBeforeAcceptance(t *testing.T) {
	userHosts := hostsBaseline + gatewayIP + " api.udon.dance # user\r\n"
	owned := userHosts + managedHostsEntry(gatewayIP) + "\r\n"
	c := newGatewayTestConsole(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081", owned)
	c.settings.AutoAccelerate = true
	c.AutoStart()
	checkGate := func(managed string) {
		t.Helper()
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/terms/current", nil))
		var current struct{ HostsManaged json.RawMessage }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &current) != nil || string(current.HostsManaged) != managed {
			t.Fatalf("expected hostsManaged=%v, got %s", managed, w.Body)
		}
		w = httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
		if w.Code != 428 || c.termsAccepted() || !c.autoStartPending || c.httpServer != nil || c.service != nil || c.networkDiagnostics != nil {
			t.Fatal("restoration bypassed consent or changed automatic startup")
		}
	}
	path := c.editor.hosts.path
	c.editor.hosts.path = filepath.Join(t.TempDir(), "missing")
	checkGate("null")
	c.editor.hosts.path = path
	checkGate("true")
	if c.editor.hosts.session != nil {
		t.Fatal("checking the terms requested administrator permission")
	}
	if w := restoreConnectionRequest(c); w.Code != 200 || !strings.Contains(w.Body.String(), `"restored":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	checkGate("false")
	if readHostsFixture(t, c.editor.hosts.path) != userHosts {
		t.Fatal("restoration changed unmanaged entries")
	}
	if _, err := os.Stat(c.files().Terms); !os.IsNotExist(err) {
		t.Fatal("restoration wrote a consent receipt", err)
	}
}

func TestConsentSavedWhenMihomoCannotStart(t *testing.T) {
	if !consoleMihomoProcess(t) {
		return
	}
	c := testConsole(t)
	if err := os.Remove(c.files().Terms); err != nil {
		t.Fatal(err)
	}
	c.terms = termsReceipt{}
	s := runtimeNodeSettings(t, c, 1)
	s.nodeSnapshot = `proxies: [{name: invalid, type: unsupported, server: 127.0.0.1, port: 1}]`
	dial, client, err := c.networkFor(s)
	if err != nil {
		t.Fatal(err)
	}
	c.client.Transport.(interface{ Retire() }).Retire()
	c.settings, c.editor.savedSettings, c.client, c.upstreamDial, c.editor.loadedNodeCount, c.editor.savedNodeCount = s, s, client, dial, 1, 1
	c.upstreamRequested = true
	c.AutoStart()
	if evidence := os.Getenv("SWD_CONSENT_FAILURE_BROWSER_EVIDENCE"); evidence != "" {
		ui := httptest.NewUnstartedServer(c)
		c.address = ui.Listener.Addr().String()
		ui.Start()
		defer ui.Close()
		cmd := exec.CommandContext(t.Context(), "node", filepath.Join("..", "..", "webui", "test-support", "terms-startup-failure.mjs"), ui.URL, evidence)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("browser: %v\n%s", err, output)
		} else {
			t.Log(string(output))
		}
	} else {
		body, _ := json.Marshal(map[string]any{"version": legal.Version, "sha256": legal.Hash(), "agree": true, "contentRights": true})
		r := httptest.NewRequest("POST", "http://"+c.address+"/api/terms/accept", strings.NewReader(string(body)))
		r.Header.Set("X-SWD-Token", c.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		var response struct {
			OK      bool   `json:"ok"`
			Warning string `json:"warning"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || !response.OK || !strings.Contains(response.Warning, "条款已保存") || !strings.Contains(response.Warning, "重启") {
			t.Fatalf("accepted consent must distinguish startup failure: status=%d body=%s", w.Code, w.Body.String())
		}
	}
	if !c.termsAccepted() || !c.autoStartPending || c.monitor != nil {
		t.Fatal("consent or deferred startup state incorrect")
	}
	c.autoStart()
	if !c.autoStartPending || c.httpServer != nil {
		t.Fatal("deferred automatic startup proceeded after the consent startup failure")
	}
	c.mu.Lock()
	loadErr := c.loadTerms()
	persisted := c.terms.valid()
	status := c.proxyNodesStatusLocked()
	c.mu.Unlock()
	if loadErr != nil || !persisted {
		t.Fatal("consent was not durably saved", loadErr)
	}
	if !strings.Contains(status.ActiveError, "重启") {
		t.Fatal("startup failure missing from subsequent status", status)
	}
}

func TestAutoStartAfterFailedConsentStartup(t *testing.T) {
	if !consoleMihomoProcess(t) {
		return
	}
	c := testConsole(t)
	if err := os.Remove(c.files().Terms); err != nil {
		t.Fatal(err)
	}
	c.terms = termsReceipt{}
	s := runtimeNodeSettings(t, c, 1)
	s.AutoAccelerate = true
	s.nodeSnapshot = `proxies: [{name: invalid, type: unsupported, server: 127.0.0.1, port: 1}]`
	dial, client, err := c.networkFor(s)
	if err != nil {
		t.Fatal(err)
	}
	c.client.Transport.(interface{ Retire() }).Retire()
	c.settings, c.editor.savedSettings, c.client, c.upstreamDial, c.editor.loadedNodeCount = s, s, client, dial, 1
	c.upstreamRequested = true
	if err := c.acceptTerms(); !errors.Is(err, errTermsStartup) {
		t.Fatalf("expected startup failure after saving consent, got %v", err)
	}
	// The listener can accept consent before the entry point's AutoStart goroutine runs.
	c.AutoStart()
	if !c.termsAccepted() || !c.autoStartPending || c.httpServer != nil || c.monitor != nil {
		t.Fatal("automatic startup proceeded after the consent startup failure")
	}
}

func TestConsentSavedWhenMonitorCannotStart(t *testing.T) {
	c := testConsole(t)
	stubNetworkDiagnostics(t, c)
	if err := os.Remove(c.files().Terms); err != nil {
		t.Fatal(err)
	}
	c.terms = termsReceipt{}
	c.settings.AutoAccelerate = true
	monitor, err := c.newUpstreamMonitor(upstreamstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	monitor.Close()
	c.monitor, c.upstreamRequested = monitor, true
	body, _ := json.Marshal(map[string]any{"version": legal.Version, "sha256": legal.Hash(), "agree": true, "contentRights": true})
	r := httptest.NewRequest("POST", "http://"+c.address+"/api/terms/accept", strings.NewReader(string(body)))
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	var response struct {
		OK      bool   `json:"ok"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || !response.OK || !strings.Contains(response.Warning, "条款已保存") || !strings.Contains(response.Warning, "重启") {
		t.Fatalf("accepted consent must distinguish monitor startup failure: status=%d body=%s", w.Code, w.Body.String())
	}
	c.AutoStart()
	if !c.termsAccepted() || !c.autoStartPending || c.httpServer != nil {
		t.Fatal("monitor startup failure lost consent or allowed automatic acceleration")
	}
}

func assertCurrentTermsAccepted(t *testing.T, c *Console, want bool) {
	t.Helper()
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/terms/current", nil))
	var current map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &current); err != nil || w.Code != 200 || current["accepted"] != want {
		t.Fatalf("current terms acceptance: want %v, got %s (%v)", want, w.Body, err)
	}
	if c.networkDiagnostics != nil {
		t.Fatal("reading current consent started diagnosis")
	}
}

func TestTermsPersistenceFailureDoesNotAccept(t *testing.T) {
	root := t.TempDir()
	c, err := newConsoleWithWorkForTest(t, filepath.Join(root, "config.json"), "127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := os.MkdirAll(c.files().Terms, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.acceptTerms(); err == nil {
		t.Fatal("expected write failure")
	}
	if c.termsAccepted() {
		t.Fatal("accepted without saved receipt")
	}
	body, _ := json.Marshal(map[string]any{"version": legal.Version, "sha256": legal.Hash(), "agree": true, "contentRights": true})
	r := httptest.NewRequest("POST", "http://"+c.address+"/api/terms/accept", strings.NewReader(string(body)))
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 500 || c.termsAccepted() || c.networkDiagnostics != nil {
		t.Fatal("failed receipt write granted consent or started diagnosis")
	}
}

func TestTermsReconfirmationReasons(t *testing.T) {
	c, err := newConsoleWithWorkForTest(t, filepath.Join(t.TempDir(), "config.json"), "127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	type state struct {
		Accepted          bool `json:"accepted"`
		NeedsConfirmation bool `json:"needsConfirmation"`
		VersionChanged    bool `json:"versionChanged"`
	}
	check := func(t *testing.T, want state) {
		t.Helper()
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/terms/current", nil))
		var got state
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got != want {
			t.Fatalf("confirmation state: got %+v, want %+v (HTTP %d, %v)", got, want, w.Code, err)
		}
	}
	check(t, state{})
	if err := os.MkdirAll(c.files().StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	load := func(t *testing.T, data []byte) {
		t.Helper()
		if err := os.WriteFile(c.files().Terms, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := c.loadTerms(); err != nil {
			t.Fatal(err)
		}
	}
	previous := protectedTerms{termsPurpose, termsReceipt{"2026-10-29.1", strings.Repeat("a", 64), time.Now().UTC()}}
	sameVersion, missingVersion, badHash, badTime, wrongPurpose := previous, previous, previous, previous, previous
	sameVersion.Version = legal.Version
	missingVersion.Version = ""
	badHash.Hash = strings.Repeat("z", 64)
	badTime.AcceptedAt = time.Time{}
	wrongPurpose.Purpose = "other"
	for name, data := range map[string][]byte{
		"broken":          []byte(`broken`),
		"invalid cipher":  termsEnvelopeBytes(t, json.RawMessage(`"AA=="`)),
		"same version":    protectedReceiptBytes(t, sameVersion),
		"mixed versions":  termsEnvelopeBytes(t, protectedReceiptSlot(t, previous), protectedReceiptSlot(t, sameVersion)),
		"missing version": protectedReceiptBytes(t, missingVersion),
		"invalid hash":    protectedReceiptBytes(t, badHash),
		"invalid time":    protectedReceiptBytes(t, badTime),
		"wrong purpose":   protectedReceiptBytes(t, wrongPurpose),
	} {
		t.Run(name, func(t *testing.T) {
			load(t, data)
			check(t, state{NeedsConfirmation: true})
		})
	}
	load(t, protectedReceiptBytes(t, previous))
	check(t, state{NeedsConfirmation: true, VersionChanged: true})
	if err := c.acceptTerms(); err != nil {
		t.Fatal(err)
	}
	check(t, state{Accepted: true})
	if err := c.loadTerms(); err != nil {
		t.Fatal(err)
	}
	check(t, state{Accepted: true})
}
