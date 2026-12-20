//go:build !with_mihomo

package console

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const dormantMihomo = `{"schemaVersion":8,"upstreamMode":"direct","proxyBackend":"mihomo",
	"proxyNodes":{"version":999,"ciphertext":"opaque"},"proxyConfigInfo":{"name":"private.yaml","future":9007199254740993}}`

func checkOpaqueNodes(t *testing.T, path string) {
	t.Helper()
	_, fields, err := readConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal([]byte(dormantMihomo), &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"proxyNodes", "proxyConfigInfo"} {
		var got bytes.Buffer
		if err := json.Compact(&got, fields[key]); err != nil || !bytes.Equal(got.Bytes(), want[key]) {
			t.Fatalf("%s changed or missing: %v", key, err)
		}
	}
}

func TestStandardPreservesDormantMihomo(t *testing.T) {
	c := testConsole(t)
	if err := os.WriteFile(c.configPath, []byte(dormantMihomo), 0600); err != nil {
		t.Fatal(err)
	}
	c = restartTestConsole(t, c)
	if c.settings.effectiveUpstream() != "direct" || c.settings.nodeSecretError != "" || c.settings.nodeSecret != "" {
		t.Fatal("dormant settings changed routing or attempted to open the document")
	}
	checkOpaqueNodes(t, c.configPath)
	if err := c.editor.saveSettingsPatch([]byte(`{"logLevel":"debug","proxyNodes":null,"proxyConfigInfo":{}}`)); err != nil {
		t.Fatal(err)
	}
	s, err := ReadStartupSettings(c.configPath)
	if err != nil || s.LogLevel != "debug" || s.ProxyBackend != "mihomo" || s.UpstreamMode != "direct" {
		t.Fatal("lost saved choice", err)
	}
	checkOpaqueNodes(t, c.configPath)
	for _, route := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/status", 200}, {"GET", "/proxy/", 404}, {"GET", "/proxy/ui/", 404},
		{"GET", "/api/mihomo/version", 404}, {"POST", "/api/proxy/import", 404}, {"POST", "/api/proxy/import/discard", 404},
	} {
		r := httptest.NewRequest(route.method, "http://"+c.address+route.path, nil)
		r.Header.Set("X-SWD-Token", c.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != route.want || strings.Contains(w.Body.String(), "proxyNodes") || strings.Contains(w.Body.String(), "private.yaml") {
			t.Fatalf("%s exposed Mihomo or returned %d", route.path, w.Code)
		}
	}
}

func TestStandardRequiresExplicitUpstreamRepair(t *testing.T) {
	for _, choice := range []struct{ mode, patch string }{
		{"direct", `{"upstreamMode":"direct"}`},
		{"external-socks5", `{"proxyBackend":"external-socks5","socks5Address":"127.0.0.1:7890"}`},
	} {
		t.Run(choice.mode, func(t *testing.T) {
			contents := strings.Replace(dormantMihomo, `"direct"`, `"proxy"`, 1)
			view := recoveryFixture(t, contents)
			path := view.identity.Config
			s, err := ReadStartupSettings(path)
			if !errors.Is(err, errMihomoUnavailable) || s.effectiveUpstream() != "mihomo" {
				t.Fatal("startup did not require explicit repair", err)
			}
			if _, client, err := new(Console).networkFor(s); client != nil || !errors.Is(err, errMihomoUnavailable) {
				t.Fatal("unexpected fallback", err)
			}
			w := recoveryRequest(view, "GET", "/api/recovery/settings", "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"fields":{"upstreamMode"`) || strings.Contains(w.Body.String(), "proxyNodes") {
				t.Fatal("upstream could not be repaired", w.Code, w.Body.String())
			}
			for _, route := range []string{"/api/proxy/import", "/api/proxy/import/discard"} {
				if w := recoveryRequest(view, "POST", route, `{}`); w.Code != 503 {
					t.Fatal(route, w.Code)
				}
			}
			for _, patch := range []string{`{"logLevel":"debug"}`, `{"upstreamMode":"direct","proxyImportID":"unknown"}`} {
				if w := recoveryRequest(view, "POST", "/api/settings", patch); w.Code != 400 || !strings.Contains(w.Body.String(), errMihomoUnavailable.Error()) {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			if w := recoveryRequest(view, "POST", "/api/restart", `{}`); w.Code != 400 {
				t.Fatal("restart allowed", w.Code)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != contents {
				t.Fatal("rejected edit changed configuration", err)
			}
			if w := recoveryRequest(view, "POST", "/api/settings", choice.patch); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			checkOpaqueNodes(t, path)
			s, err = ReadStartupSettings(path)
			if err != nil || s.effectiveUpstream() != choice.mode {
				t.Fatal("choice lost", err)
			}
			if w := recoveryRequest(view, "POST", "/api/restart", `{}`); w.Code != 200 {
				t.Fatal("repaired configuration rejected", w.Code, w.Body.String())
			}
		})
	}
}
