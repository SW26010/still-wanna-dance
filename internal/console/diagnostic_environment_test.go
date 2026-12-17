package console

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/desktop"
	"still-wanna-dance/internal/upstreamcheck"
)

func TestDiagnosticEnvironmentArchive(t *testing.T) {
	c := testConsole(t)
	if err := c.enableAcceleration(c.editor.hosts.status, c.changeHostsLocked); err != nil {
		t.Fatal(err)
	}
	first := time.Now()
	c.beginVideoRequest(first)()
	private := "not-for-environment"
	t.Setenv("HTTPS_PROXY", "http://"+private+"@example.invalid")
	c.mu.Lock()
	c.settings.SOCKS5Address = "192.0.2.82:8200"
	c.settings.SOCKS5Username = private
	c.settings.SOCKS5Password = private
	c.settings.UpstreamMode, c.settings.ProxyBackend = "proxy", "external-socks5"
	c.settings.RequestRetentionMode, c.settings.LogLevel = "none", "off"
	c.activation.ConnectionError = private
	c.editor.hosts.authorizationID.Store(&private)
	c.mu.Unlock()
	n := newNetworkDiagnostics(networkDiagnosticsOptions{})
	n.connectivity = networkConnectivityStatus{Run: 5, Running: true, LastResult: &networkConnectivityRecord{Finished: first, Results: []networkConnectivityResult{{Operation: upstreamcheck.Catalog, Entry: "fixture", Selected: true, State: "available", ObservedAt: first}}}}
	c.mu.Lock()
	c.networkDiagnostics = n
	c.mu.Unlock()
	// Force a failed source without touching the actual system hosts file.
	dir := t.TempDir()
	original := c.editor.hosts.path
	c.editor.hosts.path = filepath.Join(dir, private)
	defer func() { c.editor.hosts.path = original }()
	path := filepath.Join(dir, "环境.zip")
	c.editor.pathPicker = func(context.Context, desktop.PathDialog) (string, error) { return path, nil }
	request := httptest.NewRequest("POST", "http://"+c.address+"/api/diagnostics/export", strings.NewReader(`{"from":1,"to":2,"note":"still here"}`))
	request.Header.Set("X-SWD-Token", c.token)
	response := httptest.NewRecorder()
	c.ServeHTTP(response, request)
	var result struct {
		Path    string
		Partial bool
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || !result.Partial || result.Path != path {
		t.Fatal(response.Code, response.Body.String())
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	read := func(name string) []byte {
		t.Helper()
		f, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := read("environment.json")
	for _, secret := range []string{private, c.token, "192.0.2.82", "example.invalid", dir, "authorizationID", "connectionString", "socks5Password"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("private field escaped environment projection")
		}
	}
	var env diagnosticEnvironment
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatal(err)
	}
	if !env.ProxyEnvironment["HTTPS_PROXY"] || env.Upstream != "external-socks5" || env.Policy["logLevel"] != "off" || env.Policy["requestRetentionMode"] != "none" {
		t.Fatal("missing effective policies")
	}
	if env.Gateway["http"] != c.videoListener.Addr().String() || env.Gateway["https"] != c.https.listener.Addr().String() || env.Activation["firstRequest"] != first.Format(time.RFC3339Nano) || env.CurrentGETs == nil || env.Queue["desired"] != true {
		t.Fatal("missing runtime observations")
	}
	if env.Connectivity == nil || env.Connectivity.Run != 5 || !env.Connectivity.Running || env.Connectivity.LastResult == nil || !env.Connectivity.LastResult.Results[0].Selected || !env.Connectivity.LastResult.Finished.Equal(first) {
		t.Fatal("existing measurement lost")
	}
	if env.Probes["hosts"].Status != "unavailable" || env.Probes["hosts"].Code == nil || !bytes.Contains(read("manifest.json"), []byte("hosts: unavailable")) {
		t.Fatal("missing hosts error")
	}
	if string(read("用户说明.txt")) != "still here" || len(read("requests.jsonl")) != 0 {
		t.Fatal("selected range or note changed")
	}
}

func TestDiagnosticHostsFacts(t *testing.T) {
	for _, tc := range []struct {
		data                       string
		count                      int
		managed, conflict, matched bool
	}{
		{"# api.udon.dance\n192.0.2.1 secret.invalid", 0, false, false, false},
		{"127.0.0.1 API.UDON.DANCE. # user", 1, false, false, true},
		{"127.83.87.68 api.udon.dance # SWD managed", 1, true, false, false},
		{"127.0.0.1 api.udon.dance\n192.0.2.1 api.udon.dance", 2, false, true, false},
	} {
		hosts, _ := fixtureHostsController(t, tc.data)
		input := diagnosticTargets{hosts: hosts, http: netip.MustParseAddrPort("127.0.0.1:80")}
		value, err := diagnosticHosts(input, os.Open)
		if err != nil {
			t.Fatal(err)
		}
		row := value.(diagnosticFields)
		if row["entries"] != tc.count || row["managed"] != tc.managed || row["conflict"] != tc.conflict || row["matchesListener"] != tc.matched {
			t.Fatal(tc, row)
		}
		data, _ := json.Marshal(row)
		if strings.Contains(string(data), "secret") || strings.Contains(string(data), "192.0.2.1") || readHostsFixture(t, hosts.path) != tc.data {
			t.Fatal("hosts leaked or modified")
		}
	}
}

func TestDiagnosticProbeTimeoutAndPartialResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		release := make(chan struct{})
		defer close(release)
		obs := collectDiagnosticProbes(ctx, map[string]diagnosticProbe{
			"slow": func(context.Context) (any, error) { <-release; return nil, nil },
			"ok":   func(context.Context) (any, error) { return 1, nil },
			"partial": func(context.Context) (any, error) {
				return 2, &os.PathError{Op: "read", Path: "private", Err: syscall.Errno(32)}
			},
			"unavailable": func(context.Context) (any, error) { return nil, errors.New("private") },
			"capped":      func(context.Context) (any, error) { return 3, errDiagnosticTruncated },
		})
		if obs["slow"].Status != "timeout" || obs["ok"].Data != 1 || obs["partial"].Status != "partial" || *obs["partial"].Code != 32 || obs["unavailable"].Status != "unavailable" || obs["capped"].Status != "truncated" {
			t.Fatal(obs)
		}
		data, _ := json.Marshal(obs)
		if bytes.Contains(data, []byte("private")) {
			t.Fatal("raw errors exported")
		}
	})
}

func TestDiagnosticLogTruncationPreservesEarlierRows(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	log := now.Format(time.RFC3339) + " [INFO] kept\n" + strings.Repeat("x", 4<<20)
	if err := os.WriteFile(filepath.Join(dir, "20261217.log"), []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(io.Discard)
	source, err := collectDiagnosticLogs(t.Context(), z, "swd", dir, diagnosticRange{From: now.UnixMilli(), To: now.UnixMilli() + 1})
	if err != nil || z.Close() != nil || !source.Truncated || source.Records != 1 || len(source.Issues) == 0 {
		t.Fatal(source, err)
	}
}
